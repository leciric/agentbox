package agent

import (
	"strings"
	"testing"
)

func TestGitLabGitConfigAndEnv(t *testing.T) {
	if withGitLab("base\n", "") != "base\n" || gitLabEnv("", "x") != "" {
		t.Fatal("a project not on GitLab gets nothing")
	}
	got := withGitLab("", "git.example.com:8443")
	for _, want := range []string{
		"[credential \"https://git.example.com:8443\"]\n\thelper =\n\thelper = \"!f() {",
		"echo username=oauth2; echo \\\"password=$GITLAB_TOKEN\\\"",
		"[url \"https://git.example.com:8443/\"]\n\tinsteadOf = git@git.example.com:\n\tinsteadOf = ssh://git@git.example.com/\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if env := gitLabEnv("gitlab.com", "glpat-'x"); env != "export GITLAB_TOKEN='glpat-'\\''x'\nexport GITLAB_HOST='gitlab.com'\n" {
		t.Errorf("%q", env)
	}
}
