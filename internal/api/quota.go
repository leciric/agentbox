package api

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// The quota planner (internal/daemon/quota.go): a project's todos marked "run
// when there's quota to spare" start by themselves as the weekly allowance of
// its Claude account is about to reset, so what is left isn't lost.

// QuotaPlanSettings is what the user chose for a project.
type QuotaPlanSettings struct {
	// On is off until the user turns it on.
	On bool `json:"on"`
	// BeforeHours is how long before the weekly reset it may begin, 1 to 168.
	BeforeHours int `json:"beforeHours"`
	// StopPercent is how much of a limit, weekly or 5-hour, may be used
	// before it stops starting more, 1 to 100.
	StopPercent int `json:"stopPercent"`
	// QuietFrom and QuietTo are the hours it starts nothing in, "HH:MM" in
	// the user's timezone; both empty for none.
	QuietFrom string `json:"quietFrom,omitempty"`
	QuietTo   string `json:"quietTo,omitempty"`
}

// QuotaPlanRequest changes a project's plan: only what is set.
type QuotaPlanRequest struct {
	On          *bool `json:"on,omitempty"`
	BeforeHours *int  `json:"beforeHours,omitempty"`
	StopPercent *int  `json:"stopPercent,omitempty"`
	// QuietFrom and QuietTo are set together; both "" for no quiet hours.
	QuietFrom *string `json:"quietFrom,omitempty"`
	QuietTo   *string `json:"quietTo,omitempty"`
}

// Why the planner starts nothing now.
const (
	// QuotaReady is nothing in the way: the next marked todo starts within
	// about a minute, when the plan is on.
	QuotaReady = "ready"
	// QuotaNoTodos is no marked todo that could start.
	QuotaNoTodos = "noTodos"
	// QuotaNoAccount is no Claude account the project's agents could use;
	// Detail says why.
	QuotaNoAccount = "noAccount"
	// QuotaUnknown is no figure for the week, or one too old to go by.
	QuotaUnknown = "unknown"
	// QuotaEarly is a weekly reset still too far off, until Until.
	QuotaEarly = "early"
	// QuotaSpent is an account whose requests were refused, or billed past
	// its plan.
	QuotaSpent = "spent"
	// QuotaWeek is a weekly limit (Window) at the level to stop at.
	QuotaWeek = "week"
	// QuotaFiveHour is the 5-hour limit at that level, until Until.
	QuotaFiveHour = "fiveHour"
	// QuotaQuiet is the user's quiet hours, until Until.
	QuotaQuiet = "quiet"
	// QuotaFigure waits for the account's figure from after the last start.
	QuotaFigure = "figure"
	// QuotaAgents is as many agents running as the project may have.
	QuotaAgents = "agents"
	// QuotaFiles is every marked todo naming files a running agent changes.
	QuotaFiles = "files"
	// QuotaNoTime is no moment left before the reset outside quiet hours and
	// the 5-hour limit.
	QuotaNoTime = "noTime"
	// QuotaMachines is a project whose machines can't be listed, so nobody
	// knows how many agents run; Detail says why.
	QuotaMachines = "machines"
	// QuotaFailed is a start that failed; Detail says why, and Until when it
	// is tried again.
	QuotaFailed = "failed"
)

// QuotaPlan is a project's plan and its preview: what would start and when,
// worked out as if it were on.
type QuotaPlan struct {
	Project  string            `json:"project"`
	Settings QuotaPlanSettings `json:"settings"`
	// Account is the one Claude account it goes by and starts agents on: the
	// project's own, else the machine's default. Limit is its latest figures.
	Account string       `json:"account,omitempty"`
	Limit   *ClaudeLimit `json:"limit,omitempty"`
	// Why is one of the Quota… words: what it waits for now. Until is when
	// that ends by itself, when it does; Window is the limit it is about.
	Why    string     `json:"why"`
	Until  *time.Time `json:"until,omitempty"`
	Window string     `json:"window,omitempty"`
	Detail string     `json:"detail,omitempty"`
	// BeginsAt and ResetsAt are the stretch it may start todos in, when the
	// week's reset is known.
	BeginsAt *time.Time `json:"beginsAt,omitempty"`
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	// Running is how many places are taken of the project's MaxRunning.
	Running    int `json:"running"`
	MaxRunning int `json:"maxRunning"`
	// Todos are the marked ones, in the order they would start.
	Todos []QuotaTodo `json:"todos"`
}

// QuotaTodo is one marked todo in a plan's preview.
type QuotaTodo struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// Position is its place in the todo list, from 1.
	Position int `json:"position"`
	// At is when it would start, about; nil when that can't be said.
	At *time.Time `json:"at,omitempty"`
	// WaitsForAgent is one past the project's agent limit: it starts after
	// At, once a running agent finishes, if there is allowance left.
	WaitsForAgent bool `json:"waitsForAgent,omitempty"`
	// Behind is the running agent changing files it names.
	Behind string `json:"behind,omitempty"`
}

func quotaPath(project string) string {
	return "/v1/projects/" + url.PathEscape(project) + "/quota-plan"
}

// QuotaPlan is a project's quota plan and what it would start.
func (c *Client) QuotaPlan(ctx context.Context, project string) (QuotaPlan, error) {
	var out QuotaPlan
	return out, c.do(ctx, http.MethodGet, quotaPath(project), nil, &out)
}

// SetQuotaPlan changes it.
func (c *Client) SetQuotaPlan(ctx context.Context, project string, req QuotaPlanRequest) (QuotaPlan, error) {
	var out QuotaPlan
	return out, c.do(ctx, http.MethodPatch, quotaPath(project), req, &out)
}

// LeadQuotaPlan is QuotaPlan for the lead's own project, which only reads it.
func (c *Client) LeadQuotaPlan(ctx context.Context) (QuotaPlan, error) {
	var out QuotaPlan
	return out, c.do(ctx, http.MethodGet, c.leadPath("/quota-plan"), nil, &out)
}
