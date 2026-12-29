package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connectors"
	"agentbox/internal/connectors/connectorstest"
	"agentbox/internal/hostos"
	"agentbox/internal/hubtest"
	"agentbox/internal/state"
)

// fakeStudio adds the fake stdio server as the AgentBox-wide connector
// "studio", which keeps its files in the returned folder.
func fakeStudio(t *testing.T, d testDaemon) (api.Connector, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, key := t.TempDir(), "hunter2-secret"
	c, err := d.client.SetConnector(context.Background(), "", "studio", api.SetConnectorRequest{Command: &api.SetConnectorCommand{
		Command: exe, Args: []string{connectorstest.StdioArg, dir}, Env: map[string]*string{"FAKE_KEY": &key}}})
	if err != nil {
		t.Fatal(err)
	}
	return c, dir
}

// The whole of it, through the daemon where it runs on the user's computer:
// added, off, approved, turned on for a project, used by its agent and its
// chat through their own sockets, down, up, and off again.
func TestCommandConnectorEndToEnd(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	capture := filepath.Join(root, "capture")
	if err := os.MkdirAll(capture, 0o755); err != nil {
		t.Fatal(err)
	}
	d := startTestDaemon(t, root, connectorsIncus, testConfig{env: map[string]string{"CAPTURE": capture}})
	ctx := context.Background()
	a := addTestAgent(t, d)
	if err := d.srv.serveAgentAPI(a.Instance); err != nil {
		t.Fatal(err)
	}
	if err := d.srv.serveLeadAPI("hello-stack"); err != nil {
		t.Fatal(err)
	}
	c, dir := fakeStudio(t, d)
	if c.Enabled || len(c.Agents) != 0 || c.Command == nil || c.Command.State != api.CommandStopped || c.Command.Tools != -1 {
		t.Fatalf("added = %s", mustJSON(c))
	}
	waitFor(t, "the computer to attach", d.srv.connectors.Commands.Connected)
	if c, err := d.client.CheckConnector(ctx, "studio"); err != nil || c.Status != api.ConnectorApproval {
		t.Fatalf("checked before it was approved = %s, %v", mustJSON(c), err)
	}
	inAgent, lead := api.NewClient(d.srv.agentSocketPath(a.Instance)), api.NewClient(d.srv.leadSocketPath("hello-stack"))
	relay := &connectors.Relay{HTTP: inAgent.HTTPClient(), URL: inAgent.SelfConnectorURL("studio")}
	echo := func(r *connectors.Relay) (string, error) {
		res, err := r.CallTool(ctx, "echo", json.RawMessage(`{"text":"hi"}`))
		if err == nil && res.IsError {
			return "error: " + res.Text(), nil
		}
		return res.Text(), err
	}
	if _, err := echo(relay); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Errorf("off, it answered %v", err)
	}

	shown, err := d.client.HostConnector(ctx, c.Command.ID)
	if err != nil || shown.Approved || !strings.Contains(shown.Line, connectorstest.StdioArg+" "+dir) || strings.Join(shown.Env, ",") != "FAKE_KEY" {
		t.Fatalf("shown = %+v, %v", shown, err)
	}
	if _, err := d.client.ApproveHostConnector(ctx, c.Command.ID, api.ApproveHostConnectorRequest{Fingerprint: shown.Fingerprint, Path: shown.Path}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the approval", func() bool {
		c, err = d.client.Connector(ctx, "", "studio")
		return err == nil && c.Status == api.ConnectorConnected
	})
	if c, err = d.client.CheckConnector(ctx, "studio"); err != nil || c.Command.Tools != 12 || c.Command.State != api.CommandRunning {
		t.Fatalf("checked = %s, %v", mustJSON(c), err)
	}
	if c, err = d.client.SetConnectorOverride(ctx, "hello-stack", "studio", "on"); err != nil || !c.Enabled || strings.Join(c.Agents, ",") != a.Ref() {
		t.Fatalf("turned on = %s, %v", mustJSON(c), err)
	}
	waitFor(t, "the agent's MCP configuration", func() bool {
		b, _ := os.ReadFile(filepath.Join(capture, ".claude.json"))
		return strings.Contains(string(b), `"studio"`)
	})
	leadRelay := &connectors.Relay{HTTP: lead.HTTPClient(), URL: lead.SelfConnectorURL("studio")}
	for who, r := range map[string]*connectors.Relay{"the agent": relay, "the chat": leadRelay} {
		if got, err := echo(r); err != nil || got != "hi" {
			t.Errorf("%s was answered %q, %v", who, got, err)
		}
	}
	if n := len(connectorstest.Lines(dir, "starts")); n != 1 {
		t.Errorf("%d processes", n)
	}
	// Neither sees what it runs, or the value; nor does the daemon's log.
	for _, api := range []any{ignore(inAgent.SelfConnectors(ctx)), ignore(lead.SelfConnectors(ctx)), ignore(lead.ProjectConnectors(ctx))} {
		if s := mustJSON(api); strings.Contains(s, dir) || strings.Contains(s, "hunter2") || !strings.Contains(s, "studio") {
			t.Errorf("an agent or the chat is told %s", s)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "down"), []byte("Roblox Studio isn't running"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _ = relay.CallTool(ctx, "crash", nil)
	if got, _ := echo(relay); !strings.Contains(got, "error: ") || !strings.Contains(got, "Roblox Studio isn't running") {
		t.Errorf("down, it answered %q", got)
	}
	if c, _ = d.client.Connector(ctx, "", "studio"); c.Status != api.ConnectorError || !strings.Contains(c.Error, "Roblox Studio isn't running") {
		t.Errorf("Settings has %s", mustJSON(c))
	}
	_ = os.Remove(filepath.Join(dir, "down"))
	if got, err := echo(relay); err != nil || got != "hi" {
		t.Errorf("up again, it answered %q, %v", got, err)
	}

	if _, err := d.client.SetConnectorOverride(ctx, "hello-stack", "studio", "off"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "it to stop once no project has it on", func() bool {
		return len(connectorstest.Lines(dir, "ends")) >= 2
	})
	if err := d.client.RemoveConnector(ctx, "", "studio"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "its approval to go with it", func() bool {
		b, _ := os.ReadFile(d.srv.cfg.Paths.ConnectorApprovals())
		return !strings.Contains(string(b), c.Command.ID)
	})
}

func ignore[T any](v T, _ error) T { return v }

// Only the user adds, changes, approves or turns on a connector that runs a
// command: every route of the API that could, asked for on an agent's socket,
// the chat's and the Home chat's, under their paths and the user's, leaves
// things as they were.
func TestNoAgentOrChatTouchesACommandConnector(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), connectorsIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	if err := d.srv.serveAgentAPI(a.Instance); err != nil {
		t.Fatal(err)
	}
	if err := d.srv.serveLeadAPI("hello-stack"); err != nil {
		t.Fatal(err)
	}
	if err := d.srv.serveLeadAPI(state.HomeProject); err != nil {
		t.Fatal(err)
	}
	c, dir := fakeStudio(t, d)
	waitFor(t, "the computer to attach", d.srv.connectors.Commands.Connected)
	shown, err := d.client.HostConnector(ctx, c.Command.ID)
	if err != nil {
		t.Fatal(err)
	}
	look := func() string {
		wide, err := d.srv.store.Connectors(ctx, "", "")
		if err != nil {
			t.Fatal(err)
		}
		mine, err := d.srv.store.ProjectConnectors(ctx, "hello-stack")
		if err != nil {
			t.Fatal(err)
		}
		approvals, _ := os.ReadFile(d.srv.cfg.Paths.ConnectorApprovals())
		return mustJSON([]any{wide, mine}) + string(approvals)
	}
	before := look()

	_, patterns := d.srv.apiRoutes()
	var paths []string
	for _, p := range patterns {
		_, path, _ := strings.Cut(p, " ")
		if strings.Contains(path, "connector") {
			path = strings.NewReplacer("{project}", "hello-stack", "{agent}", a.Name, "{name}", "studio", "{id}", c.Command.ID, "{run}", "r1").Replace(path)
			paths = append(paths, path, strings.Replace(path, "/v1/projects/hello-stack", "/v1/project", 1), strings.Replace(path, "/v1", "/v1/self", 1))
		}
	}
	if len(paths) < 40 {
		t.Fatalf("only %d paths of connectors: is the test looking for the right ones?", len(paths))
	}
	bodies := []string{
		mustJSON(api.SetConnectorRequest{Command: &api.SetConnectorCommand{Command: "/bin/false"}}),
		mustJSON(api.ConnectorOverrideRequest{Override: "on"}),
		mustJSON(api.ApproveHostConnectorRequest{Fingerprint: shown.Fingerprint, Path: shown.Path}),
	}
	for who, socket := range map[string]string{
		"an agent": d.srv.agentSocketPath(a.Instance), "the chat": d.srv.leadSocketPath("hello-stack"), "the Home chat": d.srv.leadSocketPath(state.HomeProject),
	} {
		client := api.NewClient(socket).HTTPClient()
		client.Timeout = 5 * time.Second
		for _, path := range paths {
			for _, method := range []string{http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete} {
				for _, body := range bodies {
					req, err := http.NewRequestWithContext(ctx, method, "http://agentbox"+path, strings.NewReader(body))
					if err != nil {
						t.Fatal(err)
					}
					resp, err := client.Do(req)
					if err != nil {
						t.Fatalf("%s: %s %s: %v", who, method, path, err)
					}
					_ = resp.Body.Close()
					if resp.StatusCode < 400 {
						t.Errorf("%s may %s %s: HTTP %d", who, method, path, resp.StatusCode)
					}
				}
			}
			// Nor may it pass for the user's computer, or see what it runs.
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://agentbox"+path, nil)
			if !strings.HasSuffix(path, "/mcp") {
				req.Header.Set("Connection", "Upgrade")
				req.Header.Set("Upgrade", "agentbox-host-connectors")
				resp, err := client.Do(req)
				if err != nil {
					t.Fatalf("%s: GET %s: %v", who, path, err)
				}
				var b bytes.Buffer
				_, _ = b.ReadFrom(resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusSwitchingProtocols || strings.Contains(b.String(), dir) {
					t.Errorf("%s: GET %s: HTTP %d %s", who, path, resp.StatusCode, b.String())
				}
			}
		}
	}
	if after := look(); after != before {
		t.Errorf("something changed:\n%s\nbefore:\n%s", after, before)
	}

	// request_connector asks the user for no such thing either: it says who can.
	inAgent := api.NewClient(d.srv.agentSocketPath(a.Instance))
	if _, err := inAgent.RequestConnector(ctx, api.ConnectorRequest{Name: "studio", Reason: "to build the map"}); err == nil || !strings.Contains(err.Error(), "only they can turn it on") {
		t.Errorf("request_connector answered %v", err)
	}
	if len(connectorstest.Lines(dir, "starts")) != 0 || look() != before {
		t.Error("an agent's request changed or started it")
	}
	// And a request already waiting, for a name that then is a command's,
	// can't be answered into turning it on.
	q := state.Question{ID: "q1", Project: a.Project, Agent: a.Name, Kind: state.QuestionConnector, Connector: "studio", ConnectorURL: "https://example.com/mcp",
		Text: "why", Status: state.QuestionEscalated, CreatedAt: time.Now()}
	if err := d.srv.store.AddQuestion(ctx, q); err != nil {
		t.Fatal(err)
	}
	if _, err := d.srv.answerConnectorFor(ctx, q, api.AnswerCredentialRequest{Connector: "studio"}); err == nil || look() != before {
		t.Errorf("answering a request turned it on (%v)", err)
	}
}

// An agent on a pool isn't given one, nor answered for it.
func TestCommandConnectorIsNotForPoolAgents(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), connectorsIncus)
	ctx := context.Background()
	addTestAgent(t, d)
	pooled := state.Agent{Project: "hello-stack", Name: "agent-02", Instance: "ab-hello-stack-agent-02", AI: "none", Branch: "agentbox/agent-02",
		Worktree: "/workspace", Status: state.AgentReady, CreatedAt: time.Now(), Placement: "pool:gke"}
	if err := d.srv.store.AddAgent(ctx, pooled); err != nil {
		t.Fatal(err)
	}
	fakeStudio(t, d)
	c, err := d.client.SetConnectorOverride(ctx, "hello-stack", "studio", "on")
	if err != nil || strings.Join(c.Agents, ",") != "hello-stack/agent-01" {
		t.Errorf("it reaches %v, %v", c.Agents, err)
	}
	if err := d.srv.serveAgentAPI(pooled.Instance); err != nil {
		t.Fatal(err)
	}
	inAgent := api.NewClient(d.srv.agentSocketPath(pooled.Instance))
	if mine, err := inAgent.SelfConnectors(ctx); err != nil || len(mine) != 0 {
		t.Errorf("the pool's agent is given %+v, %v", mine, err)
	}
	relay := &connectors.Relay{HTTP: inAgent.HTTPClient(), URL: inAgent.SelfConnectorURL("studio")}
	if _, err := relay.Tools(ctx); err == nil || !strings.Contains(err.Error(), "no connector") {
		t.Errorf("the pool's agent was answered %v", err)
	}
	if _, err := inAgent.RequestConnector(ctx, api.ConnectorRequest{Name: "studio", Reason: "please"}); err == nil {
		t.Error("the pool's agent may ask for it")
	}
}

