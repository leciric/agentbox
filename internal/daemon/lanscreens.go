package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// What a paired phone's screens may ask of a route that takes or tells more
// than they need: past agents, search, issues, notifications and media. The
// routes are allowed in lan.go (lanReads, lanWrites); lanScreenRefusal says
// what in a request to one is refused, and the phone* functions what is left
// out of an answer.

// lanScreenLimits are the routes with a limit. query are the only parameters
// a phone may give; body, when set, says why a request's body is refused.
var lanScreenLimits = []struct {
	re    *regexp.Regexp // against "METHOD /path"
	query []string
	check func(q url.Values) string
	body  func(body []byte) string
}{
	{re: regexp.MustCompile(`^(GET|HEAD) /v1/archived-agents$`), query: []string{"project", "limit"}, check: func(q url.Values) string {
		if q.Get("project") == "" {
			return "a phone lists one project's past agents at a time: ?project="
		}
		return ""
	}},
	{re: regexp.MustCompile(`^(GET|HEAD) /v1/projects/[^/]+/issues$`)},
	{re: regexp.MustCompile(`^(GET|HEAD) /v1/search$`), query: []string{"q", "kinds", "limit", "project", "archived"}, check: func(q url.Values) string {
		for _, k := range strings.Split(q.Get("kinds"), ",") {
			if k != "" && !slices.Contains(phoneSearchKinds, k) {
				return "a phone searches projects, agents, chats and pull requests: " + k + " are searched in the app on your computer"
			}
		}
		return ""
	}},
	{re: regexp.MustCompile(`^POST /v1/archived-agents/[^/]+/[^/]+/restore$`), body: onlyFields("restoring a past agent takes nothing")},
	{re: regexp.MustCompile(`^POST /v1/agents/[^/]+/[^/]+/decline$`), body: onlyFields("a phone declines the work it saw, confirmed", "confirmed", "fingerprint")},
	{re: regexp.MustCompile(`^PATCH /v1/media/[^/]+$`), body: onlyFields("a phone only stars a media item", "favorite")},
	{re: regexp.MustCompile(`^DELETE /v1/media/[^/]+$`)},
	{re: regexp.MustCompile(`^POST /v1/restart-hold/resume$`), body: onlyFields("Resume all takes nothing")},
	// Only every question at once, as its list does when it opens: an id could
	// be a media item's notification, whose mark is the computer's to clear.
	{re: regexp.MustCompile(`^POST /v1/notifications/seen$`), body: func(body []byte) string {
		const why = "a phone marks its list of questions seen, all at once: the rest of the inbox is the app's on your computer"
		if refused := onlyFields(why, "kind")(body); refused != "" {
			return refused
		}
		var req api.SeeNotificationsRequest
		if json.Unmarshal(body, &req) != nil || req.Kind != api.NotifyQuestion {
			return why
		}
		return ""
	}},
}

// onlyFields refuses, with why, a body that isn't a JSON object of the named
// fields. An empty body is an empty object.
func onlyFields(why string, names ...string) func([]byte) string {
	return func(body []byte) string {
		if len(bytes.TrimSpace(body)) == 0 {
			return ""
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &fields) != nil {
			return why
		}
		for name := range fields {
			// Go's decoder takes "AI" for "ai": only the exact names pass.
			if !slices.Contains(names, name) {
				return why
			}
		}
		return ""
	}
}

