package agent

import (
	"encoding/json"
	"testing"

	"agentbox/internal/credentials"
	"agentbox/internal/github"
	"agentbox/internal/state"
)

func TestGitIdentityFollowsThePushAccount(t *testing.T) {
	global := func(name, email string) {
		was := gitIdentity
		gitIdentity = func() (string, string) { return name, email }
		t.Cleanup(func() { gitIdentity = was })
	}
	creds := credentials.Store{Dir: t.TempDir()}
	for _, acct := range []string{"work", "personal", "unknown"} {
		if err := creds.SaveGitHubToken(acct, "tok-"+acct); err != nil {
			t.Fatal(err)
		}
	}
	save := func(acct string, id github.Identity) {
		data, _ := json.Marshal(id)
		if err := creds.SaveGitHubIdentity(acct, data); err != nil {
			t.Fatal(err)
		}
	}
	save("work", github.Identity{ID: 42, Login: "dev-work", Name: "Dev"})
	save("personal", github.Identity{ID: 7, Login: "dev", Email: "dev@home.example", Emails: []string{"dev@home.example"}})
	var learnt []string
	m := &Manager{Creds: creds, LearnGitHubIdentity: func(a string) { learnt = append(learnt, a) }}

	global("Dev Home", "dev@home.example")
	for _, tc := range []struct {
		name, account       string
		project             state.Project
		wantName, wantEmail string
	}{
		// The bug: a personal global identity on commits pushed as work.
		{"another account", "work", state.Project{}, "Dev", "42+dev-work@users.noreply.github.com"},
		// The global identity is the account's: it stays.
		{"same account", "personal", state.Project{}, "Dev Home", "dev@home.example"},
		// Not known yet: today's behaviour, and GitHub is asked for next time.
		{"not learnt", "unknown", state.Project{}, "Dev Home", "dev@home.example"},
		{"override", "work", state.Project{CommitName: "Dev W", CommitEmail: "dev@work.example"}, "Dev W", "dev@work.example"},
		{"email only", "work", state.Project{CommitEmail: "dev@work.example"}, "Dev", "dev@work.example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name, email := m.GitIdentity(tc.project, tc.account)
			if name != tc.wantName || email != tc.wantEmail {
				t.Errorf("GitIdentity = %q <%s>, want %q <%s>", name, email, tc.wantName, tc.wantEmail)
			}
		})
	}
	if len(learnt) != 1 || learnt[0] != "unknown" {
		t.Errorf("asked to learn %v, want [unknown]", learnt)
	}

	// No global identity at all (a server's pod): the account's.
	global("", "")
	if name, email := m.GitIdentity(state.Project{}, "personal"); name != "dev" || email != "dev@home.example" {
		t.Errorf("without a global identity: %q <%s>", name, email)
	}
	// A new token forgets what was learnt about the old one.
	if err := creds.SaveGitHubToken("work", "tok-other"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.gitHubIdentity("work"); ok {
		t.Error("identity kept across a new token")
	}
}

func TestCheckCommitIdentity(t *testing.T) {
	for _, ok := range [][2]string{{"", ""}, {"Dev", ""}, {"", "dev@work.example"}, {"Dev Ö", "1+dev@users.noreply.github.com"}} {
		if err := CheckCommitIdentity(ok[0], ok[1]); err != nil {
			t.Errorf("%q %q: %v", ok[0], ok[1], err)
		}
	}
	for _, bad := range [][2]string{{"Dev <x>", ""}, {"a\nb", ""}, {"", "not an email"}, {"", "Dev <dev@x.example>"}, {"", "dev"}} {
		if err := CheckCommitIdentity(bad[0], bad[1]); err == nil {
			t.Errorf("%q %q accepted", bad[0], bad[1])
		}
	}
}

func TestLeadGitConfigUsesTheIdentity(t *testing.T) {
	was := gitIdentity
	gitIdentity = func() (string, string) { return "Dev Home", "dev@home.example" }
	t.Cleanup(func() { gitIdentity = was })
	m := &Manager{Creds: credentials.Store{Dir: t.TempDir()}}
	p := state.Project{Name: "p", CommitName: "Dev W", CommitEmail: "dev@work.example"}
	if got := m.leadGitConfig(p); got != "" {
		t.Errorf("no account, but a git config: %q", got)
	}
	if err := m.Creds.SaveGitHubToken("default", "tok"); err != nil {
		t.Fatal(err)
	}
	got := m.leadGitConfig(p)
	want := "[user]\n\tname = \"Dev W\"\n\temail = \"dev@work.example\"\n"
	if len(got) < len(want) || got[:len(want)] != want {
		t.Errorf("lead's git config starts %q, want %q", got, want)
	}
}
