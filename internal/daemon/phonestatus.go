package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/push"
	"agentbox/internal/state"
)

// Where a project stands, in every push notification about it: "Web · 1
// needs you · 2 working · Todos 3/8". The counts are the ones the phone's
// home shows for the project (mobile/src/features/home/HomeScreen.tsx), read
// from what that screen reads: the agents as GET /v1/agents serves them
// (agentInfo), summed up by the rail's rule (agentTone, the Go side of the
// app's agentLabel in features/threads/activity.ts), the questions passed on
// to the user, the work ready to review, the pull requests as last read from
// GitHub (never read anew for a push) and the todos.
//
// The words are the phone's own: its app registers them from its catalog
// (api.PhonePush.Labels), so the line reads in the phone's language, as the
// app would say it, and an app too old to send them gets only the project's
// name. An iPhone shows the line as the notification's subtitle; Android has
// none from Expo, so it goes under the text. The counts ride in the data too
// ("status"), for the app's progress notification on Android.
//
// Nothing here pushes: the line rides on what phonepush.go pushes already,
// so a phone gets no more notifications than before. Each notification
// replaces the one before it about the same agent (or pull request), and an
// iPhone groups them by project.

// projectStatus is where a project stands now, and what it is called. ok is
// false for a project the daemon doesn't have, the home chat among them.
func (s *Server) projectStatus(ctx context.Context, project string) (st api.PushStatus, title string, ok bool) {
	p, err := s.store.Project(ctx, project)
	if err != nil {
		return st, "", false
	}
	title = p.DisplayName
	if title == "" {
		title = p.Name
	}
	if list, err := s.manager(nil).List(ctx, project); err == nil {
		for _, a := range list {
			if a.IsLead() {
				continue
			}
			switch agentTone(s.agentInfo(a)) {
			case toneLive:
				st.Working++
			case toneUrgent:
				st.NeedYou++
			case toneError:
				st.Failed++
			case toneDone:
				st.Finished++
			}
		}
	}
	if qs, err := s.store.Questions(ctx, project, true); err == nil {
		for _, q := range qs {
			if waitsOnUser(q) {
				st.NeedYou++
			}
		}
	}
	if agents, err := s.store.Agents(ctx, project); err == nil && !s.prReconciling(project) {
		for _, it := range s.reviewItems(ctx, p, agents, true) {
			if it.Verdict == "" {
				st.ToReview++
			}
		}
	}
	for _, pr := range s.pulls.known()[project] {
		if pr.State == "open" && pr.Checks == "failing" {
			st.ChecksRed++
		}
	}
	if todos, err := s.store.Todos(ctx, project); err == nil {
		st.TodosTotal = len(todos)
		for _, td := range todos {
			if td.Done {
				st.TodosDone++
			}
		}
	}
	return st, title, true
}

// waitsOnUser is the app's isWaiting: a question the lead passed on to the
// user, which they can answer from the phone (a credential is only ever
// given on the computer).
func waitsOnUser(q state.Question) bool {
	return q.Status == state.QuestionEscalated && q.Kind == state.QuestionDecision
}

type tone int

const (
	toneMuted tone = iota
	toneLive
	toneUrgent
	toneError
	toneWarning
	toneDone
)

// agentTone is how the rail sums an agent up, as the app's agentLabel does,
// with "done" told apart from the other quiet states.
func agentTone(a api.Agent) tone {
	running := a.State == "running"
	switch {
	case a.State == "initializing" || a.State == state.AgentQueued:
		return toneLive
	case a.Unreachable:
		return toneWarning
	case a.Chat == "waiting":
		return toneUrgent
	case a.State == "incomplete" || a.State == "missing":
		return toneError
	case a.Chat == "running" && a.StalledSince != nil:
		return toneError
	case a.Chat == "running":
		return toneLive
	case running && a.Chat == "ready" && len(a.Background) > 0:
		return toneLive
	case running && a.Chat == "error":
		return toneError
	case a.Outcome == "resuming" && a.State != "paused":
		return toneLive
	case running && a.Outcome == "limited":
		return toneWarning
	case running && a.Chat != "starting":
		switch a.Outcome {
		case "asking":
			return toneUrgent
		case "failed":
			return toneError
		case "done":
			return toneDone
		}
	}
	return toneMuted
}

