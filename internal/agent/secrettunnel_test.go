package agent_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentbox/internal/secrets"
	"agentbox/internal/state"
)

// Incus runs a process for each proxy device of a running machine, so only an
// agent with a secret mapped to a host has the one to the secret proxy, and
// one that reaches another agent's socket is never kept.
func TestSecretTunnelOnlyWhereASecretNeedsIt(t *testing.T) {
	const add = "config device add ab-agent-01 agentbox-secrets proxy connect=unix:/t/ab-agent-01.sock listen=tcp:127.10.0.1:443 bind=instance"
	const remove = "config device remove ab-agent-01 agentbox-secrets"
	device := func(instance string) string {
		return `{"agentbox-secrets": {"type": "proxy", "connect": "unix:/t/` + instance + `.sock"}}`
	}
	for _, tc := range []struct {
		name, devices string
		delivery      secrets.Delivery
		want          []string
	}{
		{"mapped, without it", `{}`, secrets.Delivery{Host: "api.example.com", Header: "Authorization"}, []string{add}},
		{"mapped, with it", device("ab-agent-01"), secrets.Delivery{Host: "api.example.com", Header: "Authorization"}, nil},
		{"mapped, with another agent's", device("ab-agent-02"), secrets.Delivery{Host: "api.example.com", Header: "Authorization"}, []string{remove, add}},
		{"none mapped, without it", `{}`, secrets.Delivery{Env: true}, nil},
		{"none mapped, with it", device("ab-agent-01"), secrets.Delivery{Env: true}, []string{remove}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			inc, calls := loggingIncus(t, `case "$1" in query) echo '{"devices": `+tc.devices+`}' ;; exec) cat >/dev/null ;; esac`)
			f := setup(t, inc)
			f.m.Secrets = secrets.Store{State: f.st, KeyPath: filepath.Join(t.TempDir(), "secrets.key")}
			f.m.SecretProxyCA = []byte("ca")
			f.m.SecretProxySocket = func(instance string) string { return "/t/" + instance + ".sock" }
			if _, err := f.m.Secrets.Set(ctx, "hello-stack", "", "TOKEN", "a-long-enough-value"); err != nil {
				t.Fatal(err)
			}
			if _, err := f.m.Secrets.SetDelivery(ctx, "hello-stack", "", "TOKEN", tc.delivery); err != nil {
				t.Fatal(err)
			}
			if err := f.m.WriteSecrets(ctx, state.Agent{Project: "hello-stack", Name: "agent-01", Instance: "ab-agent-01"}); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, c := range calls() {
				if strings.HasPrefix(c, "config device ") {
					got = append(got, c)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("device changes:\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}
