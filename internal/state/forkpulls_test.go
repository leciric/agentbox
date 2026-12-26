package state

import (
	"context"
	"reflect"
	"testing"
	"time"

	"agentbox/internal/api"
)

// What the user allowed holds at the commit they allowed, and only there.
func TestAForkPullIsAllowedAtOneCommit(t *testing.T) {
	s, ctx := openRemoveTest(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	pr := ForkPull{Project: "pawly", Number: 12, Title: "Faster", URL: "https://github.com/acme/pawly/pull/12",
		Author: "mallory", AuthorID: 666, Repo: "mallory/pawly", OwnerID: 666, HeadBranch: "main", HeadSHA: "aaa", SeenAt: now}
	if err := s.AllowForkPull(ctx, "pawly", 12, "aaa", now); err == nil {
		t.Error("a pull request AgentBox never read was allowed")
	}
	see := func() ForkPull {
		t.Helper()
		if err := s.SeeForkPull(ctx, pr); err != nil {
			t.Fatal(err)
		}
		all, err := s.ForkPulls(ctx, "pawly")
		if err != nil {
			t.Fatal(err)
		}
		return all[12]
	}
	if got := see(); !reflect.DeepEqual(got, pr) || got.AllowedNow() {
		t.Errorf("got %+v, allowed %v; want %+v, not allowed", got, got.AllowedNow(), pr)
	}
	if err := s.AllowForkPull(ctx, "pawly", 12, "aaa", now); err != nil {
		t.Fatal(err)
	}
	if got := see(); !got.AllowedNow() {
		t.Errorf("reading it again took the user's word away: %+v", got)
	}
	pr.HeadSHA = "bbb"
	if got := see(); got.AllowedNow() || got.AllowedSHA != "aaa" {
		t.Errorf("a push the user never saw is allowed: %+v", got)
	}
	if err := s.AllowForkPull(ctx, "pawly", 12, "", now); err != nil {
		t.Fatal(err)
	}
	pr.HeadSHA = "aaa"
	if got := see(); got.AllowedNow() || !got.AllowedAt.IsZero() {
		t.Errorf("taking it back left %+v", got)
	}
	if all, _ := s.ForkPulls(ctx, "other"); len(all) != 0 {
		t.Errorf("another project has %v", all)
	}
}

// Being listed as a fork's author says nothing about steering, nor the other
// way round.
func TestForkAuthorsAreAListOfTheirOwn(t *testing.T) {
	s, ctx := openRemoveTest(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	if err := s.AddForkAuthor(ctx, "pawly", PRSteerUser{ID: 7, Login: "ana", AddedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddPRSteerUser(ctx, "pawly", PRSteerUser{ID: 8, Login: "bob", AddedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddForkAuthor(ctx, "pawly", PRSteerUser{Login: "nobody"}); err == nil {
		t.Error("somebody without an account number was listed")
	}
	authors, err := s.ForkAuthors(ctx, "pawly")
	if err != nil || len(authors) != 1 || authors[0].ID != 7 {
		t.Errorf("authors = %v, %v", authors, err)
	}
	if st, _ := s.PRSteering(ctx, "pawly"); len(st.Users) != 1 || st.Users[0].ID != 8 {
		t.Errorf("who may steer = %v", st.Users)
	}
	if err := s.RemoveForkAuthor(ctx, "pawly", 8); err == nil {
		t.Error("removing somebody who isn't listed said nothing")
	}
	if err := s.RemoveForkAuthor(ctx, "pawly", 7); err != nil {
		t.Error(err)
	}
}

// An untrusted agent stays one through its row, the queue and the archive, and
// is given no connectors, its own included.
func TestAnUntrustedAgentStaysOne(t *testing.T) {
	s, ctx := openRemoveTest(t), context.Background()
	if err := s.AddProject(ctx, Project{Name: "pawly", Root: "/src/pawly", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	want := &api.UntrustedPull{Number: 12, Repo: "mallory/pawly", Author: "mallory", Ref: "refs/agentbox/pulls/12"}
	a := Agent{Project: "pawly", Name: "agent-01", Instance: "ab-pawly-agent-01", Status: AgentReady, CreatedAt: time.Now(), Untrusted: want}
	if err := s.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, err := s.Agent(ctx, "pawly", "agent-01")
	if err != nil || !reflect.DeepEqual(got.Untrusted, want) {
		t.Fatalf("Untrusted = %+v, %v", got.Untrusted, err)
	}
	for _, c := range []Connector{{Project: "pawly", Name: "linear", URL: "https://mcp.linear.app", Enabled: true}, {Project: "pawly", Agent: "agent-01", Name: "own", URL: "https://own.example", Enabled: true}} {
		if err := s.SetConnector(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if found, err := s.AgentConnectors(ctx, "pawly", "agent-01"); err != nil || len(found) != 0 {
		t.Errorf("it has connectors %v, %v", found, err)
	}
	if err := s.ArchiveAgent(ctx, got, "review it", ArchivedPR{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	past, err := s.ArchivedAgentByName(ctx, "pawly", "agent-01")
	if err != nil || !reflect.DeepEqual(past.Untrusted, want) {
		t.Errorf("archived, Untrusted = %+v, %v", past.Untrusted, err)
	}

	q := Agent{Project: "pawly", Name: "agent-02", Instance: "ab-pawly-agent-02", Status: AgentQueued, CreatedAt: time.Now()}
	if err := s.Enqueue(ctx, q, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	q.Untrusted = want
	if err := s.StartQueued(ctx, q); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Agent(ctx, "pawly", "agent-02"); !reflect.DeepEqual(got.Untrusted, want) {
		t.Errorf("started from the queue, Untrusted = %+v", got.Untrusted)
	}
	// A mark that can't be read isn't an agent that can be trusted.
	if _, err := s.db.ExecContext(ctx, `UPDATE agents SET untrusted = '{' WHERE name = 'agent-02'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Agent(ctx, "pawly", "agent-02"); err == nil {
		t.Error("an unreadable mark was taken for none")
	}
}
