package gitrepo

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLogFilesIsTheBranchsOwnCommitsWithTheirFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=a", "-c", "user.email=a@example.com"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2026-12-24T09:00:00Z")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	commit := func(subject, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", "-A")
		git("commit", "-qm", subject)
	}
	git("init", "-q", "-b", "main")
	commit("base", "a.txt", "1\n")
	git("checkout", "-qb", "work")
	commit("first", "with a space.txt", "1\n2\n")
	git("checkout", "-q", "main")
	commit("somebody else's", "b.txt", "1\n")
	git("checkout", "-q", "work")
	git("merge", "-q", "--no-edit", "main")
	commit("second", "a.txt", "2\n")

	log, err := LogFiles(dir, "main~1", "work", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0].Subject != "first" || log[1].Subject != "second" {
		t.Fatalf("commits %+v", log)
	}
	if f := log[0].Files; len(f) != 1 || f[0] != (FileStat{Path: "with a space.txt", Added: 2}) {
		t.Errorf("the first changed %+v", f)
	}
	if got := log[0].At.UTC().Format("2006-01-02T15:04"); got != "2026-12-24T09:00" {
		t.Errorf("written at %s", got)
	}
	both, err := CommitsFiles(dir, []string{log[1].SHA, log[0].SHA})
	if err != nil || len(both) != 2 || both[0].SHA != log[1].SHA || both[1].Files[0].Added != 2 {
		t.Errorf("by hash: %+v, %v", both, err)
	}
	if _, err := CommitsFiles(dir, []string{"--output=x"}); err == nil {
		t.Error("an option passed for a commit")
	}
	if _, err := LogFiles(dir, "", "work", 10); err == nil {
		t.Error("a branch with no base has commits of its own")
	}
}
