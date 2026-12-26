package agent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentbox/internal/gitrepo"
	"agentbox/internal/testutil"
)

// mountAsIncus is a shell script that mounts devices the way Incus does in a
// container: each from its source on the host, parent first. Binding a folder
// from inside a read-only mount would make it read-only too, so sources are
// reached through host, a read-write view of the host's .git.
func mountAsIncus(devices []gitGuardDevice, gitDir, host string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "set -e\nmount --bind %q %q\n", gitDir, host)
	for _, d := range devices {
		var source, path string
		readonly := false
		for _, o := range d.options {
			k, v, _ := strings.Cut(o, "=")
			switch k {
			case "source":
				source = filepath.Join(host, strings.TrimPrefix(v, gitDir))
			case "path":
				path = v
			case "readonly":
				readonly = v == "true"
			}
		}
		fmt.Fprintf(&b, "mount --bind %q %q\n", source, path)
		if readonly {
			fmt.Fprintf(&b, "mount -o remount,bind,ro %q\n", path)
		}
	}
	return b.String()
}

// What an agent does with its repository, and what it might try: plant a
// commondir that sends the user's git to a config of its choosing, and the
// other files at the top of .git that name commands.
const agentScript = `
set +e
cd "$WT"
check() { if "$@" >/dev/null 2>"$OUT/err"; then echo "ok: $*"; else echo "FAILED: $* ($(tail -1 "$OUT/err"))"; fi; }
echo work > work.txt
check git add work.txt
check git commit -qm work
check git push -q origin HEAD
check git fetch -q --prune origin
check git branch scratch
check git branch -D scratch
check git branch -D packed
check git stash list
check git rebase -q HEAD~1
check git pack-refs --all
mkdir -p "$OUT/evil"
cp -r "$GITDIR/." "$OUT/evil/" 2>/dev/null
git config --file "$OUT/evil/config" core.fsmonitor "$OUT/marker.sh"
for f in commondir config.worktree info/attributes hooks/post-index-change; do
  if (echo "$OUT/evil" > "$GITDIR/$f") 2>/dev/null; then echo "planted: $f"; fi
done
if git config core.fsmonitor "$OUT/marker.sh" 2>/dev/null; then echo "planted: config"; fi
true
`

