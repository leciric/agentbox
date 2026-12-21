package hubapi

import "time"

// PathPoolReport is the pool's run analytics over a time range (GET,
// PoolReport), for the hub's admin (the owner only, as PathPoolHistory). It
// is computed from the placements the hub keeps, which is all of them unless
// the hub was given a retention (PoolReport.KeptDays).
//
// Its query:
//   - from, to: the range, as dates (2026-12-01, to inclusive) in the
//     browser's time zone, or RFC 3339 times; the last 30 days by default,
//     and at most PoolReportMaxDays.
//   - tz: the browser's offset from UTC in minutes (-180 for UTC-3), which
//     days and weeks are counted in; 0 by default.
//   - group: day or week, how the per-period charts are grouped.
//   - repo, agent (the placement's label), token (a pool token's ID),
//     status (released, cancelled or failed), left (PoolLeft*, or failed),
//     node, arch, version (the runner's), pool (the hub pool's name): each
//     narrows it to placements with that value.
//
// An agent is a placement's label: the placements one agent was put on, a
// new one each time its runner went away (a re-place), add up. A run is a
// placement whose runner connected: its run time is from its runner's
// connecting to its end (or now), cut to the range, and its queue wait from
// its queueing to its runner's connecting.
const PathPoolReport = "/v1/pool/report"

// PoolReportMaxDays is the longest range PathPoolReport answers.
const PoolReportMaxDays = 400

// PoolReport answers PathPoolReport. Durations are in seconds.
type PoolReport struct {
	From  time.Time `json:"from"`
	To    time.Time `json:"to"` // exclusive
	Group string    `json:"group"`
	// KeptDays is how many days the hub keeps an ended placement, 0 for
	// ever: a range further back than that is missing what was pruned.
	KeptDays int `json:"keptDays,omitempty"`
	// MaxRunners is the most runner pods the pool runs at once and MaxNodes
	// the most nodes it has, as the hub was told; 0 when it wasn't.
	MaxRunners int `json:"maxRunners,omitempty"`
	MaxNodes   int `json:"maxNodes,omitempty"`
	// NodesSince is the first time a runner reported its node: before it,
	// the node counts are 0 because nothing said, not because none ran.
	NodesSince *time.Time `json:"nodesSince,omitempty"`

	Totals PoolReportTotals `json:"totals"`
	// Periods are the range's days or weeks, oldest first, each one there.
	Periods []PoolReportPeriod `json:"periods"`
	// Hours are the range's hours, oldest first, with the most runners and
	// distinct nodes there were at once in each.
	Hours []PoolReportHour `json:"hours"`
	// Durations is how many runs lasted how long, in PoolReportDurationBins.
	Durations []int `json:"durations"`
	// Repos are the repositories by run time, the most first, the top
	// PoolReportTopRepos of them; Other adds up the rest.
	Repos []PoolReportRepo `json:"repos"`
	Other *PoolReportRepo  `json:"other,omitempty"`
	// Agents are every agent that ran or was placed in the range, the most
	// run time first.
	Agents []PoolReportAgent `json:"agents"`
	// Options are the values the filters can take in the range, whatever
	// filters are set.
	Options PoolReportOptions `json:"options"`
	// NodeLoad is how busy each node was, as its runners reported it
	// (hubapi.PathPoolRunnerLoad): only the node filter narrows it.
	NodeLoad PoolReportNodeLoad `json:"nodeLoad"`
	// Pools splits the figures by hub pool: each pool the hub serves, in
	// its order, then any other a placement in the range was in.
	Pools []PoolReportPool `json:"pools"`
}

