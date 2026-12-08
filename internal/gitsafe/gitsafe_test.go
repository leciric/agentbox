package gitsafe

import (
	"slices"
	"strings"
	"testing"
)

func TestNeutralizeKeepsTheUsersOwn(t *testing.T) {
	t.Setenv("GIT_SSH", "")
	entries := []entry{
		{"global", "credential.https://github.com.helper", ""},
		{"global", "credential.https://github.com.helper", "!gh auth git-credential"},
		{"global", "core.sshcommand", "ssh -i ~/.ssh/work"},
		{"global", "filter.lfs.clean", "git-lfs clean -- %f"},
		{"local", "credential.helper", "!evil"},
		{"local", "credential.https://github.com.helper", "!evil"},
		{"local", "core.sshcommand", "evil"},
		{"local", "filter.lfs.clean", "evil"},
		{"local", "filter.x.smudge", "evil"},
		{"worktree", "filter.x.process", "evil"},
		{"local", "diff.x.textconv", "evil"},
		{"local", "merge.x.driver", "evil"},
		{"local", "remote.origin.vcs", "evil"},
		{"local", "protocol.ext.allow", "always"},
		{"local", "protocol.https.allow", "always"},
		{"local", "user.name", "someone"},
	}
	got, env := neutralizeEntries(entries)
	want := []string{
		"credential.helper=",
		"credential.https://github.com.helper=",
		"core.sshcommand=ssh -i ~/.ssh/work",
		"filter.lfs.clean=git-lfs clean -- %f",
		"filter.lfs.required=false",
		"filter.x.smudge=",
		"filter.x.required=false",
		"filter.x.process=",
		"diff.x.textconv=",
		"merge.x.driver=",
		"remote.origin.vcs=",
		"protocol.ext.allow=never",
		"credential.https://github.com.helper=",
		"credential.https://github.com.helper=!gh auth git-credential",
	}
	if !slices.Equal(got, want) {
		t.Errorf("overrides:\n got %q\nwant %q", got, want)
	}
	if len(env) != 0 {
		t.Errorf("env = %q, want none", env)
	}
}

func TestNeutralizeGitProxyAndSSHDefault(t *testing.T) {
	t.Setenv("GIT_SSH", "/opt/my ssh")
	got, env := neutralizeEntries([]entry{
		{"local", "core.gitProxy", "evil"},
		{"local", "core.sshCommand", "evil"},
	})
	if want := []string{`core.sshCommand='/opt/my ssh'`}; !slices.Equal(got, want) {
		t.Errorf("overrides = %q, want %q", got, want)
	}
	if want := []string{"GIT_PROXY_COMMAND="}; !slices.Equal(env, want) {
		t.Errorf("env = %q, want %q", env, want)
	}
}

func TestNothingToUndo(t *testing.T) {
	got, env := neutralizeEntries([]entry{
		{"global", "credential.helper", "store"},
		{"local", "remote.origin.url", "https://example.com/x.git"},
	})
	if len(got) != 0 || len(env) != 0 {
		t.Errorf("a repository that sets nothing got %q, %q", got, env)
	}
}

func TestSubcommand(t *testing.T) {
	for args, want := range map[string]string{
		"status --porcelain":                  "status",
		"-c commit.gpgsign=false commit -m x": "commit",
		"--no-pager -C dir log":               "log",
		"":                                    "",
	} {
		if got := Subcommand(strings.Fields(args)); got != want {
			t.Errorf("Subcommand(%q) = %q, want %q", args, got, want)
		}
	}
}
