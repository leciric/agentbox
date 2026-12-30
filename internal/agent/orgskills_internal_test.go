package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/credentials"
	"agentbox/internal/paths"
	"agentbox/internal/skills"
	"agentbox/internal/state"
)

func TestMain(m *testing.M) {
	// No test asks Anthropic for a Claude organization's skills.
	FetchOrgSkills = func(context.Context, string) ([]skills.OrgSkill, error) {
		return nil, errors.New("no Anthropic in tests")
	}
	os.Exit(m.Run())
}

func orgSkill(name string) skills.OrgSkill {
	return skills.OrgSkill{ID: "skill_" + name, Name: name, Description: "d", UserInvocable: true, Files: []state.SkillFile{
		{Path: skills.File, Mode: 0o644, Content: []byte("---\nname: " + name + "\ndescription: d\n---\n")},
	}}
}

// A lead running Claude Code on an account gets its organization's skills
// beside the stored ones, a stored skill of the same name winning; a lead on
// another tool gets none, and the organization is asked once while fresh.
// Not parallel: it replaces FetchOrgSkills.
func TestLeadsGetTheirClaudeOrganizationsSkills(t *testing.T) {
	ctx := context.Background()
	creds := credentials.Store{Dir: t.TempDir()}
	if err := creds.SaveClaudeToken("work", "tok-lead-org-skills"); err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	prev := FetchOrgSkills
	FetchOrgSkills = func(_ context.Context, token string) ([]skills.OrgSkill, error) {
		asked.Add(1)
		if token != "tok-lead-org-skills" {
			t.Errorf("asked with %q", token)
		}
		return []skills.OrgSkill{orgSkill("release-notes"), orgSkill("review")}, nil
	}
	t.Cleanup(func() { FetchOrgSkills = prev })

	st := openInternalStore(t)
	files := []state.SkillFile{{Path: skills.File, Mode: 0o644, Content: []byte("---\nname: review\ndescription: mine\n---\n")}}
	if err := st.SetSkill(ctx, state.Skill{Name: "review", Description: "mine", Enabled: true}, files); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Creds: creds, Store: st, Paths: paths.Paths{Data: t.TempDir()}}
	lead := state.Agent{Project: "p", Name: state.LeadName, Role: state.RoleLead, AI: "claude", ClaudeAccount: "work"}
	if err := m.WriteSkills(ctx, lead); err != nil {
		t.Fatal(err)
	}
	home := m.Paths.LeadHome("p")
	if _, err := os.Stat(filepath.Join(home, ".claude/skills/release-notes", skills.File)); err != nil {
		t.Errorf("the organization's skill wasn't installed: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(home, ".claude/skills/review", skills.File)); string(got) != string(files[0].Content) {
		t.Errorf("review = %q, want the stored one", got)
	}

	if err := m.WriteSkills(ctx, lead); err != nil {
		t.Fatal(err)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("Anthropic was asked %d times, want once while the answer is fresh", n)
	}

	codex := lead
	codex.Project, codex.AI = "q", "codex"
	if err := m.WriteSkills(ctx, codex); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.Paths.LeadHome("q"), ".claude/skills/release-notes")); err == nil {
		t.Error("a Codex lead got Claude org skills")
	}
	if got := m.OrgSkills(ctx, "nobody"); got != nil {
		t.Errorf("an account with no token has %v", got)
	}
}

// A failed fetch keeps what the last one found, and a stale answer is used
// while the next is fetched.
func TestOrgSkillEntryKeepsWhatItHadOnAFailure(t *testing.T) {
	t.Parallel()
	e := &orgSkillEntry{}
	if !e.store([]skills.OrgSkill{orgSkill("a")}, nil) {
		t.Error("a first answer didn't count as a change")
	}
	if e.store(nil, errors.New("offline")) || len(e.skills) != 1 || e.ok {
		t.Errorf("after a failure: %+v", e)
	}
	if e.store([]skills.OrgSkill{orgSkill("a")}, nil) {
		t.Error("the same skills counted as a change")
	}
	if !e.store(nil, nil) || len(e.skills) != 0 {
		t.Error("the organization dropping its skills didn't take them away")
	}
	if time.Since(e.at) > time.Minute {
		t.Error("the answer's time wasn't recorded")
	}
}

