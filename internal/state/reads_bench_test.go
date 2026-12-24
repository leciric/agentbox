package state

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/trace"
)

// BenchmarkReads is what the daemon reads most, one of each a round: a setting,
// every agent, and a chat of 500 items. With spans, as the daemon runs, and
// without a recorder.
func BenchmarkReads(b *testing.B) {
	ctx := context.Background()
	dir := b.TempDir()
	s, err := Open(filepath.Join(dir, "state.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.AddProject(ctx, Project{Name: "shop", Root: "/src/shop"}); err != nil {
		b.Fatal(err)
	}
	for i := range 30 {
		name := fmt.Sprintf("agent-%02d", i)
		if err := s.AddAgent(ctx, Agent{Project: "shop", Name: name, Instance: "ab-shop-" + name, AI: "claude", Status: "ready"}); err != nil {
			b.Fatal(err)
		}
	}
	items := make([]ChatItem, 500)
	for i := range items {
		items[i] = ChatItem{ID: fmt.Sprint(i), Position: int64(i), Data: []byte(`{"kind":"assistant","text":"` + strings.Repeat("words ", 60) + `"}`)}
	}
	if err := s.SaveChatItems(ctx, "shop", "agent-01", items); err != nil {
		b.Fatal(err)
	}
	if err := s.SetSetting(ctx, "bench", "1"); err != nil {
		b.Fatal(err)
	}
	reads := map[string]func() error{
		"setting": func() error { _, err := s.Setting(ctx, "bench"); return err },
		"agents":  func() error { _, err := s.Agents(ctx, "shop"); return err },
		"chat":    func() error { _, err := s.ChatItems(ctx, "shop", "agent-01"); return err },
	}
	for _, traced := range []bool{false, true} {
		for _, name := range []string{"setting", "agents", "chat"} {
			b.Run(fmt.Sprintf("%s/spans=%v", name, traced), func(b *testing.B) {
				if traced {
					rec, err := trace.Open(b.TempDir())
					if err != nil {
						b.Fatal(err)
					}
					trace.SetDefault(rec)
					defer func() { trace.SetDefault(nil); _ = rec.Close() }()
				}
				b.ReportAllocs()
				for b.Loop() {
					if err := reads[name](); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
