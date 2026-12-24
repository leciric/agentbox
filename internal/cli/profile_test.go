package cli

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentbox/internal/api"
)

// profilesAgainst is a daemon with two profiles and three places, and what it
// was asked to change.
func profilesAgainst(t *testing.T) (*api.Client, chan api.UpdateAccountProfileRequest) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "lead.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	work := api.AccountProfile{ID: 2, Name: "Work", ClaudeAccount: "work", AllowedAccounts: map[string][]string{"claude": {"work", "team"}},
		OpenCodeAccounts: map[string]string{"anthropic": "team"}, Places: api.ProfilePlaces{AllComputers: true, Allowed: []string{"pool:eu"}, Default: "local"}, Projects: []string{"web"}}
	sent := make(chan api.UpdateAccountProfileRequest, 8)
	mux := http.NewServeMux()
	reply := func(v any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(v) }
	}
	mux.HandleFunc("GET /v1/auth/account-profiles", reply([]api.AccountProfile{{ID: 1, Name: "Default", Default: true, Places: api.ProfilePlaces{AllComputers: true, Default: "local"}}, work}))
	mux.HandleFunc("GET /v1/places", reply(api.Places{Places: []api.Place{
		{ID: "local", Kind: api.PlaceKindComputer, Name: "Desk", Self: true, State: api.PlaceOnline, Load: &api.PlaceLoad{Running: 3}, Profiles: []api.PlaceProfile{{ID: 1, Name: "Default"}}},
		{ID: "machine:connect:mB", Kind: api.PlaceKindComputer, Name: "Laptop", From: "connect", State: api.PlaceOffline, Error: "off"},
		{ID: "hub:h", Kind: api.PlaceKindHub, Name: "h", State: api.PlaceOnline, Pools: []api.PlacePool{
			{ID: "pool:eu", Name: "eu", State: api.PlaceOnline, Info: &api.HubPoolInfo{Running: 2}, Profiles: []api.PlaceProfile{{ID: 2, Name: "Work"}}},
			{ID: "pool:us", Name: "us", State: api.PlaceOnline},
		}},
	}}))
	mux.HandleFunc("PATCH /v1/auth/account-profiles/2", func(w http.ResponseWriter, r *http.Request) {
		var req api.UpdateAccountProfileRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		sent <- req
		_ = json.NewEncoder(w).Encode(work)
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return api.NewClient(socket), sent
}

func TestProfilesTool(t *testing.T) {
	t.Parallel()
	c, sent := profilesAgainst(t)
	tool := profilesTool(context.Background(), c)
	run := func(args string) (string, error) { return tool.Run(json.RawMessage(args)) }

	out, err := run(`{"action":"list"}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"- Work\n  projects: web\n  accounts: claude work (only work, team); opencode/anthropic team\n  places: every computer, pool:eu; new agents go to local",
		"- Default (the profile new projects get)", "every one, on the machine's defaults",
		"- local: Desk, this computer, online, 3 running, 0 queued; in Default",
		"- machine:connect:mB: Laptop, on AgentBox Connect, offline (off); in no profile",
		"- hub h: online\n  - pool:eu: 2 running, 0 queued; in Work\n  - pool:us: online; in no profile",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}

	places := func(args string) api.UpdateProfilePlaces {
		t.Helper()
		if _, err := run(`{"action":"set_places","profile":"work",` + args + `}`); err != nil {
			t.Fatal(err)
		}
		return *(<-sent).Places
	}
	if p := places(`"allow":["us"],"default":"pool:us"`); !*p.AllComputers || !slices.Equal(*p.Allowed, []string{"pool:eu", "pool:us"}) || *p.Default != "pool:us" {
		t.Errorf("allowing a pool sent %+v", p)
	}
	// Leaving one computer out keeps the others, by name.
	if p := places(`"disallow":["Laptop"]`); *p.AllComputers || !slices.Equal(*p.Allowed, []string{"pool:eu", "local"}) || p.Default != nil {
		t.Errorf("leaving a computer out sent %+v", p)
	}
	if p := places(`"disallow":["computers"],"allow":["this computer"]`); *p.AllComputers || !slices.Equal(*p.Allowed, []string{"pool:eu", "local"}) {
		t.Errorf("only this computer sent %+v", p)
	}
	if _, err := run(`{"action":"set_places","profile":"work","allow":["mars"]}`); err == nil || !strings.Contains(err.Error(), "pool:us") {
		t.Errorf("an unknown place = %v", err)
	}
	if _, err := run(`{"action":"set_places","profile":"nope","allow":["us"]}`); err == nil || !strings.Contains(err.Error(), "Default, Work") {
		t.Errorf("an unknown profile = %v", err)
	}

	if _, err := run(`{"action":"set_accounts","profile":"Work","tool":"claude","default":"","accounts":[]}`); err != nil {
		t.Fatal(err)
	}
	if req := <-sent; *req.ClaudeAccount != "" || req.AllowedAccounts["claude"] == nil || len(req.AllowedAccounts["claude"]) != 0 || req.Places != nil {
		t.Errorf("set_accounts sent %+v", req)
	}
	if _, err := run(`{"action":"set_accounts","profile":"Work","tool":"opencode/openai","default":"mine"}`); err != nil {
		t.Fatal(err)
	}
	if req := <-sent; len(*req.OpenCodeAccounts) != 2 || (*req.OpenCodeAccounts)["anthropic"] != "team" {
		t.Errorf("an OpenCode provider's default sent %+v, which drops the others'", *req.OpenCodeAccounts)
	}
}
