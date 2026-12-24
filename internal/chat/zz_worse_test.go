package chat

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// fillWAL saves chat items until the WAL has frames frames.
func fillWAL(t *testing.T, st *state.Store, path string, frames int64) {
	g := gen{rand.New(rand.NewSource(3))}
	for i := 0; ; i++ {
		if info, err := os.Stat(path + "-wal"); err == nil && info.Size() >= frames*4120 {
			return
		}
		it := api.ChatItem{ID: fmt.Sprint("w", i), Kind: "assistant", Text: g.text(g.size(350, 8000)), CreatedAt: time.Now(), UpdatedAt: time.Now()}
		data, _ := json.Marshal(it)
		if err := st.SaveChatItems(context.Background(), "old", fmt.Sprintf("agent-%03d", i%40), []state.ChatItem{{ID: it.ID, Position: int64(5000 + i), Data: data}}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestZZWorse is what a larger WAL costs: reads, the start after kill -9 and one checkpoint of it all.
func TestZZWorse(t *testing.T) {
	dir := os.Getenv("AB_WORSE")
	if dir == "" {
		t.Skip()
	}
	ctx := context.Background()
	path := filepath.Join(dir, "state.db")
	var frames int64
	_, _ = fmt.Sscan(os.Getenv("AB_FRAMES"), &frames)
	if os.Getenv("AB_CHILD") != "" {
		st, err := state.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		fillWAL(t, st, path, frames)
		fmt.Println("READY")
		select {}
	}
	cmd := exec.Command(os.Args[0], "-test.run", "TestZZWorse$")
	cmd.Env = append(os.Environ(), "AB_CHILD=1")
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for s := bufio.NewScanner(out); s.Scan() && s.Text() != "READY"; {
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	info, err := os.Stat(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	start := time.Now()
	st, err := state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ChatItems(ctx, "old", "agent-001"); err != nil {
		t.Fatal(err)
	}
	opened := time.Since(start)
	median := func(read func(i int) error) float64 {
		var took []time.Duration
		for i := range 60 {
			s := time.Now()
			if err := read(i); err != nil {
				t.Fatal(err)
			}
			took = append(took, time.Since(s))
		}
		slices.Sort(took)
		return ms(took[30])
	}
	chat := median(func(i int) error {
		_, err := st.ChatItems(ctx, "old", fmt.Sprintf("agent-%03d", i%40))
		return err
	})
	search := median(func(i int) error {
		_, _, err := st.SearchChats(ctx, state.ChatSearch{Query: vocab[4000+i], Project: "old", Agent: fmt.Sprintf("agent-%03d", i%40)})
		return err
	})
	// The one checkpoint, with a chat saving through it.
	var mu sync.Mutex
	var longest time.Duration
	state.BenchHold = func(h, w time.Duration, _ string) { mu.Lock(); longest = max(longest, h+w); mu.Unlock() }
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
				_ = st.SaveChatItems(ctx, "old", "agent-000", []state.ChatItem{{ID: "during", Position: 9999, Data: fmt.Appendf(nil, `{"id":"during","kind":"thought","text":"%d"}`, i)}})
			}
		}
	}()
	var a, b, c int
	start = time.Now()
	if err := st.DB().QueryRow("PRAGMA wal_checkpoint(PASSIVE)").Scan(&a, &b, &c); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	close(stop)
	<-stopped
	fmt.Printf("WORSE frames=%d wal_mb=%.1f open_ms=%.1f chat_ms=%.2f search_ms=%.2f checkpoint_ms=%.1f save_during_max_ms=%.1f\n",
		frames, float64(info.Size())/1e6, ms(opened), chat, search, ms(took), ms(longest))
	_ = st.Close()
}