// A first fetch that takes long, as offline, holds nobody up past their own
// patience, and what it brings later is there for the next.
// Not parallel: it replaces FetchOrgSkills.
func TestFirstOrgSkillsFetchIsNotWaitedOut(t *testing.T) {
	creds := credentials.Store{Dir: t.TempDir()}
	if err := creds.SaveClaudeToken("slow", "tok-slow-org-skills"); err != nil {
		t.Fatal(err)
	}
	answer := make(chan struct{})
	var asked atomic.Int32
	prev := FetchOrgSkills
	FetchOrgSkills = func(context.Context, string) ([]skills.OrgSkill, error) {
		asked.Add(1)
		<-answer
		return []skills.OrgSkill{orgSkill("late")}, nil
	}
	t.Cleanup(func() { FetchOrgSkills = prev })
	m := &Manager{Creds: creds, Store: openInternalStore(t), Paths: paths.Paths{Data: t.TempDir()}}
	impatient, cancel := context.WithCancel(context.Background())
	cancel()
	for range 2 {
		if got := m.OrgSkills(impatient, "slow"); got != nil {
			t.Fatalf("before the answer: %v", got)
		}
	}
	close(answer)
	if got := m.OrgSkills(context.Background(), "slow"); len(got) != 1 {
		t.Errorf("after the answer: %v, want the skill", got)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("fetched %d times, want once for all three", n)
	}
}

// The app's list of an organization's skills can end before the first fetch a
// chat started without waiting for: that chat gets them from the list's.
// Not parallel: it replaces FetchOrgSkills.
func TestListingOrgSkillsInstallsThemWhereTheFirstFetchWasNotWaitedFor(t *testing.T) {
	ctx := context.Background()
	creds := credentials.Store{Dir: t.TempDir()}
	if err := creds.SaveClaudeToken("raced", "tok-raced-org-skills"); err != nil {
		t.Fatal(err)
	}
	answer := make(chan struct{})
	var asked atomic.Int32
	prev := FetchOrgSkills
	FetchOrgSkills = func(context.Context, string) ([]skills.OrgSkill, error) {
		if asked.Add(1) == 1 {
			<-answer // the chat's, still under way when the list's answers
		}
		return []skills.OrgSkill{orgSkill("raced")}, nil
	}
	t.Cleanup(func() { FetchOrgSkills = prev })
	st := openInternalStore(t)
	if err := st.AddProject(ctx, state.Project{Name: "p", Root: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	lead := state.Agent{Project: "p", Name: state.LeadName, Role: state.RoleLead, AI: "claude", ClaudeAccount: "raced", Status: state.AgentReady}
	if err := st.AddAgent(ctx, lead); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Creds: creds, Store: st, Paths: paths.Paths{Data: t.TempDir()}}
	impatient, cancel := context.WithCancel(ctx)
	cancel()
	if got := m.OrgSkills(impatient, "raced"); got != nil {
		t.Fatalf("before the answer: %v", got)
	}
	for i := 0; asked.Load() == 0 && i < 1000; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	installed := filepath.Join(m.Paths.LeadHome("p"), ".claude/skills/raced", skills.File)
	if _, err := os.Stat(installed); err == nil {
		t.Fatal("installed before anything was fetched")
	}
	if list, err := m.ListOrgSkills(ctx, "raced"); err != nil || len(list) != 1 {
		t.Fatalf("the list = %v, %v", list, err)
	}
	var err error
	for range 1000 {
		if _, err = os.Stat(installed); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err != nil {
		t.Errorf("the chat that didn't wait never got the skill: %v", err)
	}
	close(answer)
}

// Two fetches at once, the chat's and the list's: the one begun last is what
// stays, whichever ends first.
func TestAnOlderOrgSkillsFetchDoesNotReplaceANewerOne(t *testing.T) {
	t.Parallel()
	before, after := []skills.OrgSkill{orgSkill("before")}, []skills.OrgSkill{orgSkill("after")}
	for _, newerFirst := range []bool{true, false} {
		e := &orgSkillEntry{}
		older, newer := e.begin(), e.begin()
		if newerFirst {
			e.take(newer, after, nil)
			if e.take(older, before, nil) || e.take(older, nil, errors.New("offline")) || !e.ok {
				t.Error("the older fetch counted")
			}
		} else if !e.take(older, before, nil) || !e.take(newer, after, nil) {
			t.Error("a newer answer didn't count as a change")
		}
		if len(e.skills) != 1 || e.skills[0].Name != "after" {
			t.Errorf("newer first %v: kept %+v", newerFirst, e.skills)
		}
	}
}