// projectLine is the line for a project in a phone's words: the three
// counts that matter most, what needs the user first, then its todos. Empty
// when the phone sent no words or nothing is going on.
func projectLine(st api.PushStatus, labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	counts := map[string]int{
		"needYou": st.NeedYou, "checksRed": st.ChecksRed, "toReview": st.ToReview,
		"working": st.Working, "failed": st.Failed, "finished": st.Finished,
	}
	var parts []string
	for _, key := range api.PushStatusLabels {
		n := counts[key]
		if key == "todos" || n == 0 || len(parts) == 3 {
			continue
		}
		if part := formatLabel(labels[key], map[string]int{"count": n}); part != "" {
			parts = append(parts, part)
		}
	}
	if st.TodosTotal > 0 && st.TodosDone < st.TodosTotal {
		if part := formatLabel(labels["todos"], map[string]int{"done": st.TodosDone, "total": st.TodosTotal}); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " · ")
}

// withStatus adds where the project stands to m for a phone: its line where
// that phone shows one, the counts for its app, and what replaces what.
func withStatus(m push.Message, n pushNote, phone state.PhonePush, st api.PushStatus, title string) push.Message {
	// The same agent, or the same pull request, replaces what was shown
	// about it: "needs you" gives way to "finished".
	key := n.project + "/" + n.agent
	if n.agent == "" && n.pr > 0 {
		key = n.project + "#" + strconv.Itoa(n.pr)
	}
	m.ThreadID, m.Tag = n.project, key
	if phone.Platform != "android" {
		// On Android a collapse key only coalesces in transit, and a phone
		// keeps four at most.
		m.CollapseID = key
	}
	if title == "" {
		return m
	}
	words := projectLine(st, phone.Labels)
	line := title
	if words != "" {
		line += " · " + words
	}
	if phone.Platform == "android" {
		if m.Body != "" {
			m.Body += "\n"
		}
		m.Body += line
	} else {
		m.Subtitle = line
	}
	data := make(map[string]string, len(m.Data)+2)
	for k, v := range m.Data {
		data[k] = v
	}
	if b, err := json.Marshal(st); err == nil {
		data["status"] = string(b)
	}
	data["projectTitle"] = title
	if words != "" {
		data["line"] = words
	}
	m.Data = data
	return m
}

// formatLabel fills an ICU message as the app's catalog writes them:
// {name} and "{name, plural, one {…} other {…}}" with # for the number,
// which is all the line's words use. "one" is 1 alone: the line never
// names a 0, where Portuguese and English differ.
func formatLabel(msg string, args map[string]int) string {
	var b strings.Builder
	for i := 0; i < len(msg); {
		if msg[i] != '{' {
			b.WriteByte(msg[i])
			i++
			continue
		}
		end := matchBrace(msg, i)
		if end < 0 {
			return ""
		}
		inner := msg[i+1 : end]
		i = end + 1
		name, rest, plural := strings.Cut(inner, ",")
		n, ok := args[strings.TrimSpace(name)]
		if !ok {
			return ""
		}
		if !plural {
			b.WriteString(strconv.Itoa(n))
			continue
		}
		kind, forms, _ := strings.Cut(rest, ",")
		if strings.TrimSpace(kind) != "plural" {
			return ""
		}
		form, ok := pluralForm(forms, n)
		if !ok {
			return ""
		}
		b.WriteString(strings.ReplaceAll(form, "#", strconv.Itoa(n)))
	}
	return strings.TrimSpace(b.String())
}

// pluralForm picks "=n", "one" or "other" from an ICU plural's forms.
func pluralForm(forms string, n int) (string, bool) {
	found := map[string]string{}
	for s := strings.TrimSpace(forms); s != ""; s = strings.TrimSpace(s) {
		open := strings.IndexByte(s, '{')
		if open < 0 {
			return "", false
		}
		end := matchBrace(s, open)
		if end < 0 {
			return "", false
		}
		found[strings.TrimSpace(s[:open])] = s[open+1 : end]
		s = s[end+1:]
	}
	if f, ok := found["="+strconv.Itoa(n)]; ok {
		return f, true
	}
	if f, ok := found["one"]; ok && n == 1 {
		return f, true
	}
	f, ok := found["other"]
	return f, ok
}

// matchBrace is the index of the brace closing the one at open, or -1.
func matchBrace(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// pushLabels checks the words a phone sends for its status line: only the
// line's keys, each a short message. nil when it sent none.
func pushLabels(req api.PhonePush) (map[string]string, error) {
	switch req.Platform {
	case "", "ios", "android":
	default:
		return nil, fmt.Errorf("%q isn't a phone platform", req.Platform)
	}
	if req.Labels == nil {
		return nil, nil
	}
	out := map[string]string{}
	for k, v := range req.Labels {
		if !slices.Contains(api.PushStatusLabels, k) {
			continue // a newer app's: ignored, not refused
		}
		if len(v) > 200 {
			return nil, fmt.Errorf("the words for %q are too long", k)
		}
		out[k] = v
	}
	return out, nil
}
