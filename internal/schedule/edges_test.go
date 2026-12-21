package schedule

import (
	"strings"
	"testing"
	"time"
)

func utc(y int, m time.Month, d, h, mi int) time.Time {
	return time.Date(y, m, d, h, mi, 0, 0, time.UTC)
}

func nextOf(t *testing.T, expr string, after time.Time, loc *time.Location) (time.Time, bool) {
	t.Helper()
	c, err := ParseCron(expr)
	if err != nil {
		t.Fatalf("%q: %v", expr, err)
	}
	return c.Next(after, loc)
}

func TestCronMonthEnds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		expr        string
		after, want time.Time
	}{
		// 31st skips the months that are too short, not clamped to their last day.
		{"0 0 31 * *", utc(2026, 1, 31, 0, 0), utc(2026, 3, 31, 0, 0)},
		{"0 0 31 * *", utc(2026, 3, 31, 0, 0), utc(2026, 5, 31, 0, 0)},
		{"0 0 30 * *", utc(2026, 1, 30, 0, 0), utc(2026, 3, 30, 0, 0)},
		// Leap years: 2028 has a 29 February, 2100 doesn't.
		{"0 0 29 2 *", utc(2026, 3, 1, 0, 0), utc(2028, 2, 29, 0, 0)},
		{"0 0 29 2 *", utc(2100, 3, 1, 0, 0), utc(2104, 2, 29, 0, 0)},
		// Year end rolls over.
		{"59 23 31 12 *", utc(2026, 12, 31, 23, 59), utc(2027, 12, 31, 23, 59)},
		{"0 0 1 1 *", utc(2026, 12, 31, 23, 59), utc(2027, 1, 1, 0, 0)},
		// Comma lists, ranges with steps and month names.
		{"0 0 1,15 * *", utc(2026, 2, 15, 0, 0), utc(2026, 3, 1, 0, 0)},
		{"0 0 1 jan,jul *", utc(2026, 1, 1, 0, 0), utc(2026, 7, 1, 0, 0)},
		{"10-20/5 * * * *", utc(2026, 1, 1, 0, 10), utc(2026, 1, 1, 0, 15)},
		{"10-20/5 * * * *", utc(2026, 1, 1, 0, 20), utc(2026, 1, 1, 1, 10)},
		{"5/20 * * * *", utc(2026, 1, 1, 0, 6), utc(2026, 1, 1, 0, 25)}, // N/step runs from N to the top
		// Seconds in after don't make a minute match twice.
		{"* * * * *", time.Date(2026, 1, 1, 0, 0, 30, 0, time.UTC), utc(2026, 1, 1, 0, 1)},
	} {
		got, ok := nextOf(t, tc.expr, tc.after, time.UTC)
		if !ok || !got.Equal(tc.want) {
			t.Errorf("%s after %s = %s, %v; want %s", tc.expr, tc.after, got, ok, tc.want)
		}
	}
}

func TestCronNeverMatches(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		expr  string
		after time.Time
	}{
		{"0 0 30 2 *", utc(2026, 1, 1, 0, 0)},
		{"0 0 31 4 *", utc(2026, 1, 1, 0, 0)},
		// The next 29 February after 2097 is 2104, beyond the five years looked at.
		{"0 0 29 2 *", utc(2097, 1, 1, 0, 0)},
		{"0 0 29 2 *", utc(2096, 3, 1, 0, 0)},
	} {
		if got, ok := nextOf(t, tc.expr, tc.after, time.UTC); ok {
			t.Errorf("%s after %s matched %s", tc.expr, tc.after, got)
		}
	}
}

