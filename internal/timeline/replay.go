package timeline

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"agentbox/internal/api"
)

// The replay: the same chat as the timeline, moment by moment instead of
// grouped into steps, so a run can be scrubbed through as it happened. Like
// Build it is pure, and everything in it was already kept for something else:
// the chat's items with their times, the media, the questions, the branch's
// commits and the checkpoints at the end of each turn.

// Run is what a replay is read from. Items may be shared with the chat: they
// are only read.
type Run struct {
	Items     []api.ChatItem
	Media     []api.MediaItem
	Questions []Question
	// Commits are the branch's own, oldest first, when it can still be read.
	Commits []Commit
	// Checkpoints are what the worktree had uncommitted as each turn ended.
	Checkpoints []Checkpoint
	// PR is the run's pull request as AgentBox knows it, if it does.
	PR *api.PullRequest
	// Roots are what the agent's worktree is called in its paths.
	Roots []string
}

// Question is something the agent asked its project's chat or the user.
type Question struct {
	Text, Answer string
	Asked        time.Time
	Answered     time.Time // zero when nobody did
}

// Commit is one commit with what it changed.
type Commit struct {
	SHA, Subject string
	At           time.Time
	Files        []Change
}

// Checkpoint is a worktree's uncommitted changes at a time.
type Checkpoint struct {
	At    time.Time
	Files []Change
}

// Change is how many lines of a file changed.
type Change struct {
	Path           string
	Added, Removed int
}

// PageSize is how many moments a page has.
const PageSize = 100

// How much of a moment a page keeps: a message whole unless it is enormous,
// and as much of a command and its output as there is room to read.
const (
	maxText        = 20_000
	maxCommand     = 4_000
	maxOutput      = 4_000
	maxMomentPaths = 20
	maxDiffLines   = 60
)

// Moment is one item of the chat that a replay shows.
type Moment struct {
	Item *api.ChatItem
	Kind string
	At   time.Time // never before the moment ahead of it
}

// Moments are the items a replay shows, in order: what was said to and by
// the agent, and every call it and its subagents made. What it thought, and
// what AgentBox wrote for the AI tool alone, are left out, as from the
// timeline.
func Moments(items []api.ChatItem) []Moment {
	out := make([]Moment, 0, len(items))
	var last time.Time
	for i := range items {
		it := &items[i]
		kind := momentKind(it)
		if kind == "" {
			continue
		}
		last = later(last, it.CreatedAt)
		out = append(out, Moment{Item: it, Kind: kind, At: last})
	}
	return out
}

func momentKind(it *api.ChatItem) string {
	if it.Hidden || (it.Parent != "" && it.Kind != "tool") {
		return ""
	}
	switch it.Kind {
	case "user", "aside":
		if !it.Woken && strings.TrimSpace(it.Words()) != "" {
			return api.TimelineKindTask
		}
	case "assistant", "error":
		if strings.TrimSpace(it.Text) != "" {
			return api.ReplayKindMessage
		}
	case "notice":
		if it.Lifecycle != "" {
			return api.TimelineKindLifecycle
		}
	case "plan":
		return api.TimelineKindPlan
	case "subagent":
		if it.Subagent != nil {
			if isDesktopAgent(it.Subagent.Name) {
				return api.TimelineKindDesktop
			}
			return api.TimelineKindRead
		}
	case "permission":
		if it.Permission != nil && !it.Permission.AutoApproved {
			return api.ReplayKindQuestion
		}
	case "tool":
		if it.Tool != nil {
			return Classify(it.Tool)
		}
	}
	return ""
}

