package gitrepo_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"agentbox/internal/gitrepo"
)

func TestIgnoreInIgnoresThoseFilesAndNoOthers(t *testing.T) {
	repo := includeRepo(t, "-")
	// Names .gitignore syntax would read as something else, and their likes.
	odd := []string{"a*.key", "b?.key", "c[1].key", `d\.key`, "#e.key", "!f.key", "g.key ", "dir/h.key"}
	others := []string{"ab.key", "bb.key", "c1.key", "g.key", "h.key"}
	for _, name := range append(slices.Clone(odd), others...) {
		full := filepath.Join(repo.Root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ignored, err := gitrepo.IgnoreIn(repo.Root, odd)
	if err != nil || !slices.Equal(ignored, odd) {
		t.Fatalf("IgnoreIn() = %q, %v", ignored, err)
	}
	left, _, err := gitrepo.ListFiles(repo.Root, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range others {
		if !slices.Contains(left, name) {
			t.Errorf("%s was ignored with another: %q", name, left)
		}
	}
	for _, name := range odd {
		if slices.Contains(left, name) {
			t.Errorf("%q is still there to be committed", name)
		}
	}
	// Asked again, it adds nothing.
	before, _ := os.ReadFile(filepath.Join(repo.Root, ".git/info/exclude"))
	if _, err := gitrepo.IgnoreIn(repo.Root, odd); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(repo.Root, ".git/info/exclude")); string(after) != string(before) {
		t.Errorf("info/exclude grew:\n%s", after)
	}
}

// Most projects have no file to give, which git must not be asked about.
func TestIgnoreInWithNothingToGive(t *testing.T) {
	repo := includeRepo(t, "-")
	if ignored, err := gitrepo.IgnoreIn(repo.Root, nil); err != nil || len(ignored) != 0 {
		t.Fatalf("IgnoreIn(nil) = %q, %v", ignored, err)
	}
}
