package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// Every poll of a fleet asks what each agent's branches have of their own:
// asked again with nothing moved, git is run once for the project rather than
// once for each branch, and what moves any part of the answer still shows.
func TestAgentHeadsRunGitOnlyForWhatMoved(t *testing.T) {
	testutil.GitEnv(t)
	repo := testutil.FixtureRepo(t, "hello-stack")
	base := testutil.Git(t, repo, "rev-parse", "HEAD")
	var agents []state.Agent
	for _, name := range []string{"one", "two", "three", "still", "gone"} {
		a := state.Agent{Name: name, Branch: "agentbox/" + name, BaseRef: "main", BaseCommit: base}
		if name != "gone" {
			testutil.Git(t, repo, "branch", a.Branch, base)
		}
		if name != "gone" && name != "still" {
			testutil.Git(t, repo, "checkout", "--quiet", a.Branch)
			testutil.Git(t, repo, "commit", "--quiet", "--allow-empty", "-m", name)
		}
		agents = append(agents, a)
	}
	testutil.Git(t, repo, "checkout", "--quiet", "main")

	// Every git the daemon runs from here on leaves a line.
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	testutil.WriteExecutable(t, filepath.Join(dir, "git"), []byte("#!/bin/sh\necho \"$*\" >>'"+calls+"'\nexec '"+real+"' \"$@\"\n"))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// read is agentHeads' answer, checked against git asked by name, and how
	// many git processes it took.
	read := func(when string) ([]agentHead, int) {
		t.Helper()
		_ = os.Remove(calls)
		got := agentHeads(repo, agents)
		b, _ := os.ReadFile(calls)
		for i, a := range agents {
			tip, own, err := gitrepo.BranchCommits(repo, a.Branch, agentCommitsLimit, a.BaseCommit, "main", "--glob=refs/remotes/*/main")
			if err != nil {
				t.Fatal(err)
			}
			if tip == base && len(own) == 0 {
				tip = ""
			}
			if got[i].tip != tip || len(got[i].own) != len(own) || len(own) > 0 && !reflect.DeepEqual(got[i].own, own) {
				t.Errorf("%s, %s's head = %+v, git says tip %q and %q", when, a.Name, got[i], tip, own)
			}
		}
		return got, strings.Count(string(b), "\n")
	}
	if _, n := read("at first"); n != 5 {
		t.Errorf("the first read ran git %d times, want 5: the refs, and each branch that is there", n)
	}
	if _, n := read("unmoved"); n != 1 {
		t.Errorf("a read with nothing moved ran git %d times, want 1", n)
	}
	testutil.Git(t, repo, "branch", "-f", "agentbox/still", "agentbox/one")
	if heads, n := read("one branch moved"); n != 2 || len(heads[3].own) != 1 {
		t.Errorf("after one branch moved, git ran %d times, want 2, and its head is %+v", n, heads[3])
	}
	testutil.Git(t, repo, "update-ref", "refs/remotes/origin/main", "agentbox/one")
	if heads, _ := read("fetched"); len(heads[0].own) != 0 || len(heads[1].own) != 1 {
		t.Errorf("after origin/main took one's commit, heads = %+v", heads)
	}
	testutil.Git(t, repo, "merge", "--quiet", "--ff-only", "agentbox/two")
	if heads, _ := read("merged"); len(heads[1].own) != 0 || len(heads[2].own) != 1 {
		t.Errorf("after main took two's commit, heads = %+v", heads)
	}
	testutil.Git(t, repo, "branch", "-D", "agentbox/three")
	if heads, _ := read("deleted"); heads[2].tip != "" || len(heads[2].own) != 0 {
		t.Errorf("a deleted branch's head = %+v", heads[2])
	}
}
