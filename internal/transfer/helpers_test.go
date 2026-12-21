package transfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestShownAndClip(t *testing.T) {
	t.Parallel()
	if got := shown(nil); got != "" {
		t.Errorf("nil shown as %q", got)
	}
	if got := shown(42); got != "42" {
		t.Errorf("42 shown as %q", got)
	}
	if got := shown([]byte("abcd")); !strings.Contains(got, "of data") || strings.Contains(got, "abcd") {
		t.Errorf("bytes shown as %q", got)
	}
	long := strings.Repeat("é", maxShown) // two bytes each: the cut falls inside one
	got := clip(long)
	if !strings.HasSuffix(got, "…") || !utf8.ValidString(got) || len(got) > maxShown+len("…") {
		t.Errorf("clip(long) = %d bytes, valid=%v", len(got), utf8.ValidString(got))
	}
	if got := clip("short"); got != "short" {
		t.Errorf("clip(short) = %q", got)
	}
}

func TestFirstLine(t *testing.T) {
	t.Parallel()
	err := errors.New("exit status 128")
	if got := firstLine("  \n", err); got != err.Error() {
		t.Errorf("blank stderr gave %q", got)
	}
	if got := firstLine("fatal: bad\nhint: more\n", err); got != "fatal: bad" {
		t.Errorf("got %q", got)
	}
}

func TestRemoteOfFallsBackToFirstRemote(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	root := filepath.Join(base, "r")
	run(t, base, "git", "init", "--quiet", "-b", "main", root)
	if got := remoteOf(ctx, root); got != "" {
		t.Errorf("no remotes gave %q", got)
	}
	run(t, root, "git", "remote", "add", "upstream", "https://example.com/u.git")
	if got := remoteOf(ctx, root); got != "https://example.com/u.git" {
		t.Errorf("only upstream gave %q", got)
	}
	run(t, root, "git", "remote", "add", "origin", "https://example.com/o.git")
	if got := remoteOf(ctx, root); got != "https://example.com/o.git" {
		t.Errorf("origin gave %q", got)
	}
}

func TestSuggestPath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	in := Instance{Home: filepath.Join(t.TempDir(), "home")}
	dflt := filepath.Join(in.Home, "src", "web")
	if got := in.suggestPath(ctx, "web", repoRef{}); got != dflt {
		t.Errorf("no root: %q", got)
	}
	free := filepath.Join(t.TempDir(), "web") // its parent exists, it doesn't
	if got := in.suggestPath(ctx, "web", repoRef{Root: free}); got != free {
		t.Errorf("free place: %q", got)
	}
	gone := filepath.Join(t.TempDir(), "no", "such", "web")
	if got := in.suggestPath(ctx, "web", repoRef{Root: gone}); got != dflt {
		t.Errorf("parent missing: %q", got)
	}
	notRepo := t.TempDir()
	if err := os.WriteFile(filepath.Join(notRepo, "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := in.suggestPath(ctx, "web", repoRef{Root: notRepo}); got != dflt {
		t.Errorf("an existing non-repository: %q", got)
	}
}

func TestApartIsANoteInASync(t *testing.T) {
	t.Parallel()
	var imp, syn Counts
	syn.how.Sync = true
	imp.apart("x differs")
	syn.apart("x differs")
	if imp.Conflicted != 1 {
		t.Error("an import's difference wasn't a conflict")
	}
	if syn.Conflicted != 0 || len(syn.Notes) != 1 {
		t.Errorf("a sync's difference: conflicted=%d notes=%v", syn.Conflicted, syn.Notes)
	}
}

func TestNotesAreCapped(t *testing.T) {
	t.Parallel()
	var c Counts
	for i := 0; i < maxNotes+20; i++ {
		c.note("n")
	}
	if len(c.Notes) != maxNotes+1 || c.Notes[maxNotes] != "and more" {
		t.Errorf("%d notes, last %q", len(c.Notes), c.Notes[len(c.Notes)-1])
	}
}