func TestCronDST(t *testing.T) {
	t.Parallel()
	ny := mustLoad(t, "America/New_York")
	// New York: clocks go 02:00 → 03:00 on 8 March 2026 and 02:00 → 01:00 on 1 November.
	t.Run("skipped time runs once at the time it is moved to", func(t *testing.T) {
		t.Parallel()
		first, ok := nextOf(t, "30 2 * * *", utc(2026, 3, 8, 6, 0), ny) // 01:00 EST
		if !ok || !first.Equal(utc(2026, 3, 8, 7, 30)) {                // 03:30 EDT
			t.Fatalf("got %s, %v", first, ok)
		}
		second, ok := nextOf(t, "30 2 * * *", first, ny)
		if !ok || !second.Equal(utc(2026, 3, 9, 6, 30)) { // 02:30 EDT next day
			t.Fatalf("after the moved run: %s, %v", second, ok)
		}
	})
	t.Run("every minute through the gap never goes backwards", func(t *testing.T) {
		t.Parallel()
		c, _ := ParseCron("*/30 * * * *")
		at := utc(2026, 3, 8, 6, 30) // 01:30 EST
		for range 8 {
			next, ok := c.Next(at, ny)
			if !ok || !next.After(at) || next.Sub(at) > time.Hour {
				t.Fatalf("after %s got %s, %v", at.In(ny), next.In(ny), ok)
			}
			at = next
		}
	})
	t.Run("repeated time runs at its first occurrence only", func(t *testing.T) {
		t.Parallel()
		first, ok := nextOf(t, "30 1 * * *", utc(2026, 11, 1, 0, 0), ny) // 20:00 EDT the day before
		if !ok || !first.Equal(utc(2026, 11, 1, 5, 30)) {                // 01:30 EDT
			t.Fatalf("got %s, %v", first, ok)
		}
		second, ok := nextOf(t, "30 1 * * *", first, ny)
		if !ok || !second.Equal(utc(2026, 11, 2, 6, 30)) { // 01:30 EST next day, not the repeated 01:30
			t.Fatalf("after the first run: %s, %v", second, ok)
		}
	})
	t.Run("a daily 09:00 stays 09:00 local across the change", func(t *testing.T) {
		t.Parallel()
		got, _ := nextOf(t, "0 9 * * *", utc(2026, 3, 7, 15, 0), ny) // 10:00 EST on the 7th
		if want := utc(2026, 3, 8, 13, 0); !got.Equal(want) {        // 09:00 EDT
			t.Fatalf("got %s want %s", got, want)
		}
	})
}

// TestCronDSTEast covers zones east of New York, where time.Date already puts
// a skipped time after the gap and wallTime must leave it there.
func TestCronDSTEast(t *testing.T) {
	t.Parallel()
	// Berlin: 02:00 CET → 03:00 CEST on 29 March 2026, 03:00 CEST → 02:00 CET on 25 October.
	// London: 01:00 GMT → 02:00 BST on 29 March 2026, 02:00 BST → 01:00 GMT on 25 October.
	for _, tc := range []struct {
		name, zone, expr     string
		after, first, second time.Time
	}{
		{"Berlin gap", "Europe/Berlin", "30 2 * * *",
			utc(2026, 3, 29, 0, 0),   // 01:00 CET
			utc(2026, 3, 29, 1, 30),  // 03:30 CEST, not 01:30 CET
			utc(2026, 3, 30, 0, 30)}, // 02:30 CEST next day
		{"Berlin overlap", "Europe/Berlin", "30 2 * * *",
			utc(2026, 10, 24, 22, 0),  // 00:00 CEST
			utc(2026, 10, 25, 0, 30),  // 02:30 CEST, the first of the two
			utc(2026, 10, 26, 1, 30)}, // 02:30 CET next day, not the repeated 02:30
		{"London gap", "Europe/London", "30 1 * * *",
			utc(2026, 3, 29, 0, 0),   // 00:00 GMT
			utc(2026, 3, 29, 1, 30),  // 02:30 BST, not 00:30 GMT
			utc(2026, 3, 30, 0, 30)}, // 01:30 BST next day
		{"London overlap", "Europe/London", "30 1 * * *",
			utc(2026, 10, 24, 23, 0),  // 00:00 BST
			utc(2026, 10, 25, 0, 30),  // 01:30 BST, the first of the two
			utc(2026, 10, 26, 1, 30)}, // 01:30 GMT next day, not the repeated 01:30
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			loc := mustLoad(t, tc.zone)
			first, ok := nextOf(t, tc.expr, tc.after, loc)
			if !ok || !first.Equal(tc.first) {
				t.Fatalf("got %s, %v; want %s", first.In(loc), ok, tc.first.In(loc))
			}
			second, ok := nextOf(t, tc.expr, first, loc)
			if !ok || !second.Equal(tc.second) {
				t.Fatalf("after the first run: %s, %v; want %s", second.In(loc), ok, tc.second.In(loc))
			}
		})
	}
}