// Index is run's replay without its moments' contents.
func Index(run Run) api.Replay {
	moments := Moments(run.Items)
	r := api.Replay{
		Working: working(run.Items), PageSize: PageSize,
		Times: make([]int64, len(moments)), Kinds: make([]string, len(moments)),
		Pages: pageHashes(moments), Marks: []api.ReplayMark{}, Media: []api.MediaItem{},
	}
	for _, m := range run.Media {
		if m.Kind == "screenshot" || m.Kind == "recording" {
			r.Media = append(r.Media, m)
		}
	}
	slices.SortStableFunc(r.Media, func(a, b api.MediaItem) int { return a.CreatedAt.Compare(b.CreatedAt) })
	switch {
	case len(moments) > 0:
		r.Start = moments[0].At
	case len(r.Media) > 0:
		r.Start = r.Media[0].CreatedAt
	}
	r.End = r.Start
	for i, m := range moments {
		r.Times[i], r.Kinds[i] = m.At.Sub(r.Start).Milliseconds(), m.Kind
		r.End = later(r.End, m.At)
		if m.Item.Kind == "tool" {
			r.End = later(r.End, end(*m.Item))
		}
	}
	for _, m := range r.Media {
		r.End = later(r.End, mediaEnd(m))
	}
	since := func(t time.Time) int64 { return max(0, t.Sub(r.Start).Milliseconds()) }

	commits := markCommits(moments, run.Commits)
	r.Marks = append(r.Marks, chatMarks(moments, since)...)
	for _, c := range commits {
		// What the branch had before the agent started isn't its work.
		if c.At.Before(r.Start.Add(-time.Second)) {
			continue
		}
		r.Marks = append(r.Marks, api.ReplayMark{Kind: api.ReplayMarkCommit, At: since(c.At), Title: cut(c.Subject), Ref: c.SHA})
		r.End = later(r.End, c.At)
	}
	for _, q := range run.Questions {
		r.Marks = append(r.Marks, api.ReplayMark{Kind: api.ReplayMarkQuestion, At: since(q.Asked), Title: firstLine(q.Text), Text: clipText(q.Text, maxText)})
		if !q.Answered.IsZero() && q.Answer != "" {
			r.Marks = append(r.Marks, api.ReplayMark{Kind: api.ReplayMarkAnswer, At: since(q.Answered), Title: firstLine(q.Answer), Text: clipText(q.Answer, maxText)})
		}
	}
	if pr, ok := prMark(moments, run.PR, since); ok {
		r.Marks = append(r.Marks, pr)
	}
	slices.SortStableFunc(r.Marks, func(a, b api.ReplayMark) int { return cmp.Compare(a.At, b.At) })
	r.Files, r.Changes = changes(moments, commits, run.Checkpoints, run.Roots, since)
	return r
}

// chatMarks are the marks the chat itself has: the messages the agent was
// sent, the commands that failed and the permissions its AI tool asked for.
func chatMarks(moments []Moment, since func(time.Time) int64) []api.ReplayMark {
	var out []api.ReplayMark
	for _, m := range moments {
		it := m.Item
		switch m.Kind {
		case api.TimelineKindTask:
			out = append(out, api.ReplayMark{Kind: api.ReplayMarkTurn, At: since(m.At), Title: firstLine(it.Words())})
		case api.ReplayKindQuestion:
			p := it.Permission
			out = append(out, api.ReplayMark{Kind: api.ReplayMarkQuestion, At: since(m.At), Title: firstLine(p.Title), Text: questionText(p)})
			if answer := outcome(p); answer != "" {
				out = append(out, api.ReplayMark{Kind: api.ReplayMarkAnswer, At: since(later(m.At, it.UpdatedAt)), Title: cut(answer), Text: answer})
			}
		default:
			// Only commands: a file that wasn't there to read is no failure
			// anyone looks for.
			if it.Tool == nil || it.Tool.Command == "" || callStatus(m.Kind, it.Tool) != "failed" {
				continue
			}
			out = append(out, api.ReplayMark{Kind: api.ReplayMarkFailed, At: since(later(m.At, it.UpdatedAt)), Title: firstLine(it.Tool.Command)})
		}
	}
	return out
}

func questionText(p *api.ChatPermission) string {
	return clipText(strings.TrimSpace(p.Title+"\n\n"+p.Detail), maxText)
}

