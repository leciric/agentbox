package daemon

import (
	"context"
	"slices"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// The setting starts off, on agents alone, with every project in; what is
// left out is stored, so a project added later is included.
func TestAutoApproveSettings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	store := d.srv.store
	for _, name := range []string{"one", "two"} {
		if err := store.AddProject(ctx, state.Project{Name: name, Root: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	agent := func(project string) state.Agent { return state.Agent{Project: project, Name: "agent-01", AI: "claude"} }
	lead := state.Agent{Project: "one", Name: state.LeadName, Role: state.RoleLead, AI: "claude"}

	got, err := d.client.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.AutoApproveBypass || !got.AutoApproveAgents || got.AutoApproveLeads || got.AutoApproveExcluded == nil || len(got.AutoApproveExcluded) != 0 {
		t.Errorf("a fresh installation has %v %v %v %v", got.AutoApproveBypass, got.AutoApproveAgents, got.AutoApproveLeads, got.AutoApproveExcluded)
	}
	if d.srv.autoApprove(agent("one")) {
		t.Error("it applies before being turned on")
	}

	on := true
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{AutoApproveBypass: &on, AutoApproveExcluded: &[]string{"nowhere"}}); err == nil {
		t.Error("a project that doesn't exist was left out")
	}
	if d.srv.autoApprove(agent("one")) {
		t.Error("a refused change turned it on")
	}
	got, err = d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{AutoApproveBypass: &on, AutoApproveExcluded: &[]string{"two", "two"}})
	if err != nil || !got.AutoApproveBypass || !slices.Equal(got.AutoApproveExcluded, []string{"two"}) {
		t.Fatalf("settings = %v %v (%v)", got.AutoApproveBypass, got.AutoApproveExcluded, err)
	}
	if !d.srv.autoApprove(agent("one")) || d.srv.autoApprove(agent("two")) || !d.srv.autoApprove(agent("new")) || d.srv.autoApprove(lead) {
		t.Error("it covers the wrong chats")
	}
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{AutoApproveLeads: &on}); err != nil || !d.srv.autoApprove(lead) {
		t.Errorf("leads, included, aren't covered (%v)", err)
	}

	// Removed and added again, a project is a new one.
	if err := store.RemoveProject(ctx, "two"); err != nil {
		t.Fatal(err)
	}
	if left, err := store.AutoApproveExcluded(ctx); err != nil || len(left) != 0 {
		t.Errorf("after removing the project %v are left out (%v)", left, err)
	}
}