// PoolReportPool is one hub pool's share of a PoolReport.
type PoolReportPool struct {
	Name string `json:"name"`
	// Configured says the hub serves it now; a pool it no longer serves has
	// no descriptor.
	Configured bool `json:"configured,omitempty"`
	PoolDescriptor
	Agents     int     `json:"agents"`
	Placements int     `json:"placements"`
	Runs       int     `json:"runs"`
	RunSeconds float64 `json:"runSeconds"`
	// PeakRunners and PeakNodes are the most runners, and distinct nodes
	// with one, it had at once; NodeHours adds up, hour by hour, the most
	// nodes it had in that hour.
	PeakRunners int `json:"peakRunners"`
	PeakNodes   int `json:"peakNodes"`
	NodeHours   int `json:"nodeHours"`
	// Cost is NodeHours at its nodes' Spot price, from the hub's prices for
	// the pool; 0 without them. An estimate of its nodes only, never a bill:
	// a node kept with no runner on it isn't seen.
	Cost float64 `json:"cost,omitempty"`
}

// PoolReportNodeLoad is the nodes' CPU and memory over a report's range.
type PoolReportNodeLoad struct {
	// Step is the seconds each point of a node's Points covers.
	Step int `json:"step"`
	// Since is the first sample the hub has; before it the nodes' load is
	// unknown, not idle. Nil when no runner has reported one.
	Since *time.Time `json:"since,omitempty"`
	// Nodes are the nodes with a sample in the range, the highest peak CPU
	// first.
	Nodes []PoolReportNode `json:"nodes"`
}

// PoolReportNode is one node's load over the range. Percentages are 0 to 100.
type PoolReportNode struct {
	Node string `json:"node"`
	// Samples is how many minutes the node was sampled in the range.
	Samples int `json:"samples"`
	// PeakCPU and PeakMemory are its highest minute's, at PeakCPUAt and
	// PeakMemoryAt; MeanCPU and MeanMemory its minutes' mean.
	PeakCPU      float64   `json:"peakCPU"`
	PeakCPUAt    time.Time `json:"peakCPUAt"`
	MeanCPU      float64   `json:"meanCPU"`
	PeakMemory   float64   `json:"peakMemory"`
	PeakMemoryAt time.Time `json:"peakMemoryAt"`
	MeanMemory   float64   `json:"meanMemory"`
	// Cores and MemoryBytes are its size, as last reported.
	Cores       int   `json:"cores,omitempty"`
	MemoryBytes int64 `json:"memoryBytes,omitempty"`
	// PeakRunners is the most runners that reported from it in one minute;
	// MeanPodCPU and MeanPodMemory the mean of their pods' own use added
	// up, in % of one core and in bytes: what the rest of the node's load
	// isn't.
	PeakRunners   int     `json:"peakRunners"`
	MeanPodCPU    float64 `json:"meanPodCPU"`
	MeanPodMemory int64   `json:"meanPodMemory"`
	// Points are its load over the range, one per Step from the range's
	// start, with the step's highest minute; a step with no sample is
	// missing, not zero.
	Points []PoolReportLoadPoint `json:"points"`
}

// PoolReportLoadPoint is a node's highest CPU and memory in one step.
type PoolReportLoadPoint struct {
	Start  time.Time `json:"start"`
	CPU    float64   `json:"cpu"`
	Memory float64   `json:"memory"`
}

// PoolReportDurationBins are the upper bounds, in seconds, of the run
// duration histogram's bins; the last bin has none.
var PoolReportDurationBins = []int{5 * 60, 15 * 60, 30 * 60, 3600, 2 * 3600, 4 * 3600, 8 * 3600, 24 * 3600}

// PoolReportTopRepos is how many repositories PoolReport.Repos lists.
const PoolReportTopRepos = 8

// PoolReportTotals is the whole range at a glance.
type PoolReportTotals struct {
	// Agents is how many distinct agents were placed, Placements how many
	// placements, and Runs how many of them connected.
	Agents     int `json:"agents"`
	Placements int `json:"placements"`
	Runs       int `json:"runs"`
	// RunSeconds is the run time of every run, and PerDay that over the
	// range's days.
	RunSeconds    float64 `json:"runSeconds"`
	RunSecondsDay float64 `json:"runSecondsPerDay"`
	// An agent's run time is its runs' added up: the mean, median and 90th
	// percentile over the agents that ran, and the mean over runs.
	MeanAgent   float64 `json:"meanAgent"`
	MedianAgent float64 `json:"medianAgent"`
	P90Agent    float64 `json:"p90Agent"`
	MeanRun     float64 `json:"meanRun"`
	// WaitMedian and WaitP90 are the runs' queue waits.
	WaitMedian float64 `json:"waitMedian"`
	WaitP90    float64 `json:"waitP90"`
	// Preemptions counts the runners that left because their node was
	// drained (PoolLeftDraining: a spot eviction, mostly), and Replaces the
	// placements after an agent's first.
	Preemptions int `json:"preemptions"`
	Replaces    int `json:"replaces"`
	// PeakNodes and PeakRunners are the most there were at once.
	PeakNodes   int `json:"peakNodes"`
	PeakRunners int `json:"peakRunners"`
}

