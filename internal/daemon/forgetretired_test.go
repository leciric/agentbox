package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// An agent destroyed on another computer is forgotten here, as is one the
// peer no longer has; stopped and paused ones stay listed, done.
func TestDestroyedRemoteAgentsAreForgotten(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{})
	st := d.srv.store
	if err := st.AddProject(ctx, state.Project{Name: "p", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	m := hubapi.HubEnvironment{ID: "env_2", Name: "vps"}
	for _, n := range []string{"agent-10", "agent-11", "agent-12", "agent-13"} {
		if err := st.SaveRemoteAgent(ctx, state.RemoteAgent{Project: "p", MachineID: m.ID, MachineName: m.Name, Agent: n, Status: state.RemoteWorking, UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	note := func(res api.RetireResult, asked ...string) {
		data, _ := json.Marshal(res)
		resp := &http.Response{Body: io.NopCloser(bytes.NewReader(data)), Request: httptest.NewRequest("POST", "/", nil)}
		d.srv.noteRemoteRetired(resp, "p", m, asked)
	}
	names := func() []string {
		list, err := st.RemoteAgents(ctx, "p")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range list {
			out = append(out, a.Agent+":"+a.Status)
		}
		return out
	}
	note(api.RetireResult{How: api.RetireDestroy, Retired: []api.RetiredAgent{{Name: "agent-10"}}}, "agent-10")
	note(api.RetireResult{How: api.RetireStop, Retired: []api.RetiredAgent{{Name: "agent-11"}}}, "agent-11")
	// agent-12 was left alone (skipped), agent-13 is gone from the peer.
	note(api.RetireResult{How: api.RetireDestroy, Skipped: []api.RetiredAgent{{Name: "agent-12", Reason: "working"}}}, "agent-12", "agent-13", "agent-99")
	want := []string{"agent-11:done", "agent-12:working"}
	if got := names(); !slices.Equal(got, want) {
		t.Errorf("remote agents = %q, want %q", got, want)
	}
}

func TestAskedRetire(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest("POST", "/", bytes.NewReader([]byte(`{"how":"destroy","agents":["a","b"]}`)))
	if got := askedRetire(r, "/v1/project/retire"); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("askedRetire = %q", got)
	}
	if data, _ := io.ReadAll(r.Body); len(data) == 0 {
		t.Error("the request body was used up")
	}
}
