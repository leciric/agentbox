package share

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"html/template"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/timeline"
)

// How much of a moment a replay's page keeps: the page holds every moment of
// the run at once, where the app reads a page of them at a time.
const (
	maxReplayText    = 6_000
	maxReplayCommand = 1_000
	maxReplayOutput  = 1_500
	maxReplayLines   = 24
)

//go:embed replay.html.tmpl
var replaySource string

var replayPage = template.Must(template.Must(page.Clone()).New("replay").Parse(replaySource))

// replayView is what the page's script plays: an api.Replay with the moments
// in it, their words already HTML, and the pictures as data URLs.
type replayView struct {
	Title, Project, Agent, AI string
	Exported                  time.Time
	Repo                      string
	Run                       replayRun
}

type replayRun struct {
	Start   time.Time          `json:"start"`
	Length  int64              `json:"length"`
	Times   []int64            `json:"times"`
	Kinds   []string           `json:"kinds"`
	Moments []replayMoment     `json:"moments"`
	Marks   []replayMark       `json:"marks"`
	Files   []string           `json:"files"`
	Changes []api.ReplayChange `json:"changes"`
	Media   []replayMedia      `json:"media"`
}

type replayMoment struct {
	HTML     template.HTML `json:"html,omitempty"`
	Command  string        `json:"command,omitempty"`
	Output   string        `json:"output,omitempty"`
	Lines    []string      `json:"lines,omitempty"`
	Paths    []string      `json:"paths,omitempty"`
	Status   string        `json:"status,omitempty"`
	Subagent bool          `json:"subagent,omitempty"`
}

type replayMark struct {
	Kind  string        `json:"kind"`
	At    int64         `json:"at"`
	Title string        `json:"title"`
	HTML  template.HTML `json:"html,omitempty"`
	Ref   string        `json:"ref,omitempty"`
}

type replayMedia struct {
	At    int64  `json:"at"`
	Until int64  `json:"until,omitempty"` // a recording's end; its picture is one frame of it
	Name  string `json:"name"`
	Src   string `json:"src"`
}

// WriteReplay writes a run as a page that plays it: the same scrubber, marks
// and moments as the app's replay, with everything it shows inside it. run
// is about whose it is, and what is what happened.
//
// It is what goes in that is redacted, before anything is cut to length: a
// secret cut in half would no longer be recognised, and half of it would
// leave with the page.
func WriteReplay(w io.Writer, run Run, what timeline.Run, opt Options) error {
	r := opt.Redactor
	what = r.replay(what)
	index := timeline.Index(what)
	v := replayView{
		Title: r.Redact(run.Title), Project: run.Project, Agent: run.Agent, AI: aiName(run.AI),
		Exported: run.Exported.UTC(), Repo: Repo,
		Run: replayRun{
			Start: index.Start, Length: index.End.Sub(index.Start).Milliseconds(), Times: index.Times, Kinds: index.Kinds,
			Moments: make([]replayMoment, 0, len(index.Times)), Marks: make([]replayMark, 0, len(index.Marks)),
			Files: index.Files, Changes: index.Changes, Media: []replayMedia{},
		},
	}
	for _, m := range timeline.Moments(what.Items) {
		whole := m.Whole(index.Working)
		out := replayMoment{
			Command: firstOf(whole.Command, maxReplayCommand), Output: lastOf(whole.Output, maxReplayOutput),
			Lines: whole.Lines[:min(len(whole.Lines), maxReplayLines)], Paths: whole.Paths, Status: whole.Status, Subagent: whole.Subagent,
		}
		if whole.Text != "" {
			out.HTML = markdown(firstOf(whole.Text, maxReplayText))
		}
		v.Run.Moments = append(v.Run.Moments, out)
		if v.Title == "" && whole.Kind == api.TimelineKindTask {
			v.Title = firstLine(whole.Text)
		}
	}
	if v.Title == "" {
		v.Title = run.Agent
	}
	for _, m := range index.Marks {
		mark := replayMark{Kind: m.Kind, At: m.At, Title: m.Title, Ref: m.Ref}
		if m.Text != "" {
			mark.HTML = markdown(firstOf(m.Text, maxReplayText))
		}
		v.Run.Marks = append(v.Run.Marks, mark)
	}
	budget := opt.MaxPictureBytes
	if budget == 0 {
		budget = defaultPictureBytes
	}
	for _, m := range index.Media {
		if opt.Picture == nil {
			break
		}
		pic, ok := opt.Picture(m)
		if !ok || len(pic.Data) > budget {
			continue
		}
		budget -= len(pic.Data)
		at := m.CreatedAt.Sub(index.Start).Milliseconds()
		out := replayMedia{At: at, Name: m.Name, Src: "data:" + pic.Mime + ";base64," + base64.StdEncoding.EncodeToString(pic.Data)}
		if m.Kind == "recording" {
			out.Until = at + int64(max(m.Meta.Duration, m.Meta.Recorded)*1000)
		}
		v.Run.Media = append(v.Run.Media, out)
	}
	var b bytes.Buffer
	if err := replayPage.Execute(&b, v); err != nil {
		return err
	}
	_, err := w.Write(b.Bytes())
	return err
}

