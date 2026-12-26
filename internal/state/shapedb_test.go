package state

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
)

// A generated state.db of the shape of one that has been in use for a year:
// most of it chat_items, most of that tool calls, most of those of archived
// agents. What the tools read, ran and changed is real text — this
// repository's files and git history — because how well a tool call compresses
// is the question, and random words answer another one. Nothing here ever
// opens anybody's own database.

// corpus is what the generated agents work on.
type corpus struct {
	files   []corpusFile
	outputs []string // what commands printed
	hunks   []api.ChatDiff
	prose   []string // sentences, from the comments and the docs
}

type corpusFile struct {
	path  string
	lines []string
}

func loadCorpus(t testing.TB) *corpus {
	t.Helper()
	root := filepath.Join("..", "..")
	run := func(args ...string) string {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = root
		b, err := cmd.Output()
		if err != nil {
			t.Skipf("%s: %v", strings.Join(args, " "), err)
		}
		return string(b)
	}
	c := &corpus{}
	for _, p := range strings.Fields(run("git", "ls-files", "*.go", "*.ts", "*.tsx", "*.md", "*.rs", "*.yml")) {
		b, err := os.ReadFile(filepath.Join(root, p))
		if err != nil || len(b) < 500 || len(b) > 400<<10 {
			continue
		}
		c.files = append(c.files, corpusFile{p, strings.Split(string(b), "\n")})
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			if s, ok := strings.CutPrefix(l, "// "); (ok || strings.HasSuffix(p, ".md")) && len(s) > 50 {
				c.prose = append(c.prose, s)
			}
		}
	}
	for _, args := range [][]string{
		{"git", "log", "-400", "--stat"},
		{"git", "log", "-300", "--oneline"},
		{"git", "log", "-60", "-p", "--no-color"},
		{"git", "grep", "-n", "func Test"},
		{"git", "grep", "-n", "ctx context.Context"},
		{"git", "grep", "-n", "className="},
		{"ls", "-laR", "internal"},
		{"go", "vet", "-json", "./internal/redact"},
	} {
		if out := run(args...); out != "" {
			c.outputs = append(c.outputs, out)
		}
	}
	var old, new strings.Builder
	path := ""
	flush := func() {
		if old.Len()+new.Len() > 0 && path != "" {
			c.hunks = append(c.hunks, api.ChatDiff{Path: path, OldText: old.String(), NewText: new.String(), Created: old.Len() == 0})
		}
		old.Reset()
		new.Reset()
	}
	for _, l := range strings.Split(run("git", "log", "-150", "-p", "--no-color", "-U4"), "\n") {
		switch {
		case strings.HasPrefix(l, "+++ b/"):
			path = l[6:]
		case strings.HasPrefix(l, "@@"), strings.HasPrefix(l, "diff "):
			flush()
		case strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++"):
			new.WriteString(l[1:] + "\n")
		case strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---"):
			old.WriteString(l[1:] + "\n")
		case strings.HasPrefix(l, " "):
			old.WriteString(l[1:] + "\n")
			new.WriteString(l[1:] + "\n")
		}
	}
	return c
}

const alnum = "0123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

func randText(r *rand.Rand, set string, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = set[r.IntN(len(set))]
	}
	return string(b)
}

func (c *corpus) say(r *rand.Rand, sentences int) string {
	var b strings.Builder
	for i := range sentences {
		if i > 0 {
			b.WriteString([]string{" ", " ", "\n\n", "\n- "}[r.IntN(4)])
		}
		b.WriteString(c.prose[r.IntN(len(c.prose))])
	}
	return b.String()
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[len(s)-n:], "")
}

// tool is one tool call of an agent working on files.
func (c *corpus) tool(r *rand.Rand, files []corpusFile, cwd string) *api.ChatTool {
	t := &api.ChatTool{CallID: "toolu_01" + randText(r, alnum, 22), Status: "completed"}
	f := files[r.IntN(len(files))]
	abs := cwd + "/" + f.path
	switch p := r.IntN(100); {
	case p < 30: // Read
		from := r.IntN(len(f.lines))
		var b strings.Builder
		for i := from; i < min(len(f.lines), from+20+r.IntN(250)); i++ {
			fmt.Fprintf(&b, "%d\t%s\n", i+1, f.lines[i])
		}
		t.Name, t.Kind, t.Title, t.Paths, t.Line = "Read", "read", "Read "+f.path, []string{abs}, from+1
		t.Output = tail(b.String(), 8<<10)
	case p < 75: // Bash
		t.Name, t.Kind = "Bash", "execute"
		out := c.outputs[r.IntN(len(c.outputs))]
		from := r.IntN(len(out))
		n := []int{60, 300, 900, 2500, 6000, 12000}[r.IntN(6)]
		t.Output = tail(strings.ToValidUTF8(out[from:min(len(out), from+n)], ""), 8<<10)
		t.Command = fmt.Sprintf("cd %s && grep -n %q %s | head -%d; sed -n %d,%dp %s", cwd, strings.TrimSpace(tail(f.lines[r.IntN(len(f.lines))], 30)), f.path, 10+r.IntN(90), r.IntN(500), 500+r.IntN(500), f.path)
		t.Title = t.Command
	case p < 92: // Edit
		h := c.hunks[r.IntN(len(c.hunks))]
		h.Path = cwd + "/" + h.Path
		if len(h.OldText) > 12<<10 || len(h.NewText) > 12<<10 {
			h.OldText, h.NewText = tail(h.OldText, 12<<10), tail(h.NewText, 12<<10)
		}
		t.Name, t.Kind, t.Title, t.Paths, t.Diffs = "Edit", "edit", "Edit "+h.Path, []string{h.Path}, []api.ChatDiff{h}
		t.Output = "The file " + h.Path + " has been updated successfully."
	default:
		t.Name, t.Kind, t.Title = "mcp__memory__search_memory", "other", "search_memory"
		t.Output = c.say(r, 5+r.IntN(20))
	}
	return t
}

