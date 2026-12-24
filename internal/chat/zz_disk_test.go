package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

type gen struct{ r *rand.Rand }

var vocab = func() []string {
	r := rand.New(rand.NewSource(7))
	syl := strings.Fields("con tra ing er the of and re in ment ble ly ap pro ver ter ex sta te com or al ti on un der file test run ser ver da ta ba se lo ck wri te che ck")
	out := make([]string, 12000)
	for i := range out {
		for n := 1 + r.Intn(4); n > 0; n-- {
			out[i] += syl[r.Intn(len(syl))]
		}
	}
	return out
}()

func (g gen) text(n int) string {
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(vocab[int(math.Pow(g.r.Float64(), 3)*float64(len(vocab)))])
		if g.r.Intn(14) == 0 {
			b.WriteString(".\n")
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()[:n]
}

// size is log-normal around median, capped.
func (g gen) size(median, most int) int {
	return min(most, max(20, int(float64(median)*math.Exp(g.r.NormFloat64()))))
}

func TestZZBuild(t *testing.T) {
	path := os.Getenv("AB_DB")
	if path == "" {
		t.Skip()
	}
	st, err := state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(state.BenchPiecesTable); err != nil {
		t.Fatal(err)
	}
	g := gen{rand.New(rand.NewSource(1))}
	for a := 0; ; a++ {
		var pages, size int64
		_ = st.DB().QueryRow("PRAGMA page_count").Scan(&pages)
		size = pages * 4096
		if size > 1<<30 {
			fmt.Println("agents", a, "bytes", size)
			break
		}
		time.Sleep(150 * time.Millisecond) // the disk is shared
		for k := 0; k < 5; k++ {
			var rows []state.ChatItem
			for i := 0; i < 200; i++ {
				it := api.ChatItem{ID: newID(), CreatedAt: time.Now(), UpdatedAt: time.Now()}
				switch g.r.Intn(6) {
				case 0, 1:
					it.Kind, it.Text = "assistant", g.text(g.size(350, 8000))
				case 2:
					it.Kind, it.Text = "thought", g.text(g.size(500, 6000))
				default:
					it.Kind = "tool"
					it.Tool = &api.ChatTool{Name: "Bash", Title: g.text(60), Kind: "execute", Status: "completed", Output: g.text(g.size(1500, 20000))}
				}
				data, _ := json.Marshal(it)
				rows = append(rows, state.ChatItem{ID: it.ID, Position: int64(k*200 + i), Data: data})
			}
			if err := st.SaveChatItems(context.Background(), "old", fmt.Sprintf("agent-%03d", a), rows); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
}

// slowDiskFrom puts a simulated slow disk under SQLite (zz_slowdisk_test.go).
var slowDiskFrom func() (stop func(), report func() string)

func q(s string) string { b, _ := json.Marshal(s); return string(b) }

// stream says text at about 80 tokens a second.
func (g gen) stream(f *fakeTool, sid, kind, id, text string, end time.Time) {
	for text != "" && time.Now().Before(end) {
		n := min(len(text), 20+g.r.Intn(22))
		f.update(sid, fmt.Sprintf(`{"sessionUpdate":%q,"messageId":%q,"content":{"type":"text","text":%s}}`, kind, id, q(text[:n])))
		text = text[n:]
		time.Sleep(100 * time.Millisecond)
	}
}

func TestZZDisk(t *testing.T) {
	path := os.Getenv("AB_RUN")
	if path == "" {
		t.Skip()
	}
	secs := 60 * time.Second
	st, err := state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var holds, delays []time.Duration
	var total, waited, delayed time.Duration
	state.BenchHold = func(h, w time.Duration, who string) {
		mu.Lock()
		holds, total, waited = append(holds, h), total+h, waited+w
		if strings.Contains(who, "SaveChatItems") {
			delays, delayed = append(delays, h+w), delayed+h+w
		}
		mu.Unlock()
	}
	const chats = 6
	long, scale := os.Getenv("AB_LOAD") == "text", 1
	if os.Getenv("AB_LOAD") == "mid" {
		scale = 4
	}
	var slowOff func()
	slowReport := func() string { return "" }
	if slowDiskFrom != nil {
		if off, report := slowDiskFrom(); off != nil {
			slowOff, slowReport = off, report
		}
	}
	end := time.Now().Add(secs)
	var wal int64
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(250 * time.Millisecond):
				if i, err := os.Stat(path + "-wal"); err == nil {
					wal = max(wal, i.Size())
				}
			}
		}
	}()
	var ms []*Manager
	for i := range chats {
		g := gen{rand.New(rand.NewSource(int64(100 + i)))}
		f := newFakeTool(func(f *fakeTool, sid, _ string) acp.PromptResponse {
			time.Sleep(time.Duration(i) * 170 * time.Millisecond)
			for n := 0; time.Now().Before(end); n++ {
				id := fmt.Sprint("m", n)
				if long {
					g.stream(f, sid, "agent_message_chunk", id, g.text(6000+g.r.Intn(8000)), end)
					continue
				}
				g.stream(f, sid, "agent_thought_chunk", id+"t", g.text(g.size(400*scale, 4000*scale)), end)
				if g.r.Intn(10) < 7 {
					g.stream(f, sid, "agent_message_chunk", id, g.text(g.size(300*scale, 6000*scale)), end)
				}
				for k := range 1 + g.r.Intn(3) {
					tool := fmt.Sprint(id, "x", k)
					f.update(sid, fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":%q,"title":"ls","kind":"execute","status":"in_progress","rawInput":{"command":%s}}`, tool, q(g.text(120))))
					time.Sleep(time.Duration(g.size(700, 6000)) * time.Millisecond)
					f.update(sid, fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":%q,"status":"completed","rawOutput":%s}`, tool, q(g.text(g.size(1500, 20000)))))
				}
			}
			return acp.PromptResponse{StopReason: "end_turn"}
		})
		m := &Manager{Store: st, Launch: f.launch, Publish: func(api.ChatEvent) {}, Version: "test"}
		ms = append(ms, m)
		a := testAgent
		a.Name = fmt.Sprintf("agent-%02d", i)
		if _, err := m.Send(a, "go"); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(time.Until(end) + 1500*time.Millisecond)
	if slowOff != nil {
		slowOff()
	}
	for _, m := range ms {
		m.Close()
		m.Wait()
	}
	close(stop)
	var items, chars int
	_ = st.DB().QueryRow(`SELECT count(*), sum(length(data)) FROM chat_items WHERE project = 'hello'`).Scan(&items, &chars)
	_ = st.Close()
	slices.Sort(holds)
	slices.Sort(delays)
	ds := func(x float64) float64 { return float64(delays[int(x*float64(len(delays)-1))].Microseconds()) / 1000 }
	p := func(x float64) float64 { return float64(holds[int(x*float64(len(holds)-1))].Microseconds()) / 1000 }
	fmt.Printf("RESULT writes=%d hold_total_ms=%d hold_p50=%.1f hold_p99=%.1f hold_max=%.1f wait_ms=%d wal_mb=%.1f items=%d chars=%d save_total_ms=%d save_p95=%.1f save_max=%.1f%s\n",
		len(holds), total.Milliseconds(), p(.5), p(.99), p(1), waited.Milliseconds(), float64(wal)/1e6, items, chars, delayed.Milliseconds(), ds(.95), ds(1), slowReport())
}
