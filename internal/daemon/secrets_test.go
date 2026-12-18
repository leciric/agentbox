package daemon

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// runningAgent01 is `incus list` with agent-01's machine running.
const runningAgent01 = `[{"name":"ab-hello-stack-agent-01","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}}]`

// recordingIncus is fakeIncus plus the files AgentBox writes into agents, kept
// under $INCUS_FILES so a test can read what really arrived in a machine.
// incus.WriteFile runs `incus exec <instance> -T -- sh -c <script> sh <path>
// <uid:gid> <mode>` with the content on stdin.
const recordingIncus = `case "$1" in
  list) cat "$INCUS_INSTANCES_FILE" ;;
  query)
    case "$2" in
      */agentbox-base/snapshots) echo '["/1.0/instances/agentbox-base/snapshots/ready"]' ;;
      */snapshots) echo '[]' ;;
      *) echo '{"config": {}, "devices": {}}' ;;
    esac ;;
  exec)
    if [ "$5" = "sh" ] && [ "$6" = "-c" ] && [ $# -eq 11 ]; then
      dest="$INCUS_FILES/$2$9"
      mkdir -p "$(dirname "$dest")"
      cat > "$dest"
      chmod "${11}" "$dest"
    fi ;;
  delete) echo "$*" >> "$INCUS_LOG" ;;
esac
exit 0
`

// secretsDaemon starts a daemon with a project, one ready agent whose machine
// is running, and a place where files written into that machine land.
func secretsDaemon(t *testing.T) (testDaemon, string) {
	t.Helper()
	root := t.TempDir()
	files := filepath.Join(root, "files")
	d := startTestDaemon(t, root, recordingIncus, testConfig{
		env:       map[string]string{"INCUS_FILES": files},
		instances: runningAgent01,
	})
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	a := state.Agent{Project: "hello-stack", Name: "agent-01", Instance: "ab-hello-stack-agent-01", AI: "none",
		Branch: "agentbox/agent-01", Worktree: filepath.Join(root, "worktree"), Status: state.AgentReady, CreatedAt: time.Now()}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	return d, files
}

func agentFile(t *testing.T, files, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(files, "ab-hello-stack-agent-01", path))
	if err != nil {
		t.Fatalf("%s was not written into the agent: %v", path, err)
	}
	return string(content)
}

