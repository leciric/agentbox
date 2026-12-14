package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
)

// An instruction the lead remembers lands in its brief's own section, and
// leaves it when it is superseded or resolved, for one held in this project
// and one held in every project alike.
func TestLeadInstructionsReachItsBrief(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	if err := (credentials.Store{Dir: d.paths.Credentials()}).SaveClaudeToken("", "test-token"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.srv.manager(nil).EnsureLead(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	lead := api.NewClient(d.srv.leadSocketPath("hello-stack")).LeadMemory()
	section := func() string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(d.paths.LeadHome("hello-stack"), "AGENTBOX.md"))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		start := strings.Index(s, "## What the user told you to always do")
		end := strings.Index(s, "## Project notes")
		if start < 0 || end < start {
			t.Fatalf("no instructions section in the lead's brief:\n%s", s)
		}
		return s[start:end]
	}

	merge, err := lead.AddMemory(ctx, api.AddMemoryRequest{Kind: api.MemoryKindInstruction, Title: "Always merge my PRs"})
	if err != nil {
		t.Fatal(err)
	}
	one, err := lead.AddMemory(ctx, api.AddMemoryRequest{Kind: api.MemoryKindInstruction,
		Title: "One agent at a time", Scope: api.MemoryScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if got := section(); !strings.Contains(got, "Always merge my PRs") || !strings.Contains(got, "One agent at a time") {
		t.Fatalf("the brief's instructions:\n%s", got)
	}

	if _, err := lead.AddMemory(ctx, api.AddMemoryRequest{Kind: api.MemoryKindInstruction,
		Title: "Never merge my PRs", SupersedesID: merge.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := lead.ResolveMemory(ctx, one.ID, "the user dropped it"); err != nil {
		t.Fatal(err)
	}
	got := section()
	if !strings.Contains(got, "Never merge my PRs") || strings.Contains(got, "Always merge") || strings.Contains(got, "One agent") {
		t.Fatalf("the brief's instructions after superseding and resolving:\n%s", got)
	}
}