// lanScreenRefusal says why a phone may not make this request, to a route it
// may reach, or "" when it may. A body it read is put back.
func lanScreenRefusal(r *http.Request, path string) (string, error) {
	line := r.Method + " " + path
	for _, l := range lanScreenLimits {
		if !l.re.MatchString(line) {
			continue
		}
		q := r.URL.Query()
		for name, values := range q {
			if !slices.Contains(l.query, name) || len(values) != 1 {
				return "a phone can't ask for that with ?" + name + "=: it works in the app on your computer", nil
			}
		}
		if l.check != nil {
			if why := l.check(q); why != "" {
				return why, nil
			}
		}
		if l.body == nil {
			return "", nil
		}
		const most = 64 << 10
		body, err := io.ReadAll(io.LimitReader(r.Body, most+1))
		if err != nil {
			return "", err
		}
		if len(body) > most {
			return "that is too long to send from a phone", nil
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		return l.body(body), nil
	}
	return "", nil
}

// phoneSearchKinds are what a phone's search looks through: what its other
// screens already show it. Memory, events, reports, media, skills, connectors
// and notes stay the app's, and sessions, whose closed ones a phone can't open.
var phoneSearchKinds = []string{api.SearchProjects, api.SearchAgents, api.SearchChats, api.SearchPulls}

// phoneSearch narrows a phone's search to phoneSearchKinds, whatever it asked.
func phoneSearch(ctx context.Context, f *searchFilter) {
	if !fromPhone(ctx) {
		return
	}
	asked := f.kinds
	f.kinds = map[string]bool{}
	for _, k := range phoneSearchKinds {
		if asked == nil || asked[k] {
			f.kinds[k] = true
		}
	}
}

// phoneProjects are the projects a search looks through: for a phone, without
// where each is on the computer's disk, neither to tell it nor to match it.
func phoneProjects(ctx context.Context, projects []state.Project) []state.Project {
	if !fromPhone(ctx) {
		return projects
	}
	out := slices.Clone(projects)
	for i := range out {
		out[i].Root = ""
	}
	return out
}

// phoneArchived leaves out of past agents, for a phone, what its screens
// don't show: the whole task (its chat has it), its base and what it cost.
func phoneArchived(ctx context.Context, list []api.ArchivedAgent) {
	if !fromPhone(ctx) {
		return
	}
	for i := range list {
		a := &list[i]
		a.Task, a.BaseCommit, a.Tokens, a.CostUSD = "", "", 0, 0
	}
}

// phoneIssues leaves out of a project's issues, for a phone, which of the
// computer's GitHub accounts read them and the jobs making agents for them.
func phoneIssues(ctx context.Context, out *api.ProjectIssues) {
	if !fromPhone(ctx) {
		return
	}
	out.GitHubAccount = ""
	if out.GitHubError != nil {
		e := *out.GitHubError
		e.Account, e.Login, e.Message = "", "", hidePaths(e.Message)
		out.GitHubError = &e
	}
	for i := range out.Issues {
		if h := out.Issues[i].Handed; h != nil {
			kept := *h
			kept.Job = ""
			out.Issues[i].Handed = &kept
		}
	}
}

// phoneEvent is an event as a phone's stream sends it, and whether it does:
// without where things are on the computer's disk. A job's log is lanNever,
// and its result is told as the agent it made and nothing else.
func phoneEvent(ev api.Event) (api.Event, bool) {
	var data any
	switch ev.Type {
	case api.EventJobLog:
		return ev, false
	case api.EventJob:
		var job api.Job
		if json.Unmarshal(ev.Data, &job) != nil {
			return ev, false
		}
		job.Error = hidePaths(job.Error)
		if len(job.Result) > 0 {
			var made struct {
				Ref     string `json:"ref,omitempty"`
				Project string `json:"project,omitempty"`
				Name    string `json:"name,omitempty"`
				Title   string `json:"title,omitempty"`
			}
			_ = json.Unmarshal(job.Result, &made)
			job.Result, _ = json.Marshal(made)
		}
		data = job
	case api.EventMedia:
		var item api.MediaItem
		if json.Unmarshal(ev.Data, &item) != nil {
			return ev, false
		}
		item.Path = ""
		data = item
	case api.EventNotification:
		var n api.Notification
		if json.Unmarshal(ev.Data, &n) != nil {
			return ev, false
		}
		if n.Media != nil {
			n.Media.Path = ""
		}
		data = n
	case api.EventRestartHold:
		var hold api.RestartHold
		if json.Unmarshal(ev.Data, &hold) != nil {
			return ev, false
		}
		hold.Why = hidePaths(hold.Why)
		data = hold
	default:
		return ev, true
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return ev, false
	}
	ev.Data = raw
	return ev, true
}

// diskPath is an absolute path of two parts or more in a message, after a
// space or a quote: a URL's own slashes aren't one.
var diskPath = regexp.MustCompile("(^|[\\s\"'`(=:,])((?:/[^\\s/\"'`():,;]+){2,}/?)")

// hidePaths leaves only the last part of each path on the computer's disk
// that a message names.
func hidePaths(text string) string {
	return diskPath.ReplaceAllStringFunc(text, func(found string) string {
		m := diskPath.FindStringSubmatch(found)
		return m[1] + "…/" + path.Base(m[2])
	})
}

// phonePagePolicy is a second Content-Security-Policy beside an agent-made
// page's own, for a phone: it reads the page from the origin its session and
// the API are on, where the desktop app frames it from another. A browser
// enforces both, so whatever the page's own allows, it keeps an opaque origin
// (no allow-same-origin) even opened outside the app's frame, connects to
// nothing, sends no form, and only the app may frame it.
const phonePagePolicy = "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox allow-modals; " +
	"connect-src 'none'; form-action 'none'; frame-src 'none'; worker-src 'none'; object-src 'none'; base-uri 'none'; frame-ancestors 'self'"