// outcome is the option a permission was answered with, by its name.
func outcome(p *api.ChatPermission) string {
	for _, o := range p.Options {
		if o.ID == p.Outcome && p.Outcome != "" {
			return o.Name
		}
	}
	return p.Outcome
}

var (
	gitCommit = regexp.MustCompile(`(^|[\s;&|(])git\b[^\n;|&]*\bcommit\b`)
	// What git prints for a commit: "[main 1a2b3c4] subject".
	committed = regexp.MustCompile(`(?m)^\[[^\]\n]* ([0-9a-f]{7,40})\] (.+)$`)
	prCreate  = regexp.MustCompile(`(^|[\s;&|(])(gh|glab|agentbox) (pr|mr) create\b`)
	prURL     = regexp.MustCompile(`https?://[^\s"'<>()]+/(?:pull|merge_requests)/(\d+)`)
)

// markCommits are the run's commits, oldest first: those its commands
// printed as they made them, and those on its branch that no command in the
// chat shows. A commit that was rebased or amended since has another hash on
// the branch, so one that isn't there by its hash is matched by its subject:
// the same commit isn't marked twice. Each printed one takes what it changed
// from its twin on the branch.
func markCommits(moments []Moment, branch []Commit) []Commit {
	var out []Commit
	for _, m := range moments {
		t := m.Item.Tool
		if t == nil || !gitCommit.MatchString(t.Command) {
			continue
		}
		for _, c := range committed.FindAllStringSubmatch(t.Output, -1) {
			out = append(out, Commit{SHA: c[1], Subject: strings.TrimSpace(c[2]), At: later(m.At, m.Item.UpdatedAt)})
		}
	}
	printed := len(out)
	twin := make([]bool, printed)
	var rest []Commit
	for _, b := range branch {
		i := slices.IndexFunc(out[:printed], func(c Commit) bool { return strings.HasPrefix(b.SHA, c.SHA) })
		if i < 0 {
			rest = append(rest, b)
			continue
		}
		twin[i], out[i].Files = true, b.Files
	}
	for _, b := range rest {
		// The latest one still alone: amending prints the subject again.
		i := -1
		for j := range printed {
			if !twin[j] && out[j].Subject == b.Subject {
				i = j
			}
		}
		if i >= 0 {
			twin[i], out[i].Files = true, b.Files
			continue
		}
		out = append(out, b)
	}
	slices.SortStableFunc(out, func(a, b Commit) int { return a.At.Compare(b.At) })
	return out
}

// prMark is where the pull request was opened: the command that did, or,
// when none in the chat did, the first moment that names it.
func prMark(moments []Moment, pr *api.PullRequest, since func(time.Time) int64) (api.ReplayMark, bool) {
	mark := func(m Moment, number, url string) api.ReplayMark {
		title := ""
		if pr != nil && fmt.Sprint(pr.Number) == number {
			title = cut(pr.Title)
		}
		return api.ReplayMark{Kind: api.ReplayMarkPR, At: since(later(m.At, m.Item.UpdatedAt)), Title: title, Ref: number, URL: url}
	}
	for _, m := range moments {
		if t := m.Item.Tool; t != nil && prCreate.MatchString(t.Command) {
			if u := prURL.FindStringSubmatch(t.Output); u != nil {
				return mark(m, u[1], u[0]), true
			}
		}
	}
	if pr == nil || pr.URL == "" {
		return api.ReplayMark{}, false
	}
	for _, m := range moments {
		if (m.Item.Tool != nil && strings.Contains(m.Item.Tool.Output, pr.URL)) || (m.Kind == api.ReplayKindMessage && strings.Contains(m.Item.Text, pr.URL)) {
			return mark(m, fmt.Sprint(pr.Number), pr.URL), true
		}
	}
	return api.ReplayMark{}, false
}