func TestEveryEdges(t *testing.T) {
	t.Parallel()
	at := utc(2026, 1, 1, 0, 0)
	s := Spec{Kind: Every, At: at, Every: time.Hour}
	for _, tc := range []struct{ after, want time.Time }{
		{at.Add(-time.Hour), at},
		{at, at.Add(time.Hour)}, // strictly after
		{at.Add(59*time.Minute + 59*time.Second), at.Add(time.Hour)},
		{at.Add(25 * time.Hour), at.Add(26 * time.Hour)},
	} {
		if got, ok := s.Next(tc.after); !ok || !got.Equal(tc.want) {
			t.Errorf("after %s: %s, %v; want %s", tc.after, got, ok, tc.want)
		}
	}
	if _, ok := (Spec{Kind: Every, At: at}).Next(at); ok {
		t.Error("an interval of zero ran")
	}
	if _, ok := (Spec{Kind: OnEvent, Event: EventCIFailed}).Next(at); ok {
		t.Error("an event schedule has a time")
	}
	if _, ok := (Spec{Kind: Cron, Cron: "nope"}).Next(at); ok {
		t.Error("an unparsable cron ran")
	}
	if _, ok := (Spec{Kind: Once, At: at}).Next(at); ok {
		t.Error("a once at exactly now ran again")
	}
}

func TestDescribe(t *testing.T) {
	t.Parallel()
	lisbon := mustLoad(t, "Europe/Lisbon")
	at := utc(2026, 7, 1, 8, 0) // 09:00 WEST
	for _, tc := range []struct {
		s    Spec
		want string
	}{
		{Spec{Kind: Once, At: at, Location: lisbon}, "once, at Wed 1 Jul 2026 09:00 WEST"},
		{Spec{Kind: Every, Every: 90 * time.Minute}, "every 1h30m"},
		{Spec{Kind: Every, Every: 48 * time.Hour}, "every 2d"},
		{Spec{Kind: Cron, Cron: "0 9 * * 1-5", Location: lisbon}, `cron "0 9 * * 1-5" (Europe/Lisbon)`},
		{Spec{Kind: OnEvent, Event: EventCIFailed}, "when CI fails on the default branch"},
		{Spec{Kind: OnEvent, Event: EventReviewRequested}, "when a review is requested from the user"},
		{Spec{Kind: OnEvent, Event: EventIssueLabeled, Label: "bug"}, `when an issue is labelled "bug"`},
		{Spec{Kind: OnEvent, Event: EventPROpened}, "when a pull request from outside AgentBox is opened"},
		{Spec{Kind: OnEvent, Event: "weird"}, "on event weird"},
		{Spec{Kind: "bogus"}, "bogus"},
	} {
		if got := tc.s.Describe(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.s, got, tc.want)
		}
	}
}