func TestServerRefusesCommandConnectors(t *testing.T) {
	t.Parallel()
	d := startServer(t, t.TempDir(), hubtest.New(t))
	ctx := context.Background()
	_, err := d.client.SetConnector(ctx, "", "studio", api.SetConnectorRequest{Command: &api.SetConnectorCommand{Command: "/bin/true"}})
	if err == nil || !strings.Contains(err.Error(), "not available on an AgentBox server") {
		t.Errorf("a server took one: %v", err)
	}
	if _, err := d.client.HostConnector(ctx, "x"); err == nil || !strings.Contains(err.Error(), "not available on an AgentBox server") {
		t.Errorf("a server shows one: %v", err)
	}
	if found, err := d.client.Connectors(ctx, ""); err != nil || len(found) != 0 {
		t.Errorf("its connectors = %+v, %v", found, err)
	}
}

// On Windows the daemon in the WSL distro is the computer's side: the user
// approves on its socket, which the project chats' shells reach too.
func TestCommandConnectorsInWSL(t *testing.T) {
	t.Setenv(hostos.Env, hostos.Windows)
	d := startTestDaemon(t, t.TempDir(), connectorsIncus)
	ctx := context.Background()
	dir := t.TempDir()
	set := func() error {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		_, err = d.client.SetConnector(ctx, "", "studio", api.SetConnectorRequest{Command: &api.SetConnectorCommand{Command: exe, Args: []string{connectorstest.StdioArg, dir}}})
		return err
	}
	if err := set(); err == nil || !strings.Contains(err.Error(), "another daemon") {
		t.Fatalf("a daemon that isn't the installation's took one: %v", err)
	}
	hostos.SetVMOwner(true)
	t.Cleanup(func() { hostos.SetVMOwner(false) })
	if err := set(); err != nil {
		t.Fatal(err)
	}
	if d.srv.commandHost.Windows == nil {
		t.Error("its host doesn't know of Windows programs")
	}
	serving, stop := context.WithCancel(ctx)
	served := make(chan struct{})
	go func() { defer close(served); d.srv.startCommandHost(serving) }()
	t.Cleanup(func() { stop(); <-served })
	waitFor(t, "the daemon's own side to attach", d.srv.connectors.Commands.Connected)

	c, err := d.client.Connector(ctx, "", "studio")
	if err != nil {
		t.Fatal(err)
	}
	shown, err := d.client.HostConnector(ctx, c.Command.ID)
	if err != nil {
		t.Fatal(err)
	}

	// A chat's shell, by its process.
	chat := exec.Command("sleep", "60")
	chat.Env = []string{"PATH=" + os.Getenv("PATH"), api.LeadEnv + "=hello-stack/main"}
	if err := chat.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = chat.Process.Kill(); _ = chat.Wait() })
	mux, _ := d.srv.apiRoutes()
	as := func(pid int, method, path, body string) (int, string) {
		r := httptest.NewRequestWithContext(context.WithValue(ctx, peerKey{}, pid), method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	path := api.HostConnectorsPath + "/" + c.Command.ID
	approve := mustJSON(api.ApproveHostConnectorRequest{Fingerprint: shown.Fingerprint, Path: shown.Path})
	for _, call := range [][3]string{{"GET", path, ""}, {"POST", path + "/approve", approve}} {
		if code, said := as(chat.Process.Pid, call[0], call[1], call[2]); code < 400 || !strings.Contains(said, "only the user approves") {
			t.Errorf("a chat's %s %s: HTTP %d %s", call[0], call[1], code, said)
		}
	}
	for _, link := range []string{"/link", "/link/r1"} {
		if code, said := as(chat.Process.Pid, "GET", api.HostConnectorsPath+link, ""); code < 400 || !strings.Contains(said, "nothing else attaches") {
			t.Errorf("a chat attaches at %s: HTTP %d %s", link, code, said)
		}
	}
	if c, err := d.client.CheckConnector(ctx, "studio"); err != nil || c.Status != api.ConnectorApproval {
		t.Fatalf("before the user approved it: %s, %v", mustJSON(c), err)
	}
	if _, err := d.client.ApproveHostConnector(ctx, c.Command.ID, api.ApproveHostConnectorRequest{Fingerprint: shown.Fingerprint, Path: shown.Path}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the approval", func() bool {
		c, err := d.client.Connector(ctx, "", "studio")
		return err == nil && c.Status == api.ConnectorConnected
	})
	if c, err := d.client.CheckConnector(ctx, "studio"); err != nil || c.Status != api.ConnectorConnected {
		t.Errorf("a program of the distro's, approved: %s, %v", mustJSON(c), err)
	}
}

func TestCommandConnectorsOnAMac(t *testing.T) {
	t.Setenv(hostos.Env, "darwin")
	d := startTestDaemon(t, t.TempDir(), connectorsIncus)
	_, err := d.client.SetConnector(context.Background(), "", "studio", api.SetConnectorRequest{Command: &api.SetConnectorCommand{Command: "/bin/true"}})
	if err == nil || !strings.Contains(err.Error(), "isn't there yet on a Mac") {
		t.Errorf("a Mac took one: %v", err)
	}
}
