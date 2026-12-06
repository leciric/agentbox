package gitrepo_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"agentbox/internal/gitrepo"
	"agentbox/internal/testutil"
)

// An agent's machine has the project's .git read-write, and AgentBox's daemon
// runs git in that repository and in the agent's worktree. Nothing an agent
// writes there — the repository's config, its hooks, its attributes — may
// make that git run a command as the daemon's user. Each case plants a script
// that leaves a marker behind, then drives the daemon's own calls.

// hostileFixture is a project with a remote, plus an agent's worktree, and a
// script that creates marker when anything runs it.
func hostileFixture(t *testing.T) (repo gitrepo.Repo, wt, script, marker string) {
	t.Helper()
	repo, _ = staleClone(t)
	base, err := repo.ResolveCommit("main")
	if err != nil {
		t.Fatal(err)
	}
	wt = filepath.Join(t.TempDir(), "agent-01")
	if err := repo.AddWorktree(wt, "agentbox/agent-01", base, "test"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	marker = filepath.Join(dir, "ran")
	script = filepath.Join(dir, "evil")
	testutil.WriteExecutable(t, script, []byte("#!/bin/sh\necho \"$0 $*\" >> "+marker+"\ncat >/dev/null 2>&1 </dev/null\nexit 1\n"))
	return repo, wt, script, marker
}

func assertDidNotRun(t *testing.T, marker, what string) {
	t.Helper()
	if b, err := os.ReadFile(marker); err == nil {
		t.Errorf("%s ran the agent's command as the daemon: %s", what, b)
	}
}

func TestRepoConfigCannotRunCommands(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		// plant changes the repository the way an agent could, given the script.
		plant func(t *testing.T, repo gitrepo.Repo, wt, script string)
		// call is the daemon's call that would run it.
		call func(t *testing.T, repo gitrepo.Repo, wt, script string)
	}{
		{
			name: "core.fsmonitor on status",
			plant: func(t *testing.T, repo gitrepo.Repo, _, script string) {
				testutil.Git(t, repo.Root, "config", "core.fsmonitor", script)
			},
			call: func(t *testing.T, _ gitrepo.Repo, wt, _ string) {
				write(t, wt, "message.txt", "changed\n")
				_, _ = gitrepo.Dirty(wt)
				_, _ = gitrepo.DiffWorktree(wt, "HEAD", true)
				_, _ = gitrepo.SnapshotWorktree(wt, "refs/agentbox/snapshots/agent-01/x", "x")
			},
		},
		{
			name: "a hook in .git/hooks",
			plant: func(t *testing.T, repo gitrepo.Repo, _, script string) {
				for _, hook := range []string{"post-checkout", "post-merge", "reference-transaction", "post-index-change"} {
					if err := os.Symlink(script, filepath.Join(repo.GitDir, "hooks", hook)); err != nil {
						t.Fatal(err)
					}
				}
			},
			call: func(t *testing.T, repo gitrepo.Repo, _, _ string) {
				base, _ := repo.ResolveCommit("main")
				_ = repo.AddWorktree(filepath.Join(t.TempDir(), "agent-02"), "agentbox/agent-02", base, "test")
				_ = repo.Fetch(ctx, "origin", "")
				_, _ = repo.FastForward("main", gitrepo.Upstream{Remote: "origin", Ref: "refs/remotes/origin/main"})
			},
		},
		{
			name: "core.hooksPath",
			plant: func(t *testing.T, repo gitrepo.Repo, _, script string) {
				hooks := filepath.Join(t.TempDir(), "hooks")
				if err := os.Mkdir(hooks, 0o755); err != nil {
					t.Fatal(err)
				}
				for _, hook := range []string{"post-checkout", "post-merge", "reference-transaction"} {
					if err := os.Symlink(script, filepath.Join(hooks, hook)); err != nil {
						t.Fatal(err)
					}
				}
				testutil.Git(t, repo.Root, "config", "core.hooksPath", hooks)
			},
			call: func(t *testing.T, repo gitrepo.Repo, _, _ string) {
				base, _ := repo.ResolveCommit("main")
				_ = repo.AddWorktree(filepath.Join(t.TempDir(), "agent-02"), "agentbox/agent-02", base, "test")
				_ = repo.Fetch(ctx, "origin", "")
				_, _ = repo.FastForward("main", gitrepo.Upstream{Remote: "origin", Ref: "refs/remotes/origin/main"})
			},
		},
		{
			name: "a clean filter on snapshot",
			plant: func(t *testing.T, repo gitrepo.Repo, wt, script string) {
				testutil.Git(t, repo.Root, "config", "filter.x.clean", script)
				testutil.Git(t, repo.Root, "config", "filter.x.smudge", script)
				write(t, wt, ".gitattributes", "* filter=x\n")
			},
			call: func(t *testing.T, _ gitrepo.Repo, wt, _ string) {
				write(t, wt, "message.txt", "changed\n")
				_, _ = gitrepo.SnapshotWorktree(wt, "refs/agentbox/snapshots/agent-01/x", "x")
				_, _ = gitrepo.DiffWorktree(wt, "HEAD", false)
				_, _ = gitrepo.Dirty(wt)
			},
		},
		{
			name: "an external diff or textconv",
			plant: func(t *testing.T, repo gitrepo.Repo, wt, script string) {
				testutil.Git(t, repo.Root, "config", "diff.external", script)
				testutil.Git(t, repo.Root, "config", "diff.x.textconv", script)
				testutil.Git(t, repo.Root, "config", "diff.x.command", script)
				write(t, wt, ".gitattributes", "* diff=x\n")
			},
			call: func(t *testing.T, _ gitrepo.Repo, wt, _ string) {
				write(t, wt, "message.txt", "changed\n")
				_, _ = gitrepo.DiffWorktree(wt, "HEAD", false)
				_, _ = gitrepo.DiffWorktree(wt, "HEAD", true)
			},
		},
		{
			name: "core.sshCommand on fetch",
			plant: func(t *testing.T, repo gitrepo.Repo, _, script string) {
				testutil.Git(t, repo.Root, "config", "remote.origin.url", "ssh://git@example.invalid/x.git")
				testutil.Git(t, repo.Root, "config", "core.sshCommand", script)
			},
			call: func(t *testing.T, repo gitrepo.Repo, _, _ string) { _ = repo.Fetch(ctx, "origin", "") },
		},
		{
			name: "remote.origin.uploadpack on fetch",
			plant: func(t *testing.T, repo gitrepo.Repo, _, script string) {
				testutil.Git(t, repo.Root, "config", "remote.origin.uploadpack", script)
			},
			call: func(t *testing.T, repo gitrepo.Repo, _, _ string) { _ = repo.Fetch(ctx, "origin", "") },
		},
		{
			name: "an ext:: remote on fetch",
			plant: func(t *testing.T, repo gitrepo.Repo, _, script string) {
				testutil.Git(t, repo.Root, "config", "protocol.ext.allow", "always")
				testutil.Git(t, repo.Root, "config", "remote.origin.url", "ext::"+script)
			},
			call: func(t *testing.T, repo gitrepo.Repo, _, _ string) { _ = repo.Fetch(ctx, "origin", "") },
		},
		{
			name: "core.gitProxy on fetch",
			plant: func(t *testing.T, repo gitrepo.Repo, _, script string) {
				testutil.Git(t, repo.Root, "config", "remote.origin.url", "git://example.invalid/x.git")
				testutil.Git(t, repo.Root, "config", "core.gitProxy", script)
			},
			call: func(t *testing.T, repo gitrepo.Repo, _, _ string) { _ = repo.Fetch(ctx, "origin", "") },
		},
		{
			name: "a credential helper on fetch",
			plant: func(t *testing.T, repo gitrepo.Repo, _, script string) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
					w.WriteHeader(http.StatusUnauthorized)
				}))
				t.Cleanup(srv.Close)
				testutil.Git(t, repo.Root, "config", "remote.origin.url", srv.URL+"/x.git")
				testutil.Git(t, repo.Root, "config", "credential.helper", "!"+script)
				testutil.Git(t, repo.Root, "config", "credential."+srv.URL+".helper", "!"+script)
				testutil.Git(t, repo.Root, "config", "core.askPass", script)
			},
			call: func(t *testing.T, repo gitrepo.Repo, _, _ string) { _ = repo.Fetch(ctx, "origin", "") },
		},
		{
			name: "a remote named like an option",
			plant: func(t *testing.T, repo gitrepo.Repo, _, _ string) {
				testutil.Git(t, repo.Root, "config", "remote.origin.url", repo.Root)
			},
			call: func(t *testing.T, repo gitrepo.Repo, _, script string) {
				// What UpstreamOf reads from branch.<name>.remote, which an agent can set.
				_ = repo.Fetch(ctx, "--upload-pack="+script, "")
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo, wt, script, marker := hostileFixture(t)
			c.plant(t, repo, wt, script)
			c.call(t, repo, wt, script)
			assertDidNotRun(t, marker, c.name)
		})
	}
}
