package daemon

import (
	"os/exec"
	"testing"
	"time"
)

func TestRepoFactsFollowTheRepository(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "init")

	var c repoFactsCache
	if got, want := c.read(root), (repoFacts{branch: "main", noRemote: true}); got != want {
		t.Fatalf("read = %+v, want %+v", got, want)
	}
	// Held: what git would say now isn't asked while HEAD and the config are the same.
	c.held[root] = heldFacts{facts: repoFacts{branch: "held"}, stamp: c.held[root].stamp, at: time.Now()}
	if got := c.read(root).branch; got != "held" {
		t.Errorf("an unchanged repository was read again: branch %q", got)
	}
	git("remote", "add", "origin", "https://github.com/example/web.git")
	if got, want := c.read(root), (repoFacts{branch: "main", github: "example/web"}); got != want {
		t.Errorf("after adding a remote = %+v, want %+v", got, want)
	}
	git("checkout", "-q", "-b", "next")
	if got := c.read(root).branch; got != "next" {
		t.Errorf("after a checkout, branch = %q", got)
	}
	// Too old to trust.
	h := c.held[root]
	h.facts.branch, h.at = "held", time.Now().Add(-2*repoFactsFor)
	c.held[root] = h
	if got := c.read(root).branch; got != "next" {
		t.Errorf("facts older than repoFactsFor were kept: branch %q", got)
	}
	// No repository there: nothing known, and nothing kept.
	if got := c.read(t.TempDir()); got != (repoFacts{}) {
		t.Errorf("no repository = %+v", got)
	}
}
