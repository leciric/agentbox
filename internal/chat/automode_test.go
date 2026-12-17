package chat

import (
	"context"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// TestAutonomousModeChosen: an autonomous Claude Code agent runs in auto mode
// when the tool offers it, on full access when it doesn't or runs on another
// mode instead, and on whatever was chosen for it — bypass permissions by
// value or by kind — over either. Other tools' autonomous agents stay on full
// access, and an agent that asks keeps the tool's default.
func TestAutonomousModeChosen(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name        string
		ai          string
		autonomous  bool
		auto        bool
		autoRefused bool
		plan        bool
		stored      map[string]string
		want        string
	}{
		{name: "claude, auto offered", ai: "claude", autonomous: true, auto: true, want: "auto"},
		{name: "claude, auto offered, with plan", ai: "claude", autonomous: true, auto: true, plan: true, want: "auto"},
		{name: "claude, no auto", ai: "claude", autonomous: true, want: "bypassPermissions"},
		{name: "claude, auto runs on acceptEdits", ai: "claude", autonomous: true, auto: true, autoRefused: true, want: "bypassPermissions"},
		{name: "claude, bypass chosen", ai: "claude", autonomous: true, auto: true, stored: map[string]string{"mode": "bypassPermissions"}, want: "bypassPermissions"},
		{name: "claude, bypass chosen, with plan", ai: "claude", autonomous: true, auto: true, plan: true, stored: map[string]string{"mode": "bypassPermissions"}, want: "bypassPermissions"},
		{name: "claude, project full access", ai: "claude", autonomous: true, auto: true, stored: map[string]string{state.ChatOptionModeKind: "full_access"}, want: "bypassPermissions"},
		{name: "claude, asks", ai: "claude", auto: true, want: "default"},
		{name: "codex, auto_review offered", ai: "codex", autonomous: true, auto: true, want: "bypassPermissions"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			store := openStore(t)
			a := testAgent
			a.AI, a.Autonomous = c.ai, c.autonomous
			if c.stored != nil {
				if err := store.SaveChat(context.Background(), a.Project, a.Name, state.Chat{Options: c.stored}); err != nil {
					t.Fatal(err)
				}
			}
			tool := newFakeTool(answerHello)
			tool.auto, tool.autoRefused, tool.plan = c.auto, c.autoRefused, c.plan
			tool.values["mode"] = "default"
			m, _ := newManager(t, store, tool)
			if _, err := m.Start(a); err != nil {
				t.Fatal(err)
			}
			th := waitThread(t, m, a, "the mode", func(th api.ChatThread) bool {
				return th.Session.State == api.ChatReady && optionValue(th.Session, "mode") == c.want
			})
			if mode := optionValue(th.Session, "mode"); mode != c.want {
				t.Errorf("the mode is %q, want %q", mode, c.want)
			}
		})
	}
}