// changes follows each file's count through the run. The chat has every edit
// the agent made with its tools, at the moment it made it; what a command
// changed (sed, a generator, a formatter) shows only in git, so a commit and
// a turn's checkpoint each put the count right as of when they were made. A
// file's count is what was committed of it plus what hasn't been yet.
func changes(moments []Moment, commits []Commit, checkpoints []Checkpoint, roots []string, since func(time.Time) int64) ([]string, []api.ReplayChange) {
	type event struct {
		at     time.Time
		commit *Commit
		check  *Checkpoint
		path   string
		change Change
	}
	var events []event
	for _, m := range moments {
		t := m.Item.Tool
		if t == nil || m.Kind != api.TimelineKindEdit || t.Status == "failed" {
			continue
		}
		at := later(m.At, m.Item.UpdatedAt)
		for _, d := range t.Diffs {
			added, removed, _ := diffLines(d)
			events = append(events, event{at: at, change: Change{Path: d.Path, Added: added, Removed: removed}, path: d.Path})
		}
		if len(t.Diffs) == 0 {
			for _, p := range t.Paths {
				events = append(events, event{at: at, change: Change{Path: p}, path: p})
			}
		}
	}
	for i := range commits {
		if len(commits[i].Files) > 0 {
			events = append(events, event{at: commits[i].At, commit: &commits[i]})
		}
	}
	for i := range checkpoints {
		events = append(events, event{at: checkpoints[i].At, check: &checkpoints[i]})
	}
	slices.SortStableFunc(events, func(a, b event) int { return a.at.Compare(b.at) })

	type count struct {
		done, open Change
		inGit      bool // some of it was committed
		touched    bool // some of it wasn't yet
	}
	counts, index := map[string]*count{}, map[string]int{}
	files, out := []string{}, []api.ReplayChange{}
	last := map[int]api.ReplayChange{}
	set := func(at time.Time, p string, c *count) {
		i, ok := index[p]
		if !ok {
			i = len(files)
			files, index[p] = append(files, p), i
		}
		change := api.ReplayChange{
			File: i, Added: c.done.Added + c.open.Added, Removed: c.done.Removed + c.open.Removed,
			Gone: !c.inGit && !c.touched,
		}
		// Committing what was counted already changes nothing to show.
		if was, ok := last[i]; ok && was == change {
			return
		}
		last[i] = change
		change.At = since(at)
		out = append(out, change)
	}
	of := func(p string) *count {
		if counts[p] == nil {
			counts[p] = &count{}
		}
		return counts[p]
	}
	for _, e := range events {
		switch {
		case e.commit != nil:
			for _, f := range e.commit.Files {
				c := of(f.Path)
				c.done.Added, c.done.Removed = c.done.Added+f.Added, c.done.Removed+f.Removed
				c.open, c.inGit, c.touched = Change{}, true, false
				set(e.at, f.Path, c)
			}
		case e.check != nil:
			open := map[string]bool{}
			for _, f := range e.check.Files {
				open[f.Path] = true
				c := of(f.Path)
				if c.touched && c.open.Added == f.Added && c.open.Removed == f.Removed {
					continue
				}
				c.open, c.touched = f, true
				set(e.at, f.Path, c)
			}
			// What the chat thought was still open was put back, or committed
			// by a commit nothing shows.
			for _, p := range files {
				if c := counts[p]; c.touched && !open[p] {
					c.open, c.touched = Change{}, false
					set(e.at, p, c)
				}
			}
		default:
			p, ok := inWorktree(e.path, roots)
			if !ok {
				continue
			}
			c := of(p)
			c.open.Added, c.open.Removed = c.open.Added+e.change.Added, c.open.Removed+e.change.Removed
			c.touched = true
			set(e.at, p, c)
		}
	}
	return files, out
}

