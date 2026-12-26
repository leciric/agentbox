package cli_test

import (
	"regexp"
	"testing"

	"agentbox/internal/testutil"
)

// TestTodoAndQuotaCommands adds a todo to run with quota to spare, takes the
// mark off and on, and sets the project's quota plan.
func TestTodoAndQuotaCommands(t *testing.T) {
	isolate(t)
	startDaemon(t)
	if _, err := run(t, "", "add", testutil.FixtureRepo(t, "hello-stack")); err != nil {
		t.Fatal(err)
	}
	ok := func(args ...string) string {
		t.Helper()
		out, err := run(t, "", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out
	}
	mustContain(t, ok("todo", "list", "hello-stack"), "has no todos")
	out := ok("todo", "add", "hello-stack", "Raise coverage", "--spare")
	mustContain(t, out, "1. [ ] Raise coverage", "runs with quota to spare")
	id := regexp.MustCompile(`id ([0-9a-f]+)`).FindStringSubmatch(out)
	if id == nil {
		t.Fatalf("no id in %q", out)
	}
	if out := ok("todo", "unspare", "hello-stack", id[1]); regexp.MustCompile("quota").MatchString(out) {
		t.Fatalf("still marked: %q", out)
	}
	mustContain(t, ok("todo", "spare", "hello-stack", id[1]), "runs with quota to spare")

	mustContain(t, ok("quota", "hello-stack"), "hello-stack: off", "from 24h before", "stops at 95%", "It is off, so nothing starts by itself")
	mustContain(t, ok("quota", "hello-stack", "on", "--before", "12", "--stop-at", "90", "--quiet", "09:00-18:00"),
		"hello-stack: on", "from 12h before", "stops at 90%", "nothing between 09:00 and 18:00")
	mustContain(t, ok("quota", "hello-stack", "--quiet", "none"), "on", "no quiet hours")
	if _, err := run(t, "", "quota", "hello-stack", "--stop-at", "0"); err == nil {
		t.Error("a level of 0% was taken")
	}
	mustContain(t, ok("todo", "done", "hello-stack", id[1]), "[x] Raise coverage")
}