// shape is how much of what to generate. The one measured had 462,000 items
// in about 1,150 agents, 800 of 1,066 MB of them archived.
type shape struct {
	archived, live, items int
}

// generate fills s: agents four at a time, a turn after another, each tool
// call saved as it starts and again as it ends, which is what leaves
// chat_items' pages half empty.
func (c *corpus) generate(t testing.TB, s *Store, sh shape, seed uint64) {
	t.Helper()
	ctx := context.Background()
	r := rand.New(rand.NewPCG(seed, 1))
	if err := s.AddProject(ctx, Project{Name: "shop", Root: "/src/shop"}); err != nil {
		t.Fatal(err)
	}
	type worker struct {
		name  string
		files []corpusFile
		left  int
		pos   int64
	}
	start := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	total, next := sh.archived+sh.live, 0
	hire := func() *worker {
		if next >= total {
			return nil
		}
		next++
		// Archived and live ones mixed: they are, by when they were made.
		name := fmt.Sprintf("agent-%04d", next)
		if next%max(1, total/max(1, sh.live)) == 0 && sh.live > 0 {
			name = "live-" + name
		}
		if strings.HasPrefix(name, "live-") {
			if err := s.AddAgent(ctx, Agent{Project: "shop", Name: name, Instance: "ab-" + name, AI: "claude", Status: "ready"}); err != nil {
				t.Fatal(err)
			}
		} else if _, err := s.db.ExecContext(ctx, `INSERT INTO archived_agents (project, name, id, title, task, ai, branch, created_at, archived_at) VALUES ('shop', ?, ?, ?, '', 'claude', ?, ?, ?)`,
			name, name, c.prose[r.IntN(len(c.prose))], "agentbox/"+name, start.Unix(), start.Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
		w := &worker{name: name, left: sh.items/4 + r.IntN(sh.items*3/2)}
		for range 12 {
			w.files = append(w.files, c.files[r.IntN(len(c.files))])
		}
		return w
	}
	workers := []*worker{hire(), hire(), hire(), hire()}
	for busy := true; busy; {
		busy = false
		for i, w := range workers {
			if w == nil {
				continue
			}
			busy = true
			turn := randText(r, "0123456789abcdef", 16)
			cwd := "/var/lib/agentbox/worktrees/shop/" + w.name
			var batch, first []ChatItem
			add := func(kind string, it api.ChatItem) {
				start = start.Add(time.Duration(r.IntN(4_000_000_000)))
				it.ID, it.Turn, it.Kind, it.CreatedAt = randText(r, "0123456789abcdef", 16), turn, kind, start
				it.UpdatedAt = start.Add(time.Duration(r.IntN(2_000_000_000)))
				if it.Tool != nil {
					begun := it
					begun.Tool = &api.ChatTool{CallID: it.Tool.CallID, Name: it.Tool.Name, Title: it.Tool.Title, Kind: it.Tool.Kind, Status: "pending"}
					b, _ := json.Marshal(begun)
					first = append(first, ChatItem{ID: it.ID, Position: w.pos, Data: b})
				}
				b, err := json.Marshal(it)
				if err != nil {
					t.Fatal(err)
				}
				batch = append(batch, ChatItem{ID: it.ID, Position: w.pos, Data: b})
				w.pos++
			}
			for range 12 {
				switch p := r.IntN(100); {
				case p < 3:
					add("user", api.ChatItem{Text: c.say(r, 4+r.IntN(20)), Result: &api.ChatTurnResult{State: "completed", EndedAt: start}})
				case p < 20:
					add("assistant", api.ChatItem{Text: c.say(r, 1+r.IntN(8))})
				case p < 35:
					add("thought", api.ChatItem{Text: c.say(r, 1+r.IntN(10))})
				default:
					add("tool", api.ChatItem{Tool: c.tool(r, w.files, cwd)})
				}
			}
			for _, items := range [][]ChatItem{first, batch} {
				if err := s.SaveChatItems(ctx, "shop", w.name, items); err != nil {
					t.Fatal(err)
				}
			}
			if w.left -= 12; w.left <= 0 {
				workers[i] = hire()
			}
		}
	}
}