// TestSecretsAPI walks the API the app and the command line both use: a
// project's secrets, an agent's own, what a list says, and what a list must
// never say.
func TestSecretsAPI(t *testing.T) {
	t.Parallel()
	d, files := secretsDaemon(t)
	ctx := context.Background()

	if secrets, err := d.client.Secrets(ctx, "hello-stack"); err != nil || len(secrets) != 0 {
		t.Fatalf("Secrets() on a fresh project = %+v, %v; want none", secrets, err)
	}

	stored, err := d.client.SetSecret(ctx, "hello-stack", "OPENAI_API_KEY", "sk-project-value")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Name != "OPENAI_API_KEY" || stored.Scope != "project" || stored.Project != "hello-stack" {
		t.Errorf("SetSecret() = %+v", stored)
	}
	if stored.UpdatedAt.IsZero() {
		t.Error("SetSecret() reported no update time")
	}
	// Where it is delivered, which is what the interface shows next to it.
	if len(stored.Agents) != 1 || stored.Agents[0] != "hello-stack/agent-01" {
		t.Errorf("SetSecret().Agents = %v; want the project's one agent", stored.Agents)
	}

	// It reached the agent, and nothing else did.
	file := agentFile(t, files, "/home/dev/.config/agentbox/secrets.env")
	// As a stand-in: a key AgentBox knows the host of is added to the
	// agent's requests from outside, and its value stays out.
	if !strings.Contains(file, "export OPENAI_API_KEY=agentbox-proxied") || strings.Contains(file, "sk-project-value") {
		t.Errorf("the secret didn't reach the running agent as a stand-in:\n%s", file)
	}

	// The list carries names, scopes and times — and no value, in any field.
	secrets, err := d.client.Secrets(ctx, "hello-stack")
	if err != nil || len(secrets) != 1 {
		t.Fatalf("Secrets() = %+v, %v", secrets, err)
	}
	if body := rawBody(t, d, "GET", "/v1/projects/hello-stack/secrets"); strings.Contains(body, "sk-project-value") {
		t.Errorf("a value came back in a GET response:\n%s", body)
	}

	// An agent's own secret, and the agent's list showing both scopes.
	own, err := d.client.SetSecret(ctx, "hello-stack/agent-01", "STRIPE_SECRET_KEY", "sk-agent-value")
	if err != nil {
		t.Fatal(err)
	}
	if own.Scope != "agent" || own.Agent != "agent-01" {
		t.Errorf("SetSecret() for one agent = %+v", own)
	}
	mine, err := d.client.Secrets(ctx, "hello-stack/agent-01")
	if err != nil || len(mine) != 2 {
		t.Fatalf("Secrets(agent) = %+v, %v; want its project's and its own", mine, err)
	}
	scopes := map[string]string{}
	for _, s := range mine {
		scopes[s.Name] = s.Scope
	}
	if scopes["OPENAI_API_KEY"] != "project" || scopes["STRIPE_SECRET_KEY"] != "agent" {
		t.Errorf("an agent's list doesn't say where each secret comes from: %+v", scopes)
	}
	// A project's list is still only the project's own.
	if secrets, _ := d.client.Secrets(ctx, "hello-stack"); len(secrets) != 1 {
		t.Errorf("the project's list picked up an agent's own secret: %+v", secrets)
	}
	file = agentFile(t, files, "/home/dev/.config/agentbox/secrets.env")
	if !strings.Contains(file, "export STRIPE_SECRET_KEY=agentbox-proxied") || !strings.Contains(file, "OPENAI_API_KEY") {
		t.Errorf("the agent should hold both secrets:\n%s", file)
	}

	// Removing takes it out of the agent, leaving the other.
	if err := d.client.RemoveSecret(ctx, "hello-stack", "OPENAI_API_KEY"); err != nil {
		t.Fatal(err)
	}
	file = agentFile(t, files, "/home/dev/.config/agentbox/secrets.env")
	if strings.Contains(file, "OPENAI_API_KEY") {
		t.Errorf("a removed project secret is still in the agent:\n%s", file)
	}
	if !strings.Contains(file, "STRIPE_SECRET_KEY") {
		t.Errorf("removing the project's secret took the agent's own:\n%s", file)
	}
	if err := d.client.RemoveSecret(ctx, "hello-stack", "OPENAI_API_KEY"); !api.IsNotFound(err) {
		t.Errorf("removing it twice = %v, want a 404", err)
	}
}

// TestSecretNamesAreChecked keeps the API from storing what no agent could
// read, and from replacing what AgentBox writes itself.
func TestSecretNamesAreChecked(t *testing.T) {
	t.Parallel()
	d, _ := secretsDaemon(t)
	ctx := context.Background()
	for _, bad := range []string{"lower_case", "1DIGIT", "HAS-HYPHEN", "CLAUDE_CODE_OAUTH_TOKEN", "GH_TOKEN"} {
		if _, err := d.client.SetSecret(ctx, "hello-stack", bad, "value"); err == nil {
			t.Errorf("SetSecret(%q) was accepted", bad)
		}
	}
	if _, err := d.client.SetSecret(ctx, "hello-stack", "EMPTY", ""); err == nil {
		t.Error("an empty value was accepted")
	}
	// A project that doesn't exist is a 404, not a stored secret.
	if _, err := d.client.SetSecret(ctx, "nope", "KEY", "value"); !api.IsNotFound(err) {
		t.Errorf("SetSecret() for an unknown project = %v, want a 404", err)
	}
	if secrets, _ := d.client.Secrets(ctx, "hello-stack"); len(secrets) != 0 {
		t.Errorf("a refused secret was stored: %+v", secrets)
	}
}