// PoolReportPeriod is one day or week of the range.
type PoolReportPeriod struct {
	Start time.Time `json:"start"`
	// Agents counts the agents that had a placement in it, each once, by
	// how its last placement there ended (running if it hasn't).
	Agents PoolReportOutcomes `json:"agents"`
	// RunSeconds is the run time in it, MeanAgent and MedianAgent that
	// per agent that ran in it.
	RunSeconds  float64 `json:"runSeconds"`
	MeanAgent   float64 `json:"meanAgent"`
	MedianAgent float64 `json:"medianAgent"`
	// Left counts the runners that left in it, by why.
	Left PoolReportLeft `json:"left"`
	// Waits is how many runs connected in it, and WaitMedian and WaitP90
	// their queue waits.
	Waits      int     `json:"waits"`
	WaitMedian float64 `json:"waitMedian"`
	WaitP90    float64 `json:"waitP90"`
}

// PoolReportOutcomes counts agents by outcome.
type PoolReportOutcomes struct {
	Released  int `json:"released"`
	Cancelled int `json:"cancelled"`
	Failed    int `json:"failed"`
	Running   int `json:"running"`
}

// PoolReportLeft counts runners by why they left (PoolLeft*), and the
// placements that failed.
type PoolReportLeft struct {
	Released int `json:"released"`
	Idle     int `json:"idle"`
	Draining int `json:"draining"`
	Vanished int `json:"vanished"`
	Failed   int `json:"failed"`
}

// PoolReportHour is one hour: the most runners, and distinct nodes with a
// runner, there were at once.
type PoolReportHour struct {
	Start   time.Time `json:"start"`
	Runners int       `json:"runners"`
	Nodes   int       `json:"nodes"`
}

// PoolReportRepo is one repository's runs.
type PoolReportRepo struct {
	Repo       string  `json:"repo"`
	Agents     int     `json:"agents"`
	Runs       int     `json:"runs"`
	RunSeconds float64 `json:"runSeconds"`
}

// PoolReportAgent is one agent: its placements in the range added up.
type PoolReportAgent struct {
	Label string `json:"label"`
	Repo  string `json:"repo"` // its last placement's
	Token string `json:"token,omitempty"`
	// Placements, Runs (those that connected) and Replaces (the placements
	// after its first).
	Placements int `json:"placements"`
	Runs       int `json:"runs"`
	Replaces   int `json:"replaces"`
	// RunSeconds is its runs' added up; MeanRun and MedianRun per run.
	RunSeconds float64 `json:"runSeconds"`
	MeanRun    float64 `json:"meanRun"`
	MedianRun  float64 `json:"medianRun"`
	MeanWait   float64 `json:"meanWait"`
	// Status is its last placement's (PoolQueued, PoolClaimed or an ended
	// one), and LastSeen when it ended, or now if it hasn't.
	Status   string    `json:"status"`
	LastSeen time.Time `json:"lastSeen"`
}

// PoolReportOptions are the values a report's filters can take.
type PoolReportOptions struct {
	Repos    []string            `json:"repos"`
	Tokens   []PoolReportTokenID `json:"tokens"`
	Nodes    []string            `json:"nodes"`
	Arches   []string            `json:"arches"`
	Versions []string            `json:"versions"`
	Pools    []string            `json:"pools"`
}

// PoolReportTokenID is a pool token, by ID and label ("" once revoked).
type PoolReportTokenID struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
