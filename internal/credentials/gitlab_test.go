package credentials

import (
	"os"
	"testing"
)

func TestGitLabTokens(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if hosts, err := s.GitLabHosts(); err != nil || len(hosts) != 0 {
		t.Fatalf("%v %v", hosts, err)
	}
	if err := s.SaveGitLabToken("https://GitLab.example.com:8443/", "glpat-one", "ana"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveGitLabToken("gitlab.com", "glpat-two", ""); err != nil {
		t.Fatal(err)
	}
	if tok, err := s.GitLabToken("gitlab.example.com:8443"); err != nil || tok != "glpat-one" {
		t.Fatalf("%q %v", tok, err)
	}
	info, err := os.Stat(s.GitLabTokenPath("gitlab.com"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
	hosts, err := s.GitLabHosts()
	if err != nil || len(hosts) != 2 || hosts[0].Host != "gitlab.com" || hosts[1].Host != "gitlab.example.com:8443" || hosts[1].Login != "ana" {
		t.Fatalf("%+v %v", hosts, err)
	}
	for _, bad := range []string{"../etc", "a_b.com", ""} {
		if err := s.SaveGitLabToken(bad, "x", ""); err == nil {
			t.Errorf("saved a token for %q", bad)
		}
	}
	if err := s.SaveGitLabToken("gitlab.com", "two words", ""); err == nil {
		t.Error("a token with a space")
	}
	if err := s.RemoveGitLabToken("gitlab.example.com:8443"); err != nil {
		t.Fatal(err)
	}
	if tok, _ := s.GitLabToken("gitlab.example.com:8443"); tok != "" {
		t.Fatal("still there")
	}
	if err := s.RemoveGitLabToken("gitlab.example.com:8443"); err != nil {
		t.Fatalf("removing twice: %v", err)
	}
}
