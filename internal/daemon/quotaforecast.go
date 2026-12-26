package daemon

import (
	"context"
	"strings"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// What a Claude account's figures say about now, and about when they reset:
// whether one is too old to go by, and how much will probably be left over.

// limitSpan is how one of an account's windows is read.
type limitSpan struct {
	// length is the window's own.
	length time.Duration
	// old is how long a figure says anything about now. Nothing AgentBox runs
	// can have changed it since, or there would be a newer one, but the
	// account is used outside AgentBox too.
	old time.Duration
	// recent is the stretch the rate is measured over, and young how far into
	// a window it is too early to tell one.
	recent, young time.Duration
}

func limitSpanOf(name string) (limitSpan, bool) {
	switch {
	case name == fiveHour:
		return limitSpan{length: 5 * time.Hour, old: time.Hour, recent: time.Hour, young: 10 * time.Minute}, true
	case isWeekly(name):
		return limitSpan{length: 7 * 24 * time.Hour, old: 12 * time.Hour, recent: 24 * time.Hour, young: 3 * time.Hour}, true
	}
	return limitSpan{}, false
}

const (
	fiveHour = "five_hour"
	sevenDay = "seven_day"
)

// isWeekly reports the weekly window, or one of a model's own.
func isWeekly(name string) bool { return strings.HasPrefix(name, sevenDay) }

// limitPoints are a reading's figures as the history keeps them. The reset is
// kept to the minute, so the same window reads the same each time.
func limitPoints(r acp.RateLimit, at time.Time) []state.LimitPoint {
	out := make([]state.LimitPoint, 0, len(r.UnifiedWindows))
	for name, w := range r.UnifiedWindows {
		out = append(out, state.LimitPoint{Name: name, At: at, Used: w.Utilization, ResetsAt: time.Unix(w.ResetsAt, 0).Round(time.Minute)})
	}
	return out
}

// oldLimit reports whether a figure read at says nothing about now any more.
func oldLimit(w api.ClaudeLimitWindow, at, now time.Time) bool {
	span, ok := limitSpanOf(w.Name)
	return !now.Before(w.ResetsAt) || ok && now.Sub(at) > span.old
}

// leftAtReset is how much of w will probably be left when it resets, if it
// goes on being used as over the last day (the last hour, for the 5-hour
// window), or as on average since it started when the history doesn't go back
// that far. nil when the window has only just started.
//
// Time without a chat counts: someone who works eight hours a day uses a
// third as much of a day as of a working hour.
func leftAtReset(w api.ClaudeLimitWindow, points []state.LimitPoint, now time.Time) *float64 {
	span, ok := limitSpanOf(w.Name)
	if !ok {
		return nil
	}
	// Every window starts at nothing used.
	from, base := w.ResetsAt.Add(-span.length), 0.0
	if since := now.Add(-span.recent); since.After(from) {
		for _, p := range points {
			if p.Name == w.Name && !p.At.After(since) && p.ResetsAt.Sub(w.ResetsAt).Abs() < span.length/10 {
				from, base = since, p.Used
			}
		}
	}
	if now.Sub(from) < span.young {
		return nil
	}
	rate := max(w.Utilization-base, 0) / float64(now.Sub(from))
	left := min(max(1-w.Utilization-rate*float64(w.ResetsAt.Sub(now)), 0), 1)
	return &left
}

// forecast fills in what limit's figures say about now and the reset.
func (s *Server) forecast(ctx context.Context, limit *api.ClaudeLimit, now time.Time) {
	points, err := s.store.LimitPoints(ctx, limit.Account)
	if err != nil {
		s.logf("reading %s's usage history: %v", limit.Account, err)
	}
	for i := range limit.Windows {
		w := &limit.Windows[i]
		if w.Old = oldLimit(*w, limit.At, now); !w.Old {
			w.LeftAtReset = leftAtReset(*w, points, now)
		}
	}
}