// TestProjectSecretsReachAgentsMadeLater is the other half of delivery: the
// file is written when an agent is created, so a secret set before it existed
// is already there.
func TestProjectSecretsReachAgentsMadeLater(t *testing.T) {
	t.Parallel()
	d, files := secretsDaemon(t)
	ctx := context.Background()
	if _, err := d.client.SetSecret(ctx, "hello-stack", "SHARED_KEY", "shared-value"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.SetSecretDelivery(ctx, "hello-stack", "SHARED_KEY", api.SecretDelivery{Env: true}); err != nil {
		t.Fatal(err)
	}
	// agent-01 is the one the harness made; a second agent stands in for "made
	// later", built by the daemon's own create path.
	d.setInstances(t, `[{"name":"ab-hello-stack-agent-01","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}},`+
		`{"name":"ab-hello-stack-agent-02","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.6"}]}}}}]`)
	job, err := d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", Name: "agent-02", AI: "none"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "agent-02 to be created", func() bool {
		j, err := d.client.Job(ctx, job.ID)
		return err == nil && j.Done()
	})
	if j, _ := d.client.Job(ctx, job.ID); j.Status != api.JobSucceeded {
		t.Fatalf("creating agent-02 = %s: %s", j.Status, j.Error)
	}

	content, err := os.ReadFile(filepath.Join(files, "ab-hello-stack-agent-02", "home/dev/.config/agentbox/secrets.env"))
	if err != nil {
		t.Fatalf("a new agent got no secrets file: %v", err)
	}
	if !strings.Contains(string(content), "export SHARED_KEY='shared-value'") {
		t.Errorf("an agent made after the secret was set didn't get it:\n%s", content)
	}
	// And the secret now says it is in both.
	secrets, err := d.client.Secrets(ctx, "hello-stack")
	if err != nil || len(secrets) != 1 || len(secrets[0].Agents) != 2 {
		t.Errorf("Secrets() = %+v, %v; want it delivered to both agents", secrets, err)
	}
}

