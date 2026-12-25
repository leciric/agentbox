package trace

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"agentbox/internal/api"
)

// An agent's create, from its spans: the "job create" span, and under it one
// span for each step (Step), so that the whole of it is accounted for. What a
// step waited on — Incus calls, git commands, transactions — is under the
// step, and what no step covers is said as such rather than left to guess.

const (
	createSpan  = "job create"
	stepPrefix  = "create: "
	afterPrefix = "created: "
	// shortCall is the shortest call a step names.
	shortCall = 50.0
	// stepCalls is the most calls a step names, its longest.
	stepCalls = 8
)

// Step runs fn as one step of making the agent ref ("" while it has no name).
func Step(ctx context.Context, name, ref string, fn func(context.Context) error) error {
	return step(ctx, stepPrefix+name, ref, fn)
}

// StepAfter is Step for what is left once the agent has begun, which nobody
// waits for.
func StepAfter(ctx context.Context, name, ref string, fn func(context.Context) error) error {
	return step(ctx, afterPrefix+name, ref, fn)
}

func step(ctx context.Context, name, ref string, fn func(context.Context) error) error {
	ctx, span := Start(ctx, name)
	if ref != "" {
		span.Set("agent", ref)
	}
	err := fn(ctx)
	span.End(err)
	return err
}

// Within reports whether ctx is inside a span being measured.
func Within(ctx context.Context) bool {
	l, _ := ctx.Value(ctxKey{}).(*Live)
	return l != nil
}

// Creates is the creates among spans, newest first, each with its steps in
// the order they started.
func Creates(spans []Span) []api.AgentCreate {
	children := map[string][]Span{}
	for _, s := range spans {
		if s.Parent != "" {
			children[s.Parent] = append(children[s.Parent], s)
		}
	}
	out := []api.AgentCreate{}
	for _, root := range spans {
		if root.Name != createSpan || root.ID == "" {
			continue
		}
		c := api.AgentCreate{Start: root.Start, DurationMS: root.DurationMS, Error: root.Error, Steps: []api.CreateStep{}}
		c.Project, _ = root.Attrs["target"].(string)
		var covered [][2]float64
		eachStep(children, root.ID, func(s Span) {
			name, after := strings.CutPrefix(s.Name, afterPrefix)
			if !after {
				name = strings.TrimPrefix(s.Name, stepPrefix)
			}
			if ref, _ := s.Attrs["agent"].(string); ref != "" {
				c.Agent = ref
			}
			st := toStep(root, s)
			st.Name, st.After = name, after
			st.Calls = calls(children, root, s.ID)
			c.Steps = append(c.Steps, st)
			if !after {
				covered = append(covered, [2]float64{st.StartMS, st.StartMS + st.DurationMS})
			}
		})
		slices.SortStableFunc(c.Steps, byStart)
		c.UntracedMS = round(uncovered(covered, root.DurationMS))
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b api.AgentCreate) int { return b.Start.Compare(a.Start) })
	return out
}

func isStep(s Span) bool {
	return strings.HasPrefix(s.Name, stepPrefix) || strings.HasPrefix(s.Name, afterPrefix)
}

// eachStep calls fn for the steps under the span id. A step has no steps.
func eachStep(children map[string][]Span, id string, fn func(Span)) {
	for _, s := range children[id] {
		if isStep(s) {
			fn(s)
		} else {
			eachStep(children, s.ID, fn)
		}
	}
}

// calls is what the span id's work waited on, its longest calls, in the order
// they started.
func calls(children map[string][]Span, root Span, id string) []api.CreateStep {
	var out []api.CreateStep
	var walk func(string)
	walk = func(id string) {
		for _, s := range children[id] {
			if s.DurationMS >= shortCall {
				out = append(out, toStep(root, s))
			}
			walk(s.ID)
		}
	}
	walk(id)
	slices.SortStableFunc(out, func(a, b api.CreateStep) int { return cmpFloat(b.DurationMS, a.DurationMS) })
	out = out[:min(len(out), stepCalls)]
	slices.SortStableFunc(out, byStart)
	return out
}

func toStep(root, s Span) api.CreateStep {
	name := s.Name
	if device, _ := s.Attrs["device"].(string); device != "" {
		name += " " + device
	}
	return api.CreateStep{
		Name: name, StartMS: MS(s.Start.Sub(root.Start).Round(time.Microsecond)), DurationMS: s.DurationMS, Error: s.Error,
	}
}

func byStart(a, b api.CreateStep) int { return cmpFloat(a.StartMS, b.StartMS) }

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// uncovered is how much of [0, total] no interval covers.
func uncovered(intervals [][2]float64, total float64) float64 {
	slices.SortFunc(intervals, func(a, b [2]float64) int { return cmpFloat(a[0], b[0]) })
	left, at := 0.0, 0.0
	for _, i := range intervals {
		if start := math.Min(i[0], total); start > at {
			left += start - at
		}
		at = math.Max(at, math.Min(i[1], total))
	}
	return left + math.Max(total-at, 0)
}

// Steps times steps that follow one another, each ending where the next
// begins. The zero value isn't one: NewSteps makes it.
type Steps struct {
	ctx  context.Context
	ref  string
	live *Live
}

// NewSteps is Steps under the span in ctx, of making the agent ref ("" while
// it has no name).
func NewSteps(ctx context.Context, ref string) *Steps { return &Steps{ctx: ctx, ref: ref} }

// Next ends the step before and starts name, and returns the context to run
// it with.
func (s *Steps) Next(name string) context.Context {
	s.End(nil)
	ctx, live := Start(s.ctx, stepPrefix+name)
	if s.ref != "" {
		live.Set("agent", s.ref)
	}
	s.live = live
	return ctx
}

// For is Steps for the same create once its agent has a name.
func (s *Steps) For(ref string) *Steps {
	s.End(nil)
	return NewSteps(s.ctx, ref)
}

// Time starts name and returns what ends it, for a deferred call.
func (s *Steps) Time(name string) (end func()) {
	s.Next(name)
	return func() { s.End(nil) }
}

// End ends the last step, failed if err isn't nil.
func (s *Steps) End(err error) {
	s.live.End(err)
	s.live = nil
}

// Under is ctx with the span of from: for work that goes on in a context of
// its own and still belongs to what started it.
func Under(ctx, from context.Context) context.Context {
	if l, ok := from.Value(ctxKey{}).(*Live); ok {
		return context.WithValue(ctx, ctxKey{}, l)
	}
	return ctx
}