// inWorktree is a path as git calls it, and whether it is in the worktree at
// all: an agent's notes and scratch files aren't the project's.
func inWorktree(p string, roots []string) (string, bool) {
	for _, root := range roots {
		if rest, ok := strings.CutPrefix(p, strings.TrimRight(root, "/")+"/"); ok && root != "" {
			return path.Clean(rest), true
		}
	}
	p = path.Clean(p)
	return p, p != "." && !path.IsAbs(p) && !strings.HasPrefix(p, "../") && !strings.HasPrefix(p, "~")
}

// pageHashes tells pages apart by what they hold and when it last changed.
func pageHashes(moments []Moment) []string {
	out := make([]string, 0, (len(moments)+PageSize-1)/PageSize)
	for page := range slices.Chunk(moments, PageSize) {
		h := fnv.New64a()
		for _, m := range page {
			status := ""
			if m.Item.Tool != nil {
				status = m.Item.Tool.Status
			}
			_, _ = fmt.Fprintf(h, "%s|%d|%d|%s|%s\n", m.Item.ID, m.Item.UpdatedAt.UnixNano(), len(m.Item.Text), m.Kind, status)
		}
		out = append(out, fmt.Sprintf("%x", h.Sum64()))
	}
	return out
}

// Page is a run's page n of moments, from 0, whole; empty past the last.
func Page(items []api.ChatItem, n int) api.ReplayPage {
	out := api.ReplayPage{Page: n, Moments: []api.ReplayMoment{}}
	moments := Moments(items)
	if n < 0 || n > len(moments)/PageSize {
		return out
	}
	on := working(items)
	for _, m := range moments[n*PageSize : min(len(moments), (n+1)*PageSize)] {
		out.Moments = append(out.Moments, m.Whole(on))
	}
	return out
}

// Whole is what happened at m. on says the chat's last turn is still running.
func (m Moment) Whole(on bool) api.ReplayMoment {
	it := m.Item
	out := api.ReplayMoment{Item: it.ID, Kind: m.Kind, Subagent: it.Parent != ""}
	switch {
	case m.Kind == api.TimelineKindTask:
		out.Text = clipText(it.Words(), maxText)
	case it.Kind == "plan":
		out.Text = strings.Join(planLines(it.Plan), "\n")
	case it.Kind == "subagent":
		out.Text = clipText(it.Subagent.Task, maxText)
		if it.Subagent.State == "failed" {
			out.Status = "failed"
		}
	case it.Kind == "permission":
		out.Text = questionText(it.Permission)
	case it.Tool != nil:
		t := it.Tool
		out.Command = clipText(cmp.Or(t.Command, t.Title, t.Name), maxCommand)
		out.Output = tailText(strings.TrimRight(t.Output, "\n "), maxOutput)
		out.Paths = t.Paths[:min(len(t.Paths), maxMomentPaths)]
		for _, d := range t.Diffs {
			if len(out.Lines) >= maxDiffLines {
				break
			}
			_, _, lines := diffLines(d)
			out.Lines = append(append(out.Lines, "--- "+d.Path), lines...)
		}
		for i, l := range out.Lines {
			out.Lines[i] = cut(l)
		}
		out.Status = callStatus(m.Kind, t)
		if out.Status == statusPending {
			out.Status = ""
			if on {
				out.Status = "running"
			}
		}
		out.Took = max(0, it.UpdatedAt.Sub(it.CreatedAt).Milliseconds())
	default:
		out.Text = clipText(it.Text, maxText)
		if it.Kind == "error" {
			out.Status = "failed"
		}
	}
	return out
}

func clipText(s string, most int) string {
	s = strings.TrimSpace(s)
	if len(s) <= most {
		return s
	}
	for most > 0 && !utf8.RuneStart(s[most]) {
		most--
	}
	return s[:most] + "…"
}

// tailText is the end of s, from the start of a line when there is one.
func tailText(s string, most int) string {
	if len(s) <= most {
		return s
	}
	s = s[len(s)-most:]
	if i := strings.IndexByte(s, '\n'); i >= 0 && i < len(s)-1 {
		return s[i+1:]
	}
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}
