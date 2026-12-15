package memory_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"agentbox/internal/memory"
)

// narrative writes a chat session's compaction narrative, as rollover does:
// a conversation_compacted event by the session's lead, and an episodic
// memory naming it.
func narrative(t *testing.T, s *memory.Store, project, lead, text string) {
	t.Helper()
	ctx := context.Background()
	ev, err := s.AppendEvent(ctx, memory.Event{Project: project, Agent: lead, Type: memory.EventConversationCompacted})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMemory(ctx, memory.Memory{
		Project: project, Kind: memory.KindEpisodic, Title: "The chat up to today",
		Content: text, Importance: 4, SourceEventID: ev.ID,
	}); err != nil {
		t.Fatal(err)
	}
}

func section(c memory.Context, kind string) (memory.ContextSection, bool) {
	for _, s := range c.Sections {
		if s.Kind == kind {
			return s, true
		}
	}
	return memory.ContextSection{}, false
}

// Each session of a project's chat compacts on its own, and most never do. A
// session's lead reads its own narrative, and the project's newer one beside
// it; a session with none of its own reads the project's newest, rather than
// nothing at all while the project's workers read it (#580).
func TestASessionReadsWhereTheOtherSessionsGotTo(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	narrative(t, s, "shop", "lead", "MAIN: the October work on the cart.")
	narrative(t, s, "shop", "lead.prod", "PROD: the login 500s were the session cookie.")

	build := func(session string) memory.Context {
		t.Helper()
		c, err := s.BuildContext(ctx, memory.ContextRequest{Project: "shop", For: memory.ForLead, Session: session})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// Main has its own, older narrative: it keeps it as its conversation, and
	// reads prod's newer one beside it.
	main := build("main")
	if st, ok := section(main, memory.SectionStory); !ok || !strings.Contains(st.Body, "MAIN:") || st.Title != "The conversation so far" {
		t.Errorf("main's own story = %+v", st)
	}
	if el, ok := section(main, memory.SectionElsewhere); !ok || !strings.Contains(el.Body, "PROD:") || !strings.Contains(el.Aside, "the prod session") {
		t.Errorf("main isn't told where prod got to:\n%s", main.Text)
	}

	// Prod's is the newest: nothing else to read.
	prod := build("prod")
	if _, ok := section(prod, memory.SectionElsewhere); ok || strings.Contains(prod.Text, "MAIN:") {
		t.Errorf("prod, whose narrative is the newest, was told an older one:\n%s", prod.Text)
	}

	// A session that never compacted reads the project's newest, and is told
	// it is another session's, not its own conversation.
	fresh := build("billing")
	st, ok := section(fresh, memory.SectionStory)
	if !ok || !strings.Contains(st.Body, "PROD:") {
		t.Fatalf("a new session has no story:\n%s", fresh.Text)
	}
	if st.Title == "The conversation so far" || !strings.Contains(st.Aside, "the prod session") {
		t.Errorf("a new session is told another's narrative as its own: %q (%s)", st.Title, st.Aside)
	}

	// A worker reads the project's newest, as it always has.
	agent, err := s.BuildContext(ctx, memory.ContextRequest{Project: "shop", For: memory.ForAgent})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(agent.Text, "PROD:") || strings.Contains(agent.Text, "MAIN:") {
		t.Errorf("a worker's story isn't the newest:\n%s", agent.Text)
	}
}

// A project with several sessions open, each with a long current task, and a
// real-sized memory. Before, every session's task was in working memory in
// full: a section never given up, which grew past what left room for the
// knowledge section, given up whole — so the chat's brief kept none of what
// the project knows, and spent half its budget.
func TestManySessionsLeaveRoomForWhatTheProjectKnows(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	long := func(seed string) string {
		return strings.TrimSpace(strings.Repeat(seed+" on the hub, the runner pods and the Helm chart. ", 8))
	}
	if _, err := s.SetWorkingMemory(ctx, "pool", memory.WorkingMemoryPatch{
		Goal: ptr("Make the agent pool solid"), CurrentTask: ptr(long("Main's task")),
	}); err != nil {
		t.Fatal(err)
	}
	for i := range 8 {
		if _, err := s.SetWorkingMemory(ctx, "pool", memory.WorkingMemoryPatch{
			CurrentTask: ptr(long(fmt.Sprintf("Session %d's task", i))), Session: fmt.Sprintf("s%d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	narrative(t, s, "pool", "lead.s0", long("The story so far"))
	for i := range 30 {
		if _, err := s.AddMemory(ctx, memory.Memory{
			Project: "pool", Kind: memory.KindDecision, Importance: 5,
			Title: fmt.Sprintf("Pool decision %d", i), Content: long("Why"),
		}); err != nil {
			t.Fatal(err)
		}
	}

	built, err := s.BuildContext(ctx, memory.ContextRequest{Project: "pool", For: memory.ForLead, Session: "s0", Budget: 1500})
	if err != nil {
		t.Fatal(err)
	}
	work, _ := section(built, memory.SectionWorking)
	if n := strings.Count(work.Body, "session:"); n != 5 {
		t.Errorf("working memory names %d other sessions, want 5:\n%s", n, work.Body)
	}
	if !strings.Contains(work.Body, "Other sessions: 3 more; project_state shows them") {
		t.Errorf("working memory doesn't say there are more sessions:\n%s", work.Body)
	}
	if !strings.Contains(work.Body, "Working on: Session 0's task") {
		t.Errorf("s0 doesn't read its own task as what it is working on:\n%s", work.Body)
	}
	know, ok := section(built, memory.SectionKnowledge)
	if !ok || know.Rows == 0 {
		t.Fatalf("the lead's brief kept nothing the project knows (%+v):\n%s", built.Stats, built.Text)
	}
	if !strings.Contains(know.Aside, "search_memory finds the rest") {
		t.Errorf("the knowledge was cut without saying so: %q", know.Aside)
	}
	if len(built.Referenced) == 0 || len(know.Memories) != know.Rows {
		t.Errorf("kept %d rows but referenced %d memories", know.Rows, len(know.Memories))
	}
	if built.Stats.Tokens > 1500 || built.Stats.Truncated {
		t.Errorf("the build overran: %+v", built.Stats)
	}
	if built.Stats.Tokens < 1100 {
		t.Errorf("the build left most of its budget unspent: %+v", built.Stats)
	}

	// A worker of s3 reads s3's task, and none of the other sessions'.
	agent, err := s.BuildContext(ctx, memory.ContextRequest{Project: "pool", For: memory.ForAgent, Session: "s3", Budget: 4000})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(agent.Text, "Working on: Session 3's task") || strings.Contains(agent.Text, "session:") ||
		!strings.Contains(agent.Text, "The story so far") { // s0's narrative, the project's newest
		t.Errorf("a worker's working memory:\n%s", agent.Text)
	}
}