// replay is run with every string a replay shows of it passed through r. The
// run's own items stay as they are: they are the chat's.
func (r Redactor) replay(run timeline.Run) timeline.Run {
	// A long run is tens of megabytes to look through, all of it, since a
	// secret can be anywhere in it: a few at a time.
	items := make([]api.ChatItem, len(run.Items))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(4, runtime.GOMAXPROCS(0)) {
		wg.Go(func() {
			for i := next.Add(1) - 1; i < int64(len(items)); i = next.Add(1) - 1 {
				items[i] = r.item(run.Items[i])
			}
		})
	}
	wg.Wait()
	run.Items = items
	run.Media = mapped(run.Media, func(m api.MediaItem) api.MediaItem {
		m.Name, m.Path = r.Redact(m.Name), ""
		return m
	})
	run.Questions = mapped(run.Questions, func(q timeline.Question) timeline.Question {
		q.Text, q.Answer = r.Redact(q.Text), r.Redact(q.Answer)
		return q
	})
	files := func(list []timeline.Change) []timeline.Change {
		return mapped(list, func(c timeline.Change) timeline.Change {
			c.Path = r.Redact(c.Path)
			return c
		})
	}
	run.Commits = mapped(run.Commits, func(c timeline.Commit) timeline.Commit {
		c.Subject, c.Files = r.Redact(c.Subject), files(c.Files)
		return c
	})
	run.Checkpoints = mapped(run.Checkpoints, func(c timeline.Checkpoint) timeline.Checkpoint {
		c.Files = files(c.Files)
		return c
	})
	if run.PR != nil {
		pr := *run.PR
		pr.Title = r.Redact(pr.Title)
		run.PR = &pr
	}
	return run
}

// item is it with every string a replay shows of it redacted.
func (r Redactor) item(it api.ChatItem) api.ChatItem {
	it.Text = r.Redact(it.Text)
	if it.Steer != nil {
		steer := *it.Steer
		steer.Text = r.Redact(steer.Text)
		it.Steer = &steer
	}
	if it.Tool != nil {
		t := *it.Tool
		t.Name, t.Title, t.Command, t.Output, t.Paths = r.Redact(t.Name), r.Redact(t.Title), r.Redact(t.Command), r.Redact(t.Output), r.all(t.Paths)
		diffs := make([]api.ChatDiff, len(t.Diffs))
		for j, d := range t.Diffs {
			d.Path, d.OldText, d.NewText = r.Redact(d.Path), r.Redact(d.OldText), r.Redact(d.NewText)
			diffs[j] = d
		}
		t.Diffs = diffs
		it.Tool = &t
	}
	if it.Subagent != nil {
		sub := *it.Subagent
		sub.Task = r.Redact(sub.Task)
		it.Subagent = &sub
	}
	if it.Permission != nil {
		p := *it.Permission
		p.Title, p.Detail = r.Redact(p.Title), r.Redact(p.Detail)
		// The option chosen is the answer a replay shows, and "always allow"
		// ones name the command. Outcome is an option's ID, so both change
		// alike.
		p.Outcome = r.Redact(p.Outcome)
		p.Options = mapped(p.Options, func(o api.ChatPermissionOption) api.ChatPermissionOption {
			o.ID, o.Name = r.Redact(o.ID), r.Redact(o.Name)
			return o
		})
		it.Permission = &p
	}
	plan := make([]api.ChatPlanEntry, len(it.Plan))
	for j, e := range it.Plan {
		e.Content = r.Redact(e.Content)
		plan[j] = e
	}
	it.Plan = plan
	return it
}

func mapped[T any](list []T, f func(T) T) []T {
	out := make([]T, len(list))
	for i, v := range list {
		out[i] = f(v)
	}
	return out
}

// firstOf and lastOf are s cut to at most n runes, from its start or its end.
func firstOf(s string, n int) string {
	if r := []rune(s); len(s) > n && len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func lastOf(s string, n int) string {
	if r := []rune(s); len(s) > n && len(r) > n {
		return "…" + string(r[len(r)-n:])
	}
	return s
}