func TestFormatAndParseEvery(t *testing.T) {
	t.Parallel()
	for in, want := range map[time.Duration]string{
		5 * time.Minute: "5m", time.Hour: "1h", 25 * time.Hour: "25h", 24 * time.Hour: "1d", 150 * time.Minute: "2h30m",
	} {
		if got := FormatEvery(in); got != want {
			t.Errorf("FormatEvery(%s) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]time.Duration{" 1D ": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "2H30M": 150 * time.Minute} {
		if got, err := ParseEvery(in); err != nil || got != want {
			t.Errorf("ParseEvery(%q) = %s, %v; want %s", in, got, err, want)
		}
	}
	for _, in := range []string{"", "0d", "-1d", "1.5d", "xd", "soon", "5"} {
		if _, err := ParseEvery(in); err == nil {
			t.Errorf("ParseEvery(%q) accepted", in)
		}
	}
}

func TestParseAtEdges(t *testing.T) {
	t.Parallel()
	ny := mustLoad(t, "America/New_York")
	now := utc(2026, 3, 8, 6, 0) // 01:00 EST on the day clocks go forward
	// A bare time of day in the gap lands after the gap, not in the past.
	got, err := ParseAt("02:30", ny, now)
	if err != nil || !got.Equal(utc(2026, 3, 8, 7, 30)) { // 03:30 EDT, not 01:30 EST
		t.Fatalf("02:30 = %s, %v", got, err)
	}
	berlin := mustLoad(t, "Europe/Berlin")
	got, err = ParseAt("02:30", berlin, utc(2026, 3, 29, 0, 0)) // 01:00 CET
	if err != nil || !got.Equal(utc(2026, 3, 29, 1, 30)) {      // 03:30 CEST, not 01:30 CET
		t.Fatalf("02:30 = %s, %v", got, err)
	}
	// A time of day already past today means tomorrow.
	got, err = ParseAt("00:30", ny, now)
	if err != nil || !got.Equal(utc(2026, 3, 9, 4, 30)) { // 00:30 EDT on the 9th
		t.Fatalf("00:30 = %s, %v", got, err)
	}
	// An exact RFC 3339 time keeps its instant.
	got, err = ParseAt("2026-10-19T09:00:00+01:00", ny, now)
	if err != nil || !got.Equal(utc(2026, 10, 19, 8, 0)) {
		t.Fatalf("rfc3339 = %s, %v", got, err)
	}
	got, err = ParseAt("2026-10-19T09:00:30", ny, now)
	if err != nil || got.Second() != 30 || got.Location() != ny {
		t.Fatalf("with seconds = %s, %v", got, err)
	}
	for _, bad := range []string{"", "25:00", "tomorrow", "2026-13-01 09:00", "9"} {
		if _, err := ParseAt(bad, ny, now); err == nil || !strings.Contains(err.Error(), "isn't a time") {
			t.Errorf("ParseAt(%q) err = %v", bad, err)
		}
	}
}

func TestCheckEvents(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		s    Spec
		want string
	}{
		{Spec{Kind: OnEvent, Event: "nope"}, "unknown event"},
		{Spec{Kind: OnEvent, Event: EventIssueLabeled, Label: "  "}, "needs the label"},
		{Spec{Kind: Once}, "needs a time"},
		{Spec{Kind: Every, Every: time.Minute, At: utc(2026, 1, 1, 0, 0)}, "at most often"},
		{Spec{Kind: Every, Every: time.Hour}, "time to count from"},
		{Spec{Kind: Cron, Cron: "x"}, "five fields"},
		{Spec{Kind: "zzz"}, "unknown kind"},
	} {
		if err := tc.s.Check(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: err = %v, want %q", tc.s, err, tc.want)
		}
	}
	if err := (Spec{Kind: OnEvent, Event: EventIssueLabeled, Label: "bug"}).Check(); err != nil {
		t.Error(err)
	}
}

func TestCronParseErrorsNameTheField(t *testing.T) {
	t.Parallel()
	for expr, field := range map[string]string{
		"61 * * * *": "minute", "* 25 * * *": "hour", "* * 32 * *": "day of the month",
		"* * * 0 *": "month", "* * * * 8": "day of the week", "* * * * mon-fri-x": "day of the week",
		"1/x * * * *": "step", "* * * * *,": "day of the week",
	} {
		_, err := ParseCron(expr)
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("%q: %v, want mention of %q", expr, err, field)
		}
	}
	for _, d := range []string{"@yearly", "@annually", "@monthly", "@weekly", "@daily", "@midnight", "@hourly", " @DAILY "} {
		if _, err := ParseCron(d); err != nil {
			t.Errorf("%s: %v", d, err)
		}
	}
}
