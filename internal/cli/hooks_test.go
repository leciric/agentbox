package cli_test

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/paths"
)

// fakeHooksDaemon serves a project's hook routes on the isolated socket and
// records the last request body of each.
type fakeHooksDaemon struct {
	mu    sync.Mutex
	hooks []api.Hook
	got   map[string]json.RawMessage
}

func startFakeHooksDaemon(t *testing.T) *fakeHooksDaemon {
	t.Helper()
	p, err := paths.Default()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p.Socket()), 0o755); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", p.Socket())
	if err != nil {
		t.Fatal(err)
	}
	d := &fakeHooksDaemon{got: map[string]json.RawMessage{}}
	reply := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	body := func(r *http.Request, key string, into any) {
		var raw json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&raw)
		d.mu.Lock()
		d.got[key] = raw
		d.mu.Unlock()
		_ = json.Unmarshal(raw, into)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", func(w http.ResponseWriter, _ *http.Request) { reply(w, map[string]string{}) })
	mux.HandleFunc("GET /v1/projects/{p}/hooks", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("p") != "web" {
			http.Error(w, `{"error":"no project"}`, http.StatusNotFound)
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		reply(w, append([]api.Hook{}, d.hooks...))
	})
	mux.HandleFunc("POST /v1/projects/{p}/hooks", func(w http.ResponseWriter, r *http.Request) {
		var req api.HookRequest
		body(r, "create", &req)
		h := api.Hook{ID: "h1", Project: "web", Name: *req.Name, Event: *req.Event, Connector: *req.Connector, Tool: *req.Tool, TimeoutSeconds: 30}
		if req.Arguments != nil {
			h.Arguments = *req.Arguments
		}
		h.Required = req.Required != nil && *req.Required
		d.mu.Lock()
		d.hooks = append(d.hooks, h)
		d.mu.Unlock()
		reply(w, h)
	})
	mux.HandleFunc("PATCH /v1/projects/{p}/hooks/{id}", func(w http.ResponseWriter, r *http.Request) {
		var req api.HookRequest
		body(r, "edit "+r.PathValue("id"), &req)
		d.mu.Lock()
		defer d.mu.Unlock()
		h := &d.hooks[0]
		if req.TimeoutSeconds != nil {
			h.TimeoutSeconds = *req.TimeoutSeconds
		}
		reply(w, h)
	})
	mux.HandleFunc("DELETE /v1/projects/{p}/hooks/{id}", func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.got["delete"] = json.RawMessage(strings.Trim(`"`+r.PathValue("id")+`"`, " "))
		d.hooks = nil
		d.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/projects/{p}/hooks/{id}/test", func(w http.ResponseWriter, r *http.Request) {
		var req api.HookTestRequest
		body(r, "test", &req)
		reply(w, api.HookRun{Name: "ticket", Agent: "sample", DryRun: !req.Call, OK: req.Vars["fail"] != "1", Error: "boom", Arguments: `{"title":"x"}`, At: time.Now()})
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return d
}

func TestHooksCommands(t *testing.T) {
	isolate(t)
	d := startFakeHooksDaemon(t)

	out, err := run(t, "", "hooks", "list", "web")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "web has no hooks", "agentbox hooks create web")

	if _, err := run(t, "", "hooks", "create", "web", "ticket", "--event", "before_create", "--connector", "linear"); err == nil {
		t.Error("a hook with no tool was created")
	}
	if _, err := run(t, "", "hooks", "create", "web", "ticket", "--event", "before_create", "--connector", "linear", "--tool", "t", "--args", "{nope"); err == nil {
		t.Error("arguments that aren't JSON were sent")
	}
	out, err = run(t, `{"title":"{{title}}"}`+"\n", "hooks", "create", "web", "ticket", "--event", "before_create",
		"--connector", "linear", "--tool", "create_issue", "--args-file", "-", "--required")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Created ticket (id h1)", `{"title":"{{title}}"}`)
	var created api.HookRequest
	if err := json.Unmarshal(d.got["create"], &created); err != nil {
		t.Fatal(err)
	}
	if created.Required == nil || !*created.Required || created.When != nil || created.TimeoutSeconds != nil {
		t.Errorf("create sent %s", d.got["create"])
	}

	d.hooks[0].Runs, d.hooks[0].Failed = 3, 1
	d.hooks[0].LastRun = &api.HookRun{OK: false, Error: "boom", At: time.Now()}
	out, err = run(t, "", "hooks", "list", "web")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "NAME", "ticket", "before_create", "linear/create_issue", "yes", "30s", "failed")
	out, err = run(t, "", "hooks", "list", "web", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var listed []api.Hook
	if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed) != 1 || listed[0].Runs != 3 {
		t.Errorf("--json gave %q (%v)", out, err)
	}
	out, err = run(t, "", "hooks", "show", "web", "h1")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "ticket (id h1)", "linear's create_issue", "boom")
	if _, err := run(t, "", "hooks", "show", "web", "nope"); err == nil {
		t.Error("showed a hook that isn't there")
	}

	out, err = run(t, "", "hooks", "edit", "web", "ticket", "--timeout", "60")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Changed", "timeout 60s")
	if got := string(d.got["edit ticket"]); got != `{"timeoutSeconds":60}` {
		t.Errorf("edit sent %s, want only the timeout", got)
	}

	out, err = run(t, "", "hooks", "test", "web", "ticket", "--agent", "agent-1", "--before", `a={"id":1}`, "--var", "card=7")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Dry run for sample")
	var tr api.HookTestRequest
	_ = json.Unmarshal(d.got["test"], &tr)
	if tr.Agent != "agent-1" || tr.Before["a"] != `{"id":1}` || tr.Vars["card"] != "7" || tr.Call {
		t.Errorf("test sent %s", d.got["test"])
	}
	out, err = run(t, "", "hooks", "test", "web", "ticket", "--call")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Called for sample")
	for _, extra := range [][]string{nil, {"--json"}} {
		out, err = run(t, "", append([]string{"hooks", "test", "web", "ticket", "--call", "--var", "fail=1"}, extra...)...)
		if err == nil {
			t.Errorf("a failed test exited 0 (%v)", extra)
		}
		mustContain(t, out, "sample")
	}
	if _, err := run(t, "", "hooks", "create", "web", "big", "--event", "before_create", "--connector", "c", "--tool", "t",
		"--args-file", "-"); err == nil {
		t.Error("empty arguments were accepted")
	}
	huge := "{}" + strings.Repeat(" ", 1<<20) + "junk"
	out, err = run(t, huge, "hooks", "create", "web", "big", "--event", "before_create", "--connector", "c", "--tool", "t", "--args-file", "-")
	if err == nil || !strings.Contains(out+err.Error(), "over") {
		t.Errorf("oversized stdin was accepted: %v", err)
	}
	if _, err := run(t, "", "hooks", "test", "web", "ticket", "--before", "novalue"); err == nil {
		t.Error("a --before with no = was accepted")
	}

	out, err = run(t, "", "hooks", "delete", "web", "ticket")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Deleted ticket")
}
