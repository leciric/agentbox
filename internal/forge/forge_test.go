package forge

import (
	"errors"
	"fmt"
	"testing"
)

func TestSplitRemote(t *testing.T) {
	for remote, want := range map[string][2]string{
		"git@gitlab.com:acme/platform/app.git":           {"gitlab.com", "acme/platform/app"},
		"https://GitLab.example.com/acme/app":            {"gitlab.example.com", "acme/app"},
		"https://oauth2:secret@gitlab.com:8443/a/b.git/": {"gitlab.com", "a/b"},
		"ssh://git@git.corp:2222/team/sub/app.git":       {"git.corp", "team/sub/app"},
		"http://gitlab.local/a/b":                        {"gitlab.local", "a/b"},
	} {
		host, path, ok := SplitRemote(remote)
		if !ok || host != want[0] || path != want[1] {
			t.Errorf("SplitRemote(%q) = %q %q %v", remote, host, path, ok)
		}
	}
	for _, bad := range []string{"", "not a url", "git@gitlab.com:app.git", "https://gitlab.com/"} {
		if _, _, ok := SplitRemote(bad); ok {
			t.Errorf("SplitRemote(%q) took it", bad)
		}
	}
	if r := NestedRepo("a/b/c"); r.Owner != "a/b" || r.Name != "c" || r.String() != "a/b/c" {
		t.Errorf("%+v", r)
	}
}

func TestHosts(t *testing.T) {
	if h := NormalizeHost(" https://GitLab.Example.com:8443/some/path "); h != "gitlab.example.com:8443" || !ValidHost(h) {
		t.Errorf("%q", h)
	}
	for _, bad := range []string{"", "a/b", "../x", "a..b", "-x.com", "x_y.com", "x.com:999999"} {
		if ValidHost(bad) {
			t.Errorf("ValidHost(%q)", bad)
		}
	}
}

func TestSentinelAndKinds(t *testing.T) {
	mine := Sentinel("GitLab refused the token", ErrBadToken)
	err := fmt.Errorf("%w (401)", mine)
	if !errors.Is(err, mine) || !errors.Is(err, ErrBadToken) || errors.Is(err, ErrNoAccess) || mine.Error() != "GitLab refused the token" {
		t.Fatal(err)
	}
	if GitLab.Noun() != "merge request" || GitHub.Noun() != "pull request" || GitLab.Name() != "GitLab" || Bitbucket.Name() != "Bitbucket" {
		t.Fatal("names")
	}
	if FoldChecks(nil) != "" || FoldChecks([]CheckRun{{Status: "completed", Conclusion: "success"}, {Status: "queued"}}) != "pending" ||
		FoldChecks([]CheckRun{{Status: "completed", Conclusion: "failure"}}) != "failing" {
		t.Fatal("FoldChecks")
	}
	if !MergeSquash.Valid() || MergeMethod("ff").Valid() {
		t.Fatal("Valid")
	}
}
