package daemon

import (
	"context"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/skills"
	"agentbox/internal/state"
)

// Accounts on one organization list its skills once, naming both; an account
// with none, or none stored, adds nothing.
func TestOrgSkillsMergeAcrossAccounts(t *testing.T) {
	t.Parallel()
	creds := credentials.Store{Dir: t.TempDir()}
	for _, a := range []string{"work", "work2", "personal"} {
		if err := creds.SaveClaudeToken(a, "tok-"+a); err != nil {
			t.Fatal(err)
		}
	}
	fetch := func(_ context.Context, account string) []api.OrgSkill {
		if account != "work" && account != "work2" {
			return nil
		}
		return toAPIOrgSkills([]skills.OrgSkill{
			{Name: "zeta", Description: "z", Files: []state.SkillFile{{Path: "SKILL.md", Content: []byte("---\nname: zeta\n---\n")}, {Path: "a.txt", Content: []byte("12")}}},
			{Name: "alpha", Description: "a"},
		})
	}
	// "" is the default account, work, the first saved: named once.
	got := orgSkillsOf(context.Background(), creds, []string{"", "work", "work2", "personal", "missing-but-valid"}, fetch)
	if len(got) != 2 || got[0].Name != "alpha" || got[1].Name != "zeta" {
		t.Fatalf("got %+v", got)
	}
	if z := got[1]; len(z.Accounts) != 2 || z.Accounts[0] != "work" || z.Accounts[1] != "work2" || z.FileCount != 2 || z.Size != int64(len("---\nname: zeta\n---\n")+2) || z.Content == "" {
		t.Errorf("zeta = %+v", z)
	}
	if got := orgSkillsOf(context.Background(), credentials.Store{Dir: t.TempDir()}, []string{""}, fetch); got == nil || len(got) != 0 {
		t.Errorf("with no account stored: %#v, want an empty list", got)
	}
}

// The API never fails over an organization it can't reach: the tests'
// Anthropic is a port nothing listens on.
func TestOrgSkillsAPIShowsNothingWhenAnthropicCantBeReached(t *testing.T) {
	t.Parallel()
	d, _, _ := skillsDaemon(t)
	if err := d.srv.manager(nil).Creds.SaveClaudeToken("work", "tok-unreachable"); err != nil {
		t.Fatal(err)
	}
	for _, account := range []*string{nil, new(string)} {
		got, err := d.client.OrgSkills(context.Background(), account, "")
		if err != nil || len(got) != 0 {
			t.Errorf("account %v: %v, %v", account, got, err)
		}
	}
	if got, err := d.client.OrgSkills(context.Background(), nil, "hello-stack"); err != nil || len(got) != 0 {
		t.Errorf("project: %v, %v", got, err)
	}
}
