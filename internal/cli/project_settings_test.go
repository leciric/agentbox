package cli_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"agentbox/internal/api"
)

// projectDaemon serves GET /v1/projects, and PATCH /v1/projects/{p}, which
// records the body sent and applies it to the project it answers with.
func projectDaemon(t *testing.T, p *api.Project, patches *[]map[string]any, st *api.Settings, settingPatches *[]map[string]any) {
	t.Helper()
	fakeDaemon(t, func(m *http.ServeMux) {
		m.HandleFunc("GET /v1/projects", func(w http.ResponseWriter, _ *http.Request) { reply(w, []api.Project{*p}) })
		m.HandleFunc("GET /v1/projects/{name}", func(w http.ResponseWriter, r *http.Request) {
			if !p.Is(r.PathValue("name")) {
				replyErr(w, http.StatusNotFound, "no such project")
				return
			}
			reply(w, p)
		})
		m.HandleFunc("PATCH /v1/projects/{name}", func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			*patches = append(*patches, body)
			if v, ok := body["nesting"].(bool); ok {
				p.Nesting = v
			}
			if v, ok := body["agentPRs"].(bool); ok {
				p.AgentPRs = v
			}
			if v, ok := body["maxRunning"].(float64); ok {
				p.MaxRunning = int(v)
				p.MaxRunningNow = int(v)
				if v == 0 {
					p.MaxRunningNow = 2
				}
			}
			if v, ok := body["iosForwardPorts"].([]any); ok {
				p.IOSForwardPorts = nil
				for _, x := range v {
					p.IOSForwardPorts = append(p.IOSForwardPorts, int(x.(float64)))
				}
			}
			reply(w, p)
		})
		m.HandleFunc("GET /v1/settings", func(w http.ResponseWriter, _ *http.Request) { reply(w, st) })
		m.HandleFunc("PATCH /v1/settings", func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			*settingPatches = append(*settingPatches, body)
			if v, ok := body["agentQueue"].(bool); ok {
				st.AgentQueue = v
			}
			if v, ok := body["maxRunning"].(float64); ok {
				st.MaxRunning = int(v)
			}
			reply(w, st)
		})
	})
}

func TestNestingAndAgentPRs(t *testing.T) {
	p := &api.Project{Name: "web", DisplayName: "Web", NoRemote: true}
	var patches []map[string]any
	projectDaemon(t, p, &patches, &api.Settings{}, new([]map[string]any))

	out, err := run(t, "", "nesting", "web")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Web: off")
	out, _ = run(t, "", "nesting", "Web", "on")
	mustContain(t, out, "Web: on — its agents run their own Incus")
	if len(patches) != 1 || patches[0]["nesting"] != true {
		t.Errorf("patches %v", patches)
	}
	if _, err := run(t, "", "nesting", "web", "maybe"); err == nil || !strings.Contains(err.Error(), `"maybe": use on or off`) {
		t.Errorf("bad word: %v", err)
	}
	if _, err := run(t, "", "nesting", "nope"); err == nil || !strings.Contains(err.Error(), `no project named "nope"`) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := run(t, "", "nesting"); err == nil {
		t.Error("no project accepted")
	}

	out, _ = run(t, "", "agent-prs", "web")
	mustContain(t, out, "Web: off — its agents don't push", "has no remote", "git remote add origin")
	p.NoRemote = false
	out, _ = run(t, "", "agent-prs", "web", "on")
	mustContain(t, out, "on — its agents push their branch and open a pull request")
	if strings.Contains(out, "no remote") {
		t.Errorf("remote note shown: %s", out)
	}
	if patches[len(patches)-1]["agentPRs"] != true {
		t.Errorf("patches %v", patches)
	}
	if _, err := run(t, "", "agent-prs", "nope"); err == nil || !strings.Contains(err.Error(), "no project named") {
		t.Errorf("unknown: %v", err)
	}
	if _, err := run(t, "", "agent-prs", "web", "1"); err == nil {
		t.Error("bad word accepted")
	}
}

func TestProjectIOSPorts(t *testing.T) {
	p := &api.Project{Name: "app"}
	var patches []map[string]any
	projectDaemon(t, p, &patches, &api.Settings{}, new([]map[string]any))

	out, err := run(t, "", "project", "ios-ports", "app")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "app: agents may forward no ports to the Mac")
	out, _ = run(t, "", "project", "ios-ports", "app", "8081", "5236")
	mustContain(t, out, "agents may forward 8081, 5236 to the Mac")
	out, _ = run(t, "", "project", "ios-ports", "app", "none")
	mustContain(t, out, "no ports")
	if got := patches[len(patches)-1]["iosForwardPorts"]; len(got.([]any)) != 0 {
		t.Errorf("none sent %v", got)
	}
	if _, err := run(t, "", "project", "ios-ports", "app", "http"); err == nil || !strings.Contains(err.Error(), `"http" isn't a port`) {
		t.Errorf("bad port: %v", err)
	}
	if _, err := run(t, "", "project", "ios-ports", "ghost"); err == nil || !strings.Contains(err.Error(), "no project named") {
		t.Errorf("unknown: %v", err)
	}
}

func TestMaxRunning(t *testing.T) {
	p := &api.Project{Name: "web", MaxRunningNow: 2}
	st := &api.Settings{MaxRunning: 2}
	var patches, settingPatches []map[string]any
	projectDaemon(t, p, &patches, st, &settingPatches)

	out, err := run(t, "", "max-running", "web")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "web: 2 at once (the installation's)")
	out, _ = run(t, "", "max-running", "web", "5")
	mustContain(t, out, "web: 5 at once (its own number)")
	out, _ = run(t, "", "max-running", "web", "default")
	mustContain(t, out, "(the installation's)")
	if patches[0]["maxRunning"] != float64(5) || patches[1]["maxRunning"] != float64(0) {
		t.Errorf("patches %v", patches)
	}
	if _, err := run(t, "", "max-running", "web", "lots"); err == nil || !strings.Contains(err.Error(), "or default") {
		t.Errorf("bad n: %v", err)
	}
	if _, err := run(t, "", "max-running"); err == nil || !strings.Contains(err.Error(), "name a project") {
		t.Errorf("no args: %v", err)
	}

	out, _ = run(t, "", "max-running", "--all")
	mustContain(t, out, "every project: 2 at once (off: not enforced")
	out, _ = run(t, "", "max-running", "--all", "on")
	mustContain(t, out, "(enforced)")
	out, _ = run(t, "", "max-running", "--all", "4")
	mustContain(t, out, "every project: 4 at once")
	if len(settingPatches) != 2 || settingPatches[0]["agentQueue"] != true || settingPatches[1]["maxRunning"] != float64(4) {
		t.Errorf("settings patches %v", settingPatches)
	}
	if _, err := run(t, "", "max-running", "--all", "x"); err == nil || !strings.Contains(err.Error(), "isn't a number") {
		t.Errorf("bad --all: %v", err)
	}
	if _, err := run(t, "", "max-running", "--all", "1", "2"); err == nil || !strings.Contains(err.Error(), "only the number") {
		t.Errorf("--all two args: %v", err)
	}
}
