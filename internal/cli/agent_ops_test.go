package cli_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"agentbox/internal/api"
)

func TestDestroyMergeDiffPath(t *testing.T) {
	var merges []api.MergeAgentRequest
	var queries []string
	merge := api.MergeAgentResult{Branch: "agentbox/a", Into: "main", Commit: "0123456789abcdef0123"}
	fakeDaemon(t, func(m *http.ServeMux) {
		m.HandleFunc("GET /v1/agents/{p}/{a}", func(w http.ResponseWriter, r *http.Request) {
			if r.PathValue("a") == "ghost" {
				replyErr(w, http.StatusNotFound, "no such agent")
				return
			}
			reply(w, api.Agent{Ref: r.PathValue("p") + "/" + r.PathValue("a"), Branch: "agentbox/a", Worktree: "/wt/a"})
		})
		m.HandleFunc("DELETE /v1/agents/{p}/{a}", func(w http.ResponseWriter, r *http.Request) {
			queries = append(queries, r.URL.RawQuery)
			w.WriteHeader(http.StatusNoContent)
		})
		m.HandleFunc("POST /v1/agents/{p}/{a}/merge", func(w http.ResponseWriter, r *http.Request) {
			var req api.MergeAgentRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			merges = append(merges, req)
			reply(w, merge)
		})
		m.HandleFunc("GET /v1/agents/{p}/{a}/diff", func(w http.ResponseWriter, r *http.Request) {
			queries = append(queries, "diff "+r.URL.RawQuery)
			reply(w, "diff --git a b\n")
		})
	})

	out, err := run(t, "", "destroy", "p/a")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Destroyed p/a (branch agentbox/a unless it was merged or pushed, its media kept)")
	out, _ = run(t, "", "destroy", "p/a", "--force", "--delete-branch", "--delete-media")
	if strings.TrimSpace(out) != "Destroyed p/a" {
		t.Errorf("out %q", out)
	}
	out, _ = run(t, "", "destroy", "p/a", "--delete-branch")
	mustContain(t, out, "(its media kept)")
	if queries[1] != "deleteBranch=true&deleteMedia=true&force=true" {
		t.Errorf("queries %v", queries)
	}
	if _, err := run(t, "", "destroy", "p/ghost"); err == nil {
		t.Error("ghost destroyed")
	}
	if _, err := run(t, "", "destroy", "noslash"); err == nil {
		t.Error("bad ref accepted")
	}

	out, _ = run(t, "", "merge", "p/a", "-m", "land it")
	mustContain(t, out, "Merged agentbox/a into main (merge commit 0123456789ab)")
	merge.FastForward = true
	out, _ = run(t, "", "merge", "p/a")
	mustContain(t, out, "(fast-forward to 0123456789ab)")
	merge.UpToDate = true
	out, _ = run(t, "", "merge", "p/a")
	mustContain(t, out, "agentbox/a is already in main: nothing to merge")
	if merges[0].Message != "land it" || merges[1].Message != "" {
		t.Errorf("merges %+v", merges)
	}

	out, _ = run(t, "", "diff", "p/a", "--stat")
	mustContain(t, out, "diff --git")
	if queries[len(queries)-1] != "diff stat=true" {
		t.Errorf("queries %v", queries)
	}
	out, _ = run(t, "", "path", "p/a")
	if strings.TrimSpace(out) != "/wt/a" {
		t.Errorf("path %q", out)
	}
}

func TestStopAll(t *testing.T) {
	var result api.StopAgentsResult
	fakeDaemon(t, func(m *http.ServeMux) {
		m.HandleFunc("POST /v1/agents/stop", func(w http.ResponseWriter, _ *http.Request) { reply(w, api.Job{ID: "j1"}) })
		m.HandleFunc("GET /v1/jobs/j1/log", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("log\n")) })
		m.HandleFunc("GET /v1/jobs/j1", func(w http.ResponseWriter, _ *http.Request) {
			raw, _ := json.Marshal(result)
			reply(w, api.Job{ID: "j1", Status: api.JobSucceeded, Result: raw})
		})
	})
	out, err := run(t, "", "stop", "--all")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "No agent was running.")

	result = api.StopAgentsResult{Stopped: []api.StoppedAgent{{Ref: "p/a"}, {Ref: "p/b"}}, FreedMemory: 3 << 30, FreedCPU: 250}
	out, err = run(t, "", "stop", "--all")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Stopped 2, freeing", "2.5 cores")

	result.Failed = []api.StopAgentFailure{{Ref: "p/c", Error: "busy"}}
	out, err = run(t, "", "stop", "--all")
	if err == nil || err.Error() != "exit status 1" {
		t.Errorf("failed stop: %v", err)
	}
	mustContain(t, out, "Couldn't stop p/c: busy")
}
