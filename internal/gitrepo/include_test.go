package gitrepo_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentbox/internal/gitrepo"
)

// includeRepo is a repository ignoring what a project keeps out of git, with
// include as its .worktreeinclude, none when "-".
func includeRepo(t *testing.T, include string) gitrepo.Repo {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write := func(name, content string) {
		t.Helper()
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write(".gitignore", ".env\n.env.*\n.envrc\n*.pem\n*.log\nnode_modules/\ndist/\n.direnv/\nvendor/\n")
	write("src/main.go", "x")
	if include != "-" {
		write(".worktreeinclude", include)
	}
	git("add", ".")
	git("commit", "-qm", "init")
	for _, name := range []string{
		".env", ".env.example", "apps/api/.env", "apps/api/.env.local", "apps/api/.envrc",
		"certs/dev.pem", "certs/old.pem", "config/only/.envrc", "debug.log",
		".direnv/allow", ".direnv/node_modules/x", "vendor/lib/key.pem", "vendor/lib/dist/key.pem", "vendor/x/.env",
		"node_modules/pkg/.envrc", "node_modules/pkg/.env", "dist/.envrc", "dist/site.pem", "untracked-notes.txt",
	} {
		write(name, "x")
	}
	repo, err := gitrepo.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func included(t *testing.T, r gitrepo.Repo) ([]string, []string) {
	t.Helper()
	in, err := r.Included()
	if err != nil {
		t.Fatal(err)
	}
	skipped := []string{}
	for _, s := range in.Skipped {
		skipped = append(skipped, s.Path+" "+s.Reason)
	}
	return in.Paths(), skipped
}

func TestIncluded(t *testing.T) {
	env := []string{".env", "apps/api/.env", "apps/api/.env.local"}
	for _, tc := range []struct {
		name, include  string
		files, skipped []string
	}{
		{name: "no file", include: "-", files: env},
		{name: "empty file", include: "", files: env},
		{
			name:    "patterns at any depth, and none in an ignored folder they don't name",
			include: "# comment\n**/.envrc\r\n",
			files:   []string{".env", "apps/api/.env", "apps/api/.env.local", "apps/api/.envrc", "config/only/.envrc"},
		},
		{
			name:    "a folder's files, one left out",
			include: "certs/*.pem\n!certs/old.pem\n!.env.local\n",
			files:   []string{".env", "apps/api/.env", "certs/dev.pem"},
		},
		{
			name:    "a .env left out, and one the defaults pass over asked for",
			include: "!apps/**\n.env.example\n",
			files:   []string{".env", ".env.example"},
		},
		{
			name:    "a tracked or unignored file is never copied",
			include: "src/main.go\nuntracked-notes.txt\n",
			files:   env,
		},
		{
			name:    "an ignored folder named",
			include: ".direnv/\n",
			files:   []string{".direnv/allow", ".env", "apps/api/.env", "apps/api/.env.local"},
			skipped: []string{".direnv/node_modules/ node-modules"},
		},
		{
			name:    "reached by a path, without its build output",
			include: "vendor/**/*.pem\n",
			files:   []string{".env", "apps/api/.env", "apps/api/.env.local", "vendor/lib/key.pem"},
			skipped: []string{"vendor/lib/dist/ build-output"},
		},
		{
			name:    "a .env in a folder reached only when a pattern matches it",
			include: "vendor/**/.env\n",
			files:   []string{".env", "apps/api/.env", "apps/api/.env.local", "vendor/x/.env"},
			skipped: []string{"vendor/lib/dist/ build-output"},
		},
		{
			name:    "node_modules and build output are never copied",
			include: "node_modules/\ndist/*.pem\n",
			files:   env,
			skipped: []string{"dist/ build-output", "node_modules/ node-modules"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files, skipped := included(t, includeRepo(t, tc.include))
			if !slices.Equal(files, tc.files) {
				t.Errorf("files %q, want %q", files, tc.files)
			}
			if !slices.Equal(skipped, append([]string{}, tc.skipped...)) {
				t.Errorf("skipped %q, want %q", skipped, tc.skipped)
			}
		})
	}
}

func TestIncludedStaysInTheRepository(t *testing.T) {
	repo := includeRepo(t, "*.pem\n")
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(repo.Root, name)); err != nil {
			t.Fatal(err)
		}
	}
	link(outside, "out.pem")
	link("certs/dev.pem", "in.pem")
	link(".git/config", "git.pem")
	link("node_modules/pkg/.envrc", "module.pem")
	link("certs", "dir.pem")
	link(outside, ".env.shared")
	link(filepath.Dir(outside), "linked") // a linked folder isn't looked into
	if err := os.WriteFile(filepath.Join(repo.Root, "big.pem"), make([]byte, gitrepo.MaxIncludedFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	files, skipped := included(t, repo)
	if !slices.Contains(files, "in.pem") {
		t.Errorf("a link inside the repository is followed: %q", files)
	}
	for _, f := range files {
		if strings.HasPrefix(f, "linked") || f == "out.pem" || f == "git.pem" || f == ".env.shared" {
			t.Errorf("copied %s", f)
		}
	}
	want := []string{".env.shared symlink", "big.pem too-large", "dir.pem symlink", "git.pem symlink", "module.pem node-modules", "out.pem symlink"}
	if !slices.Equal(skipped, want) {
		t.Errorf("skipped %q, want %q", skipped, want)
	}
	if _, _, err := repo.ReadIncluded("out.pem"); err == nil {
		t.Error("read through a link out of the repository")
	}
}

func TestIncludeFileThatIsALink(t *testing.T) {
	repo := includeRepo(t, "-")
	other := filepath.Join(t.TempDir(), "list")
	if err := os.WriteFile(other, []byte("*.pem\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(repo.Root, ".worktreeinclude")); err != nil {
		t.Fatal(err)
	}
	files, skipped := included(t, repo)
	if len(files) != 3 || !slices.Equal(skipped, []string{".worktreeinclude symlink"}) {
		t.Errorf("files %q, skipped %q", files, skipped)
	}
}

// A .gitignore given with the files would change what git ignores among them
// where they land, after that was checked.
func TestIncludedNeverGivesAGitignore(t *testing.T) {
	repo := includeRepo(t, ".direnv/\n")
	if err := os.WriteFile(filepath.Join(repo.Root, ".direnv", ".gitignore"), []byte("!allow\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, skipped := included(t, repo)
	if slices.Contains(files, ".direnv/.gitignore") || !slices.Contains(files, ".direnv/allow") || !slices.Contains(skipped, ".direnv/.gitignore ignore-rules") {
		t.Errorf("files %q, skipped %q", files, skipped)
	}
}