// TestLeadSecretsAreNamesOnly checks what a project's chat can see: the names
// of its agents' secrets, and no route to a value.
func TestLeadSecretsAreNamesOnly(t *testing.T) {
	t.Parallel()
	d, _ := secretsDaemon(t)
	ctx := context.Background()
	if _, err := d.client.SetSecret(ctx, "hello-stack", "OPENAI_API_KEY", "sk-project-value"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.SetSecret(ctx, "hello-stack/agent-01", "STRIPE_SECRET_KEY", "sk-agent-value"); err != nil {
		t.Fatal(err)
	}

	lead := api.NewClient(d.srv.leadSocketPath("hello-stack"))
	secrets, err := lead.ProjectSecretNames(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(secrets) != 2 {
		t.Fatalf("ProjectSecretNames() = %+v; want both", secrets)
	}
	names := map[string]string{}
	for _, s := range secrets {
		names[s.Name] = s.Scope
	}
	if names["OPENAI_API_KEY"] != "project" || names["STRIPE_SECRET_KEY"] != "agent" {
		t.Errorf("the chat can't tell the scopes apart: %+v", names)
	}
	// There is no value in the answer, and no way for it to ask for one.
	if body := rawBody(t, d, "GET", "/v1/projects/hello-stack/secrets"); strings.Contains(body, "sk-") {
		t.Errorf("a value came back:\n%s", body)
	}
	if _, err := lead.SetSecret(ctx, "hello-stack", "NEW_KEY", "value"); err == nil {
		t.Error("a project's chat could store a secret through its own socket")
	}
}

// TestSecretsForTheLeadAreRefused: the project's chat runs on this machine, not
// in an agent, so a secret for it would land in the user's own environment.
func TestSecretsForTheLeadAreRefused(t *testing.T) {
	t.Parallel()
	d, _ := secretsDaemon(t)
	ctx := context.Background()
	// Give the project a lead, the way the chat does.
	if _, err := d.client.ProjectChat(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.SetSecret(ctx, "hello-stack/"+state.LeadName, "KEY", "value"); err == nil {
		t.Error("a secret for the project's chat was accepted")
	}
}

// rawBody reads a response body as it goes over the socket, so a test can
// check what is *not* in it, whatever the Go types say.
func rawBody(t *testing.T, d testDaemon, method, path string) string {
	t.Helper()
	req, err := http.NewRequest(method, "http://agentbox"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := d.client.HTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// TestSecretDelivery walks a secret's delivery through the API: delivered to
// no agent until it is told how, in the environment only when opted in, and
// mapped to a host, which the secret proxy then adds it to requests for.
func TestSecretDelivery(t *testing.T) {
	t.Parallel()
	d, files := secretsDaemon(t)
	ctx := context.Background()
	path := "/home/dev/.config/agentbox/secrets.env"

	stored, err := d.client.SetSecret(ctx, "hello-stack", "SERVICE_TOKEN", "tok-value")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Delivery != (api.SecretDelivery{}) {
		t.Errorf("a new secret of an unknown name starts as %+v", stored.Delivery)
	}
	if file := agentFile(t, files, path); strings.Contains(file, "SERVICE_TOKEN") {
		t.Errorf("a secret delivered neither way reached the agent:\n%s", file)
	}

	stored, err = d.client.SetSecretDelivery(ctx, "hello-stack", "SERVICE_TOKEN", api.SecretDelivery{Env: true})
	if err != nil || !stored.Delivery.Env {
		t.Fatalf("SetSecretDelivery(env) = %+v, %v", stored, err)
	}
	if file := agentFile(t, files, path); !strings.Contains(file, "export SERVICE_TOKEN='tok-value'") {
		t.Errorf("an opted-in secret isn't in the environment:\n%s", file)
	}

	stored, err = d.client.SetSecretDelivery(ctx, "hello-stack", "SERVICE_TOKEN", api.SecretDelivery{Host: "API.Service.example", Header: "Authorization", Prefix: "Token "})
	if err != nil {
		t.Fatal(err)
	}
	if stored.Delivery.Host != "api.service.example" || stored.Delivery.Env {
		t.Errorf("SetSecretDelivery(host) = %+v", stored.Delivery)
	}
	if file := agentFile(t, files, path); strings.Contains(file, "tok-value") || !strings.Contains(file, "export SERVICE_TOKEN=agentbox-proxied") {
		t.Errorf("a mapped secret's value is in the machine:\n%s", file)
	}
	// The proxy's CA is trusted inside, and the rule is what it injects.
	if ca := agentFile(t, files, "/usr/local/share/ca-certificates/agentbox-secret-proxy.crt.new"); !strings.Contains(ca, "BEGIN CERTIFICATE") {
		t.Errorf("the proxy's CA wasn't written into the agent:\n%s", ca)
	}
	a, err := d.srv.store.Agent(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := d.srv.secretProxyRules(a.Instance)(ctx)
	if err != nil || len(rules) != 1 || rules[0].Host != "api.service.example" || rules[0].Header != "Authorization" || rules[0].Value != "Token tok-value" {
		t.Errorf("the proxy's rules = %+v, %v", rules, err)
	}
	if body := rawBody(t, d, "GET", "/v1/projects/hello-stack/secrets"); strings.Contains(body, "tok-value") {
		t.Errorf("a value came back in a GET response:\n%s", body)
	}

	if _, err := d.client.SetSecretDelivery(ctx, "hello-stack", "SERVICE_TOKEN", api.SecretDelivery{Host: "api.service.example:8443", Header: "Authorization"}); err == nil {
		t.Error("a host with a port was taken")
	}
}

// TestGlobalSecretPrecedence walks a global secret through every level of
// override on a running agent: what its file holds after each change (agent >
// project > global), what each list marks overridden, and removing each
// override giving the global back.
func TestGlobalSecretPrecedence(t *testing.T) {
	t.Parallel()
	d, files := secretsDaemon(t)
	ctx := context.Background()
	const path = "/home/dev/.config/agentbox/secrets.env"
	// Only a secret delivered in the environment has its value in the file.
	setEnv := func(ctx context.Context, target, name, value string) (api.Secret, error) {
		sec, err := d.client.SetSecret(ctx, target, name, value)
		if err != nil {
			return sec, err
		}
		return d.client.SetSecretDelivery(ctx, target, name, api.SecretDelivery{Env: true})
	}
	holds := func(value string) {
		t.Helper()
		file := agentFile(t, files, path)
		if want := "export API_KEY='" + value + "'"; !strings.Contains(file, want) {
			t.Errorf("the running agent's file should hold %s:\n%s", want, file)
		}
	}
	find := func(list []api.Secret, scope string) (api.Secret, bool) {
		for _, s := range list {
			if s.Name == "API_KEY" && s.Scope == scope {
				return s, true
			}
		}
		return api.Secret{}, false
	}
	// overridden checks the global's row in the project's and the agent's
	// lists, and who the global list says overrides it.
	overridden := func(inProject, inAgent bool, by ...string) {
		t.Helper()
		for target, want := range map[string]bool{"hello-stack": inProject, "hello-stack/agent-01": inAgent} {
			list, err := d.client.Secrets(ctx, target)
			if err != nil {
				t.Fatal(err)
			}
			g, ok := find(list, "global")
			if !ok || g.Overridden != want {
				t.Errorf("%s's list: global API_KEY = %+v (listed %v); want overridden=%v", target, g, ok, want)
			}
		}
		global, err := d.client.Secrets(ctx, api.GlobalSecrets)
		if err != nil || len(global) != 1 {
			t.Fatalf("Secrets(global) = %+v, %v", global, err)
		}
		if strings.Join(global[0].OverriddenBy, ",") != strings.Join(by, ",") {
			t.Errorf("global OverriddenBy = %v, want %v", global[0].OverriddenBy, by)
		}
		if reaches := len(global[0].Agents) == 1; reaches == (inProject || inAgent) {
			t.Errorf("global Agents = %v with overridden project=%v agent=%v", global[0].Agents, inProject, inAgent)
		}
	}

	g, err := setEnv(ctx, api.GlobalSecrets, "API_KEY", "from-global")
	if err != nil {
		t.Fatal(err)
	}
	if g.Scope != "global" || g.Project != "" || len(g.Agents) != 1 || g.Agents[0] != "hello-stack/agent-01" {
		t.Errorf("SetSecret(global) = %+v; want global scope, delivered to the running agent", g)
	}
	holds("from-global")
	overridden(false, false)

	// Project over global.
	if _, err := setEnv(ctx, "hello-stack", "API_KEY", "from-project"); err != nil {
		t.Fatal(err)
	}
	holds("from-project")
	overridden(true, true, "hello-stack")

	// Agent over project over global.
	if _, err := setEnv(ctx, "hello-stack/agent-01", "API_KEY", "from-agent"); err != nil {
		t.Fatal(err)
	}
	holds("from-agent")
	overridden(true, true, "hello-stack", "hello-stack/agent-01")
	// Changing the global live doesn't climb over the overrides.
	if _, err := setEnv(ctx, api.GlobalSecrets, "API_KEY", "from-global-2"); err != nil {
		t.Fatal(err)
	}
	holds("from-agent")

	// Removing the agent's own falls back to the project's...
	if err := d.client.RemoveSecret(ctx, "hello-stack/agent-01", "API_KEY"); err != nil {
		t.Fatal(err)
	}
	holds("from-project")
	overridden(true, true, "hello-stack")
	// ...and removing the project's to the global.
	if err := d.client.RemoveSecret(ctx, "hello-stack", "API_KEY"); err != nil {
		t.Fatal(err)
	}
	holds("from-global-2")
	overridden(false, false)

	// An agent's own straight over the global: only the agent's list and the
	// global's say so, and removing it gives the global back.
	if _, err := setEnv(ctx, "hello-stack/agent-01", "API_KEY", "from-agent"); err != nil {
		t.Fatal(err)
	}
	holds("from-agent")
	overridden(false, true, "hello-stack/agent-01")
	if err := d.client.RemoveSecret(ctx, "hello-stack/agent-01", "API_KEY"); err != nil {
		t.Fatal(err)
	}
	holds("from-global-2")

	// Lists never carry a value, the global one included.
	if body := rawBody(t, d, "GET", "/v1/secrets"); strings.Contains(body, "from-global") {
		t.Errorf("a value came back in a GET response:\n%s", body)
	}
	managed := true
	if _, err := d.client.SetSecretWith(ctx, api.GlobalSecrets, "API_KEY", api.SetSecretRequest{Value: "x", LeadManaged: &managed}); err == nil {
		t.Error("a global secret was made lead-managed")
	}

	// Removing the global takes it out of the agent.
	if err := d.client.RemoveSecret(ctx, api.GlobalSecrets, "API_KEY"); err != nil {
		t.Fatal(err)
	}
	if file := agentFile(t, files, path); strings.Contains(file, "API_KEY") {
		t.Errorf("a removed global secret is still in the agent:\n%s", file)
	}
}

// TestLeadSecretsListGlobalNames: a project's chat sees the global secrets'
// names too, marked global, marked overridden where the project has its own,
// and nothing of other projects.
func TestLeadSecretsListGlobalNames(t *testing.T) {
	t.Parallel()
	d, _ := secretsDaemon(t)
	ctx := context.Background()
	for _, set := range []struct{ target, name, value string }{
		{api.GlobalSecrets, "NPM_TOKEN", "npm-global-value"},
		{api.GlobalSecrets, "OPENAI_API_KEY", "sk-global-value"},
		{"hello-stack", "OPENAI_API_KEY", "sk-project-value"},
	} {
		if _, err := d.client.SetSecret(ctx, set.target, set.name, set.value); err != nil {
			t.Fatal(err)
		}
	}
	// Another project overriding a global must not show up in this one's lists.
	if err := d.srv.store.SetSecret(ctx, state.Secret{Project: "elsewhere", Name: "NPM_TOKEN", Value: []byte("x"), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	lead := api.NewClient(d.srv.leadSocketPath("hello-stack"))
	secrets, err := lead.ProjectSecretNames(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]api.Secret{}
	for _, s := range secrets {
		got[s.Scope+" "+s.Name] = s
	}
	if len(secrets) != 3 {
		t.Fatalf("ProjectSecretNames() = %+v; want the project's one and both globals", secrets)
	}
	if g, ok := got["global NPM_TOKEN"]; !ok || g.Overridden || len(g.OverriddenBy) != 0 || len(g.Agents) != 1 {
		t.Errorf("global NPM_TOKEN = %+v; want not overridden here, other projects not named, this project's agent", g)
	}
	if g, ok := got["global OPENAI_API_KEY"]; !ok || !g.Overridden {
		t.Errorf("global OPENAI_API_KEY = %+v; want overridden by the project's own", g)
	}
	if body := rawBody(t, d, "GET", "/v1/projects/hello-stack/secrets"); strings.Contains(body, "elsewhere") || strings.Contains(body, "-value") {
		t.Errorf("a project's list carried another project's name or a value:\n%s", body)
	}
}
