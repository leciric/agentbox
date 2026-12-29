package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Resources: where agents' time goes, and how much of it waited for CPU, disk
// and memory (internal/meter). Durations are milliseconds. The range is read
// by the hour: an hour that the range touches counts whole.

// ResourceQuery is a time range: a zero Since is the oldest kept, a zero
// Until is now, and Top is how many of the tool calls that waited most to
// list (10 when 0).
type ResourceQuery struct {
	Since, Until time.Time
	Top          int
}

func (q ResourceQuery) query() string {
	v := url.Values{}
	if !q.Since.IsZero() {
		v.Set("since", q.Since.UTC().Format(time.RFC3339Nano))
	}
	if !q.Until.IsZero() {
		v.Set("until", q.Until.UTC().Format(time.RFC3339Nano))
	}
	if q.Top > 0 {
		v.Set("top", strconv.Itoa(q.Top))
	}
	if len(v) == 0 {
		return ""
	}
	return "?" + v.Encode()
}

// ResourceSplit is what the measured time went on. The five parts add up to
// MeasuredMS; UnmeasuredMS is time that couldn't be told apart, in none of
// them.
type ResourceSplit struct {
	// ModelMS is in a turn, no tool call running and no answer awaited. A
	// command that runs on in the background isn't a call running: its time
	// is in here, or in IdleMS between turns.
	ModelMS int64 `json:"modelMs"`
	// ComputeMS is a tool call running, less ResourceWaitMS.
	ComputeMS int64 `json:"computeMs"`
	// ResourceWaitMS is a tool call running with everything in the agent
	// stalled: the largest of the CPU, disk and memory stalls, so a lower
	// bound.
	ResourceWaitMS int64 `json:"resourceWaitMs"`
	// WaitingMS is in a turn, waiting for a permission, an answer or a
	// credential.
	WaitingMS int64 `json:"waitingMs"`
	// IdleMS is the machine running with no turn, even if a command left in
	// the background is at work.
	IdleMS       int64 `json:"idleMs"`
	MeasuredMS   int64 `json:"measuredMs"`
	UnmeasuredMS int64 `json:"unmeasuredMs"`
}

// ResourceStall is the time stalled on one resource, out of the MeasuredMS it
// could be read over: SomeMS with at least one task waiting, FullMS with every
// task that wasn't idle waiting.
type ResourceStall struct {
	SomeMS     int64 `json:"someMs"`
	FullMS     int64 `json:"fullMs"`
	MeasuredMS int64 `json:"measuredMs"`
}

// ResourceStalls are the waits for each resource, over all the measured time,
// turn or not. They overlap, so they aren't parts of the split. One that is
// missing is unknown, not zero.
type ResourceStalls struct {
	CPU    *ResourceStall `json:"cpu,omitempty"`
	Disk   *ResourceStall `json:"disk,omitempty"`
	Memory *ResourceStall `json:"memory,omitempty"`
}

// ResourceCall is a tool call that waited for resources. Command is its first
// line, cut short, with secrets masked. WaitMS is the largest of CPUMS,
// DiskMS and MemoryMS, the full stalls of the whole agent while it ran, so
// calls that ran together share them.
type ResourceCall struct {
	Project  string    `json:"project"`
	Agent    string    `json:"agent"`
	Tool     string    `json:"tool"`
	Command  string    `json:"command,omitempty"`
	At       time.Time `json:"at"`
	MS       int64     `json:"ms"`
	WaitMS   int64     `json:"waitMs"`
	CPUMS    int64     `json:"cpuMs"`
	DiskMS   int64     `json:"diskMs"`
	MemoryMS int64     `json:"memoryMs"`
}

// AgentResourceTime is one agent's time. NotMeasured says why an agent isn't
// measured, as it is now (on a pool, or in the terminal), "" for one that is.
// One that went from its chat to the terminal still has the time from before.
type AgentResourceTime struct {
	Project string `json:"project"`
	Agent   string `json:"agent"`
	// Removed is an agent that is gone: its name may be another's by now.
	Removed     bool           `json:"removed,omitempty"`
	NotMeasured string         `json:"notMeasured,omitempty"`
	Split       ResourceSplit  `json:"split"`
	Stalls      ResourceStalls `json:"stalls"`
}

// AgentResourceReport is one agent's time over a range.
type AgentResourceReport struct {
	AgentResourceTime
	Since    *time.Time     `json:"since,omitempty"`
	Until    time.Time      `json:"until"`
	Commands []ResourceCall `json:"commands"`
}

// ProjectResourceReport is a project's: its agents, and their times added up
// (agent time, so several agents at once count each).
type ProjectResourceReport struct {
	Project  string              `json:"project"`
	Since    *time.Time          `json:"since,omitempty"`
	Until    time.Time           `json:"until"`
	Split    ResourceSplit       `json:"split"`
	Stalls   ResourceStalls      `json:"stalls"`
	Agents   []AgentResourceTime `json:"agents"`
	Commands []ResourceCall      `json:"commands"`
}

// VMResourceReport is the VM's own waits, and every agent's time added up.
type VMResourceReport struct {
	Since *time.Time `json:"since,omitempty"`
	Until time.Time  `json:"until"`
	// Stalls are the VM's own, from /proc/pressure.
	Stalls ResourceStalls `json:"stalls"`
	// StealMS is CPU time the host kept from the VM, summed over its CPUs,
	// out of StealMeasuredMS of time; nil when unknown.
	StealMS         *int64         `json:"stealMs,omitempty"`
	StealMeasuredMS int64          `json:"stealMeasuredMs,omitempty"`
	Agents          ResourceSplit  `json:"agents"`
	Commands        []ResourceCall `json:"commands"`
}

// AgentResourceReport reads where an agent's time went.
func (c *Client) AgentResourceReport(ctx context.Context, project, name string, q ResourceQuery) (AgentResourceReport, error) {
	var out AgentResourceReport
	err := c.do(ctx, http.MethodGet, "/v1/agents/"+url.PathEscape(project)+"/"+url.PathEscape(name)+"/resource-time"+q.query(), nil, &out)
	return out, err
}

// ProjectResourceReport reads where a project's agents' time went.
func (c *Client) ProjectResourceReport(ctx context.Context, project string, q ResourceQuery) (ProjectResourceReport, error) {
	var out ProjectResourceReport
	err := c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/resource-time"+q.query(), nil, &out)
	return out, err
}

// VMResourceReport reads the VM's waits.
func (c *Client) VMResourceReport(ctx context.Context, q ResourceQuery) (VMResourceReport, error) {
	var out VMResourceReport
	err := c.do(ctx, http.MethodGet, "/v1/resource-time"+q.query(), nil, &out)
	return out, err
}
