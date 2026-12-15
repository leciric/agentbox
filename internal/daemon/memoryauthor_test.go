package daemon

import (
	"context"
	"testing"

	"agentbox/internal/memory"
)

// A distillation is written as distilled, and its claim to replace a lead's
// memory is held rather than applied: the lead's stays live, the distilled
// one is written beside it, and the pass counts it as written, not
// superseded. Replacing its own kind's still works.
func TestDistillationCantReplaceTheLeadsMemory(t *testing.T) {
	t.Parallel()
	d, lead := consolidationProject(t)
	ctx := context.Background()
	store := d.srv.memory()
	leads, err := store.AddMemory(ctx, memory.Memory{Project: lead.Project, Kind: memory.KindProject,
		Title: "The API listens on 7777", Author: memory.AuthorLead})
	if err != nil {
		t.Fatal(err)
	}
	modelled, err := store.AddMemory(ctx, memory.Memory{Project: lead.Project, Kind: memory.KindProject,
		Title: "CI runs on Linux", Author: memory.AuthorDistilled})
	if err != nil {
		t.Fatal(err)
	}
	var pass memory.Pass
	err = d.srv.applyDistillation(ctx, lead, &pass, distillation{Supersede: []distilled{
		{Replaces: leads.ID, Kind: memory.KindProject, Title: "The API listens on 8080"},
		{Replaces: modelled.ID, Kind: memory.KindProject, Title: "CI runs on Linux and macOS"},
	}}, "{}")
	if err != nil {
		t.Fatal(err)
	}
	if pass.MemoriesSuperseded != 1 || pass.MemoriesWritten != 1 {
		t.Errorf("the pass superseded %d and wrote %d, want 1 and 1", pass.MemoriesSuperseded, pass.MemoriesWritten)
	}
	if got, _ := store.Memory(ctx, lead.Project, leads.ID); !got.Live() {
		t.Error("the distillation replaced the lead's memory")
	}
	if got, _ := store.Memory(ctx, lead.Project, modelled.ID); got.Live() {
		t.Error("the distillation didn't replace its own memory")
	}
	live, err := store.Memories(ctx, lead.Project, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range live {
		if m.ID != leads.ID && m.Author != memory.AuthorDistilled {
			t.Errorf("%q is the %s's, want distilled", m.Title, m.Author)
		}
	}
	held, err := store.Events(ctx, lead.Project, memory.EventFilter{Types: []string{memory.EventSupersedeHeld}})
	if err != nil || len(held) != 1 {
		t.Errorf("%d held events, %v; want 1", len(held), err)
	}
}
