package api

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// Agent lifecycle hooks: a call to one of the project's connectors' tools
// that the daemon makes before an agent is created (before_create) or after
// it is retired (after_retire), with arguments rendered from a JSON template
// of the agent's facts (internal/hooks). A project's lead makes and changes
// them with its hooks tool; the app shows them in the project's Settings.

// The events a hook runs on: Hook.Event.
const (
	HookBeforeCreate = "before_create"
	HookAfterRetire  = "after_retire"
)

// EventHooks says a project's hooks, or their runs, changed. Its data is a
// ScheduleChange: the project.
const EventHooks = "hooks"

// Hook is one of a project's lifecycle hooks.
type Hook struct {
	ID      string `json:"id"`
	Project string `json:"project"`
	// Name is unique in its project; after_retire templates read this hook's
	// result as before.<name>.
	Name      string `json:"name"`
	Event     string `json:"event"`
	Connector string `json:"connector"`
	Tool      string `json:"tool"`
	// Arguments is the JSON template the tool's arguments are rendered from.
	Arguments string `json:"arguments"`
	// Required, on a before_create hook, makes its failure refuse the create.
	Required bool `json:"required,omitempty"`
	// When is its condition on the agent's hook variables: "" always runs,
	// "vars.<name>" only when that one isn't empty, "!vars.<name>" only when
	// it is. A hook it skips records no run.
	When string `json:"when,omitempty"`
	// TimeoutSeconds is how long one call may take.
	TimeoutSeconds int `json:"timeoutSeconds"`
	// Warning is why its calls will fail as things stand, though it was
	// saved: its connector isn't signed in, say. Empty when nothing is wrong.
	Warning string `json:"warning,omitempty"`
	// LastRun is its newest call, a test's included; Runs and Failed count
	// its calls for agents.
	LastRun   *HookRun  `json:"lastRun,omitempty"`
	Runs      int       `json:"runs"`
	Failed    int       `json:"failed"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// HookRun is one call a hook made.
type HookRun struct {
	Hook  string `json:"hook"`
	Name  string `json:"name"`
	Event string `json:"event"`
	// Agent is the agent it ran for; on a test, the sample's name.
	Agent string `json:"agent,omitempty"`
	// Test is a run of the lead's test action; DryRun one that only
	// rendered the arguments.
	Test   bool `json:"test,omitempty"`
	DryRun bool `json:"dryRun,omitempty"`
	// Skipped, on a test, is a hook whose when is false for the sample's
	// vars: nothing was rendered or called.
	Skipped bool `json:"skipped,omitempty"`
	OK      bool `json:"ok"`
	// Error is why it failed.
	Error string `json:"error,omitempty"`
	// Arguments are what it was called with, rendered; Result what the tool
	// returned, as text.
	Arguments  string    `json:"arguments,omitempty"`
	Result     string    `json:"result,omitempty"`
	At         time.Time `json:"at"`
	DurationMs int64     `json:"durationMs"`
	// Warning, on a test, is the hook's (Hook.Warning).
	Warning string `json:"warning,omitempty"`
}

// HookRequest makes a hook (POST) or changes one (PATCH, where an absent
// field stays as it is).
type HookRequest struct {
	Name      *string `json:"name,omitempty"`
	Event     *string `json:"event,omitempty"`
	Connector *string `json:"connector,omitempty"`
	Tool      *string `json:"tool,omitempty"`
	Arguments *string `json:"arguments,omitempty"`
	Required  *bool   `json:"required,omitempty"`
	// When sets the hook's condition; "" clears it.
	When           *string `json:"when,omitempty"`
	TimeoutSeconds *int    `json:"timeoutSeconds,omitempty"`
}

// HookTestRequest tries a hook out on a sample agent: an existing agent's
// facts when Agent names one, else made-up ones, with any field here over
// them. Call makes the real call; without it, only the arguments are
// rendered. Before stands in for the sample's before_create results, by hook
// name, for an after_retire hook; Vars for its hook variables.
type HookTestRequest struct {
	Agent    string            `json:"agent,omitempty"`
	Title    string            `json:"title,omitempty"`
	Task     string            `json:"task,omitempty"`
	Branch   string            `json:"branch,omitempty"`
	Model    string            `json:"model,omitempty"`
	How      string            `json:"how,omitempty"`
	PRURL    string            `json:"prUrl,omitempty"`
	PRNumber int               `json:"prNumber,omitempty"`
	Before   map[string]string `json:"before,omitempty"`
	Vars     map[string]string `json:"vars,omitempty"`
	Call     bool              `json:"call,omitempty"`
}

func hooksPath(project string) string {
	return "/v1/projects/" + url.PathEscape(project) + "/hooks"
}

// Hooks lists a project's hooks, in the order they run.
func (c *Client) Hooks(ctx context.Context, project string) ([]Hook, error) {
	var out []Hook
	return out, c.do(ctx, http.MethodGet, hooksPath(project), nil, &out)
}

// The lead's own: the same routes on its socket, which names the project.

func (c *Client) LeadHooks(ctx context.Context) ([]Hook, error) {
	var out []Hook
	return out, c.do(ctx, http.MethodGet, c.leadPath("/hooks"), nil, &out)
}

func (c *Client) LeadAddHook(ctx context.Context, req HookRequest) (Hook, error) {
	var out Hook
	return out, c.do(ctx, http.MethodPost, c.leadPath("/hooks"), req, &out)
}

func (c *Client) LeadUpdateHook(ctx context.Context, idOrName string, req HookRequest) (Hook, error) {
	var out Hook
	return out, c.do(ctx, http.MethodPatch, c.leadPath("/hooks/"+url.PathEscape(idOrName)), req, &out)
}

func (c *Client) LeadRemoveHook(ctx context.Context, idOrName string) error {
	return c.do(ctx, http.MethodDelete, c.leadPath("/hooks/"+url.PathEscape(idOrName)), nil, nil)
}

func (c *Client) LeadTestHook(ctx context.Context, idOrName string, req HookTestRequest) (HookRun, error) {
	var out HookRun
	return out, c.do(ctx, http.MethodPost, c.leadPath("/hooks/"+url.PathEscape(idOrName)+"/test"), req, &out)
}

// AddHook makes a hook in a project.
func (c *Client) AddHook(ctx context.Context, project string, req HookRequest) (Hook, error) {
	var out Hook
	return out, c.do(ctx, http.MethodPost, hooksPath(project), req, &out)
}

// UpdateHook changes a hook, by id or name; a field left out stays.
func (c *Client) UpdateHook(ctx context.Context, project, idOrName string, req HookRequest) (Hook, error) {
	var out Hook
	return out, c.do(ctx, http.MethodPatch, hooksPath(project)+"/"+url.PathEscape(idOrName), req, &out)
}

// RemoveHook deletes a hook, by id or name.
func (c *Client) RemoveHook(ctx context.Context, project, idOrName string) error {
	return c.do(ctx, http.MethodDelete, hooksPath(project)+"/"+url.PathEscape(idOrName), nil, nil)
}

// TestHook tries a hook out on a sample agent.
func (c *Client) TestHook(ctx context.Context, project, idOrName string, req HookTestRequest) (HookRun, error) {
	var out HookRun
	return out, c.do(ctx, http.MethodPost, hooksPath(project)+"/"+url.PathEscape(idOrName)+"/test", req, &out)
}