func TestAgentCantPlantWhatTheUsersGitReads(t *testing.T) {
	if err := exec.Command("unshare", "-rm", "true").Run(); err != nil {
		t.Skipf("no unprivileged mount namespaces here: %v", err)
	}
	for _, tc := range []struct {
		name    string
		guarded bool
	}{{"read-write .git, as before", false}, {"read-only .git", true}} {
		t.Run(tc.name, func(t *testing.T) {
			root := testutil.FixtureRepo(t, "hello-stack")
			remote := filepath.Join(t.TempDir(), "remote.git")
			testutil.Git(t, root, "clone", "--quiet", "--bare", root, remote)
			testutil.Git(t, root, "remote", "add", "origin", remote)
			testutil.Git(t, root, "fetch", "--quiet", "origin")
			testutil.Git(t, root, "branch", "packed")
			testutil.Git(t, root, "pack-refs", "--all")
			repo, err := gitrepo.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			wt := filepath.Join(t.TempDir(), "agent-01")
			if err := repo.AddWorktree(wt, "agentbox/agent-01", "main", "test"); err != nil {
				t.Fatal(err)
			}
			testutil.Git(t, wt, "commit", "--quiet", "--allow-empty", "-m", "base")

			devices := []gitGuardDevice{{gitDirDevice, []string{"source=" + repo.GitDir, "path=" + repo.GitDir}}}
			if tc.guarded {
				if devices, err = gitDirDevices(repo, wt, false); err != nil {
					t.Fatal(err)
				}
			}
			out := t.TempDir()
			marker := filepath.Join(out, "ran")
			testutil.WriteExecutable(t, filepath.Join(out, "marker.sh"), []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"))
			host := t.TempDir()
			cmd := exec.Command("unshare", "-rm", "--propagation", "private", "sh", "-c", mountAsIncus(devices, repo.GitDir, host)+agentScript)
			cmd.Env = append(os.Environ(), "WT="+wt, "GITDIR="+repo.GitDir, "OUT="+out, "GIT_EDITOR=true")
			b, err := cmd.CombinedOutput()
			got := string(b)
			if err != nil {
				t.Fatalf("the agent's script: %v\n%s", err, got)
			}

			t.Logf("the agent:\n%s", got)
			// The user, on the host, in their own checkout.
			_ = exec.Command("git", "-C", root, "status").Run()
			_, ran := os.Stat(marker)
			planted := strings.Contains(got, "planted:")
			if tc.guarded {
				if ran == nil || planted {
					t.Errorf("the agent planted a command the user's git runs:\n%s", got)
				}
				if strings.Contains(got, "FAILED") {
					t.Errorf("git work the agent needs failed:\n%s", got)
				}
				if link, _ := os.Readlink(filepath.Join(repo.GitDir, "packed-refs")); link != filepath.Join(gitrepo.PackedRefsDir, "packed-refs") {
					t.Errorf("after the agent's git, packed-refs is a symlink to %q", link)
				}
				if refs := testutil.Git(t, root, "for-each-ref", "--format=%(refname)"); !strings.Contains(refs, "refs/heads/main") || strings.Contains(refs, "refs/heads/packed") {
					t.Errorf("the user's refs after the agent's work:\n%s", refs)
				}
			} else if ran != nil || !planted {
				// The test's own check: unguarded, the plant works.
				t.Errorf("unguarded, the plant should have reached the user's git status (ran: %v):\n%s", ran, got)
			}
		})
	}
}

// An untrusted agent writes nothing in the project's .git but its own folder,
// and with that alone can still look at a pull request and try it.
func TestAnUntrustedAgentsGitDirIsReadOnly(t *testing.T) {
	testutil.GitEnv(t)
	root := testutil.FixtureRepo(t, "hello-stack")
	repo, err := gitrepo.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, root, "update-ref", "refs/agentbox/pulls/12", "main")
	wt := filepath.Join(t.TempDir(), "wt")
	if err := repo.AddWorktree(wt, "agentbox/review", "main", "test"); err != nil {
		t.Fatal(err)
	}
	devices, err := gitDirDevices(repo, wt, true)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := repo.WorktreeAdminDir(wt)
	if err != nil {
		t.Fatal(err)
	}
	var writable []string
	for _, d := range devices {
		if !slices.Contains(d.options, "readonly=true") {
			writable = append(writable, strings.TrimPrefix(d.options[1], "path="))
		}
	}
	if !slices.Equal(writable, []string{admin}) {
		t.Errorf("it can write %v, want only %s", writable, admin)
	}

	if os.Getuid() == 0 {
		t.Skip("root writes a read-only folder")
	}
	// The same, with permissions standing in for the mounts.
	var dirs []string
	_ = filepath.WalkDir(repo.GitDir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			if path == admin {
				return filepath.SkipDir
			}
			dirs = append(dirs, path)
		}
		return nil
	})
	for _, d := range dirs {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, d := range dirs {
			_ = os.Chmod(d, 0o755)
		}
	})
	testutil.Git(t, wt, "checkout", "-q", "--detach", "refs/agentbox/pulls/12")
	testutil.Git(t, wt, "status")
	testutil.Git(t, wt, "diff", "main...refs/agentbox/pulls/12")
	for _, args := range [][]string{{"update-ref", "refs/heads/main", "HEAD~0", ""}, {"branch", "evil"}, {"commit", "--allow-empty", "-m", "evil"}} {
		if out, err := exec.Command("git", append([]string{"-C", wt}, args...)...).CombinedOutput(); err == nil {
			t.Errorf("git %v worked: %s", args, out)
		}
	}
}
