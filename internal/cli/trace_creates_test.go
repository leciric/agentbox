package cli

import (
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
)

func TestWriteCreates(t *testing.T) {
	var b strings.Builder
	writeCreates(&b, []api.AgentCreate{{
		Agent: "p/agent-01", Start: time.Now(), DurationMS: 4000, UntracedMS: 12,
		Steps: []api.CreateStep{
			{Name: "in-agent API", StartMS: 1000, DurationMS: 1000, Calls: []api.CreateStep{{Name: "incus config device add agentbox", StartMS: 1000, DurationMS: 990}}},
			{Name: "session", StartMS: 3900, DurationMS: 100, Error: "no luck"},
			{Name: "browser", StartMS: 4100, DurationMS: 5000, After: true},
		},
	}, {Project: "p"}}, 1, time.Hour)
	for _, want := range []string{
		"p/agent-01  4.0s\n",
		"  in-agent API ", "+1.0s", "            " + strings.Repeat("█", 11) + "\n",
		"    incus config device add agentbox ",
		"failed: no luck\n",
		"\n+ browser ",
		"not traced", "12ms\n",
		"… 1 more\n",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %q in:\n%s", want, b.String())
		}
	}
	b.Reset()
	writeCreates(&b, nil, 5, time.Hour)
	if got := b.String(); got != "No agents were made in the last 1h0m0s.\n" {
		t.Errorf("without creates: %q", got)
	}
}
