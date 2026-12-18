package forges

import (
	"errors"
	"testing"

	"agentbox/internal/forge"
	"agentbox/internal/github"
	"agentbox/internal/gitlab"
)

func TestDetect(t *testing.T) {
	on := Options{GitLab: true, GitLabHosts: []string{"git.example.com:8443", "https://Code.Corp.Example/"}}
	cases := []struct {
		remote string
		opt    Options
		want   forge.Remote
	}{
		{"git@github.com:acme/app.git", Options{}, forge.Remote{Kind: forge.GitHub, Host: "github.com", Repo: forge.Repo{Owner: "acme", Name: "app"}}},
		{"https://github.com/acme/app", on, forge.Remote{Kind: forge.GitHub, Host: "github.com", Repo: forge.Repo{Owner: "acme", Name: "app"}}},
		{"git@gitlab.com:acme/platform/app.git", on, forge.Remote{Kind: forge.GitLab, Host: "gitlab.com", Repo: forge.Repo{Owner: "acme/platform", Name: "app"}}},
		{"https://oauth2:tok@gitlab.com/acme/app.git", on, forge.Remote{Kind: forge.GitLab, Host: "gitlab.com", Repo: forge.Repo{Owner: "acme", Name: "app"}}},
		{"ssh://git@git.example.com:2222/team/app.git", on, forge.Remote{Kind: forge.GitLab, Host: "git.example.com:8443", Repo: forge.Repo{Owner: "team", Name: "app"}}},
		{"git@code.corp.example:a/b/c/d.git", on, forge.Remote{Kind: forge.GitLab, Host: "code.corp.example", Repo: forge.Repo{Owner: "a/b/c", Name: "d"}}},
	}
	for _, c := range cases {
		got, err := Detect(c.remote, c.opt)
		if err != nil || got != c.want {
			t.Errorf("Detect(%q) = %+v, %v; want %+v", c.remote, got, err, c.want)
		}
	}
	// With the flag off, or a host AgentBox has no token for, a GitLab remote
	// is what it always was: not a GitHub one.
	for _, c := range []struct {
		remote string
		opt    Options
	}{
		{"git@gitlab.com:acme/app.git", Options{}},
		{"git@gitlab.other.example:acme/app.git", on},
		{"git@bitbucket.org:acme/app.git", on},
	} {
		_, err := Detect(c.remote, c.opt)
		var notGitHub *github.NotGitHubError
		if !errors.As(err, &notGitHub) || !errors.Is(err, github.ErrNoRepo) {
			t.Errorf("Detect(%q) = %v; want NotGitHubError", c.remote, err)
		}
	}
	if _, err := Detect("", on); !errors.Is(err, github.ErrNoOrigin) {
		t.Errorf("no remote: %v", err)
	}
}

func TestNew(t *testing.T) {
	gl := New(forge.Remote{Kind: forge.GitLab, Host: "git.example.com"}, "tok", Options{GitLabAPI: "http://stub"})
	if c, ok := gl.(gitlab.Client); !ok || c.Host != "git.example.com" || c.Token != "tok" || c.BaseURL != "http://stub" || gl.Kind() != forge.GitLab {
		t.Fatalf("%#v", gl)
	}
	gh := New(forge.Remote{Kind: forge.GitHub}, "tok", Options{GitHubAPI: "http://gh"})
	if c, ok := gh.(github.Client); !ok || c.BaseURL != "http://gh" || gh.Kind() != forge.GitHub {
		t.Fatalf("%#v", gh)
	}
}
