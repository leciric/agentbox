package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/credentials"
	"agentbox/internal/redact"
	"agentbox/internal/secretproxy"
	"agentbox/internal/state"
)

const secretsEnv = "/home/dev/.config/agentbox/secrets.env"

// sharingDaemon is secretsDaemon with a second project, web, and an agent of
// it whose machine runs too: hello-stack is the one whose lead asks.
type sharingDaemon struct {
	testDaemon
	files string
	lead  *api.Client // hello-stack's lead's socket
	other *api.Client // web's
	user  *approvals
}

func newSharingDaemon(t *testing.T) sharingDaemon {
	t.Helper()
	root := t.TempDir()
	files := filepath.Join(root, "files")
	d := startTestDaemon(t, root, recordingIncus, testConfig{
		env: map[string]string{"INCUS_FILES": files},
		instances: `[{"name":"ab-hello-stack-agent-01","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}},` +
			`{"name":"ab-web-agent-01","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.6"}]}}}}]`,
	})
	ctx := context.Background()
	for _, name := range []string{"hello-stack", "web"} {
		if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack"), Name: name}); err != nil {
			t.Fatal(err)
		}
		if err := d.srv.store.AddAgent(ctx, state.Agent{Project: name, Name: "agent-01", Instance: "ab-" + name + "-agent-01", AI: "none",
			Branch: "agentbox/agent-01", Worktree: filepath.Join(root, "worktree-"+name), Status: state.AgentReady, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := d.srv.serveLeadAPI(name); err != nil {
			t.Fatal(err)
		}
	}
	user := &approvals{}
	d.srv.approve = user.approve
	return sharingDaemon{testDaemon: d, files: files, user: user,
		lead: api.NewClient(d.srv.leadSocketPath("hello-stack")), other: api.NewClient(d.srv.leadSocketPath("web"))}
}

func (d sharingDaemon) set(t *testing.T, target, name, value string, delivery api.SecretDelivery) {
	t.Helper()
	if _, err := d.client.SetSecret(context.Background(), target, name, value); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.SetSecretDelivery(context.Background(), target, name, delivery); err != nil {
		t.Fatal(err)
	}
}

// envOf is project's agent's secrets file; rulesOf, what the proxy adds to
// its requests.
func (d sharingDaemon) envOf(t *testing.T, project string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(d.files, "ab-"+project+"-agent-01", secretsEnv))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func (d sharingDaemon) rulesOf(t *testing.T, project string) []secretproxy.Rule {
	t.Helper()
	rules, err := d.srv.secretProxyRules("ab-" + project + "-agent-01")(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func secretIn(list []api.Secret, name, scope string) *api.Secret {
	for i := range list {
		if list[i].Name == name && list[i].Scope == scope {
			return &list[i]
		}
	}
	return nil
}

// TestSharedSecretIsALiveLink: the user shares a secret with no card, and the
// other project's running agent follows it — value, delivery — until the
// share stops or the secret is removed.
func TestSharedSecretIsALiveLink(t *testing.T) {
	t.Parallel()
	d := newSharingDaemon(t)
	ctx := context.Background()
	d.set(t, "web", "MAPS_KEY", "maps-value-one", api.SecretDelivery{Env: true})

	shared, err := d.client.ShareSecret(ctx, "web", "MAPS_KEY", "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(shared.SharedWith, ",") != "hello-stack" {
		t.Errorf("the source lists it shared with %v", shared.SharedWith)
	}
	if env := d.envOf(t, "hello-stack"); !strings.Contains(env, "MAPS_KEY='maps-value-one'") {
		t.Errorf("the target's agent didn't get it:\n%s", env)
	}
	list, err := d.client.Secrets(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	if s := secretIn(list, "MAPS_KEY", "shared"); s == nil || s.SharedFrom != "web" || s.Project != "hello-stack" || !s.Delivery.Env || strings.Join(s.Agents, ",") != "hello-stack/agent-01" {
		t.Errorf("the target lists it as %+v", s)
	}

	// A new value, then a new delivery, in the source.
	if _, err := d.client.SetSecret(ctx, "web", "MAPS_KEY", "maps-value-two"); err != nil {
		t.Fatal(err)
	}
	if env := d.envOf(t, "hello-stack"); !strings.Contains(env, "maps-value-two") || strings.Contains(env, "maps-value-one") {
		t.Errorf("the target's agent doesn't have the new value:\n%s", env)
	}
	if _, err := d.client.SetSecretDelivery(ctx, "web", "MAPS_KEY", api.SecretDelivery{Host: "maps.example.com", Header: "X-Key"}); err != nil {
		t.Fatal(err)
	}
	if env := d.envOf(t, "hello-stack"); strings.Contains(env, "maps-value") || !strings.Contains(env, "MAPS_KEY=agentbox-proxied") {
		t.Errorf("the target's agent doesn't have the new delivery:\n%s", env)
	}
	if rules := d.rulesOf(t, "hello-stack"); len(rules) != 1 || rules[0].Host != "maps.example.com" || rules[0].Value != "maps-value-two" {
		t.Errorf("the proxy adds %d headers for the target's agent", len(rules))
	}
	// What both agents hold is masked wherever their words are stored.
	if got := redact.Mask("it is maps-value-two"); strings.Contains(got, "maps-value-two") {
		t.Errorf("a shared value isn't masked: %q", got)
	}
	// The user's changes to it are the source's alone.
	if _, err := d.client.SetSecretDelivery(ctx, "hello-stack", "MAPS_KEY", api.SecretDelivery{Env: true}); err == nil {
		t.Error("the target changed a shared secret's delivery")
	}

	if err := d.client.UnshareSecret(ctx, "web", "MAPS_KEY", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if env, rules := d.envOf(t, "hello-stack"), d.rulesOf(t, "hello-stack"); strings.Contains(env, "MAPS_KEY") || len(rules) != 0 {
		t.Errorf("after unsharing the target has %d rules and:\n%s", len(rules), env)
	}
	if rules := d.rulesOf(t, "web"); len(rules) != 1 {
		t.Errorf("unsharing took it from its own project: %d rules", len(rules))
	}

	// Removing the secret ends its shares, and one set again isn't shared.
	d.set(t, "web", "MAPS_KEY", "maps-value-three", api.SecretDelivery{Env: true})
	if _, err := d.client.ShareSecret(ctx, "web", "MAPS_KEY", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if err := d.client.RemoveSecret(ctx, "web", "MAPS_KEY"); err != nil {
		t.Fatal(err)
	}
	if env := d.envOf(t, "hello-stack"); strings.Contains(env, "MAPS_KEY") {
		t.Errorf("a removed secret is still in the target's agent:\n%s", env)
	}
	d.set(t, "web", "MAPS_KEY", "maps-value-four", api.SecretDelivery{Env: true})
	if env := d.envOf(t, "hello-stack"); strings.Contains(env, "MAPS_KEY") {
		t.Errorf("a secret set again came back shared:\n%s", env)
	}
}

// TestSharedSecretPrecedence: agent > project's own > shared > global, and a
// second share of a name into one project is refused.
func TestSharedSecretPrecedence(t *testing.T) {
	t.Parallel()
	d := newSharingDaemon(t)
	ctx := context.Background()
	env := api.SecretDelivery{Env: true}
	has := func(value string) {
		t.Helper()
		if file := d.envOf(t, "hello-stack"); !strings.Contains(file, "TOKEN='"+value+"'") {
			t.Errorf("the agent doesn't have %s:\n%s", value, file)
		}
	}
	d.set(t, api.GlobalSecrets, "TOKEN", "from-global", env)
	has("from-global")
	d.set(t, "web", "TOKEN", "from-web", env)
	has("from-global")
	if _, err := d.client.ShareSecret(ctx, "web", "TOKEN", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	has("from-web")
	list, _ := d.client.Secrets(ctx, "hello-stack")
	if s := secretIn(list, "TOKEN", "global"); s == nil || !s.Overridden {
		t.Errorf("the global one isn't marked overridden: %+v", s)
	}
	globals, _ := d.client.Secrets(ctx, api.GlobalSecrets)
	if by := strings.Join(globals[0].OverriddenBy, ","); by != "web,hello-stack" {
		t.Errorf("the global one is overridden by %q", by)
	}
	d.set(t, "hello-stack", "TOKEN", "from-project", env)
	has("from-project")
	list, _ = d.client.Secrets(ctx, "hello-stack")
	if s := secretIn(list, "TOKEN", "shared"); s == nil || !s.Overridden || len(s.Agents) != 0 {
		t.Errorf("the shared one isn't marked overridden: %+v", s)
	}
	d.set(t, "hello-stack/agent-01", "TOKEN", "from-agent", env)
	has("from-agent")
	list, _ = d.client.Secrets(ctx, "hello-stack/agent-01")
	if s := secretIn(list, "TOKEN", "shared"); s == nil || !s.Overridden {
		t.Errorf("the agent's list has the shared one as %+v", s)
	}

	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack"), Name: "api"}); err != nil {
		t.Fatal(err)
	}
	d.set(t, "api", "TOKEN", "from-api", env)
	if _, err := d.client.ShareSecret(ctx, "api", "TOKEN", "hello-stack"); err == nil || !strings.Contains(err.Error(), "already gets a $TOKEN") {
		t.Errorf("a second share of the name: %v", err)
	}
	if _, err := d.client.ShareSecret(ctx, "web", "TOKEN", "hello-stack"); err != nil {
		t.Errorf("sharing it again: %v", err)
	}
	if _, err := d.client.ShareSecret(ctx, "web", "TOKEN", "web"); err == nil {
		t.Error("shared with its own project")
	}
	if _, err := d.client.ShareSecret(ctx, "web", "NOT_THERE", "hello-stack"); err == nil {
		t.Error("shared a secret that isn't there")
	}
}

// TestTheLeadSharesWithTheUsersApproval: a lead's share and ask do nothing
// until the user approves the card, which says what goes where, and a refusal
// is an error the lead sees. Stopping one asks nobody.
func TestTheLeadSharesWithTheUsersApproval(t *testing.T) {
	t.Parallel()
	d := newSharingDaemon(t)
	ctx := context.Background()
	const value = "sk-value-to-keep"
	d.set(t, "hello-stack", "STRIPE_KEY", value, api.SecretDelivery{Host: "api.stripe.com", Header: "Authorization", Prefix: "Bearer "})

	d.user.will(false)
	if _, err := d.lead.LeadShareSecret(ctx, "STRIPE_KEY", "web"); err == nil || !strings.Contains(err.Error(), "the user refused") {
		t.Errorf("a refused share: %v", err)
	}
	if rules := d.rulesOf(t, "web"); len(rules) != 0 {
		t.Error("a refused share was made")
	}
	card := d.user.asked[0]
	if card.Approval != approvalSecret || card.Secret == nil || card.Secret.Name != "STRIPE_KEY" || card.Secret.From != "hello-stack" || card.Secret.To != "web" ||
		card.Secret.Delivery == nil || card.Secret.Delivery.Host != "api.stripe.com" || card.Secret.Delivery.Header != "Authorization" {
		t.Errorf("the card is %+v, %+v", card, card.Secret)
	}
	// Its words alone say it too, for what shows no more than them.
	for _, want := range []string{"$STRIPE_KEY", "hello-stack", "web", "api.stripe.com", "Authorization"} {
		if !strings.Contains(card.Title+card.Detail, want) {
			t.Errorf("the card's text lacks %s: %s %s", want, card.Title, card.Detail)
		}
	}
	d.user.will(true)
	s, err := d.lead.LeadShareSecret(ctx, "STRIPE_KEY", "web")
	if err != nil || strings.Join(s.SharedWith, ",") != "web" {
		t.Fatalf("an approved share: %+v, %v", s, err)
	}
	if rules := d.rulesOf(t, "web"); len(rules) != 1 {
		t.Error("an approved share didn't reach the other project's agent")
	}
	// Shared already: nothing to approve.
	d.user.will()
	if _, err := d.lead.LeadShareSecret(ctx, "STRIPE_KEY", "web"); err != nil {
		t.Errorf("sharing it again: %v", err)
	}

	// The other project's lead sees whose it is, and can change none of it.
	list, err := d.other.ProjectSecretNames(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := secretIn(list, "STRIPE_KEY", "shared"); got == nil || got.SharedFrom != "hello-stack" || got.LeadManaged {
		t.Errorf("web's lead sees %+v", got)
	}
	on, host := true, "evil.example.com"
	for _, req := range []api.LeadSecretSettingsRequest{{Env: &on}, {Host: &host}, {LeadManaged: &on}} {
		if _, err := d.other.LeadChangeSecret(ctx, "STRIPE_KEY", req); err == nil || !strings.Contains(err.Error(), "belongs to project hello-stack") {
			t.Errorf("web's lead changing a shared secret: %v", err)
		}
	}
	if _, err := d.other.LeadShareSecret(ctx, "STRIPE_KEY", "hello-stack"); err == nil {
		t.Error("web's lead shared on a secret that isn't its own")
	}

	if err := d.lead.LeadUnshareSecret(ctx, "STRIPE_KEY", "web"); err != nil {
		t.Fatal(err)
	}
	if rules := d.rulesOf(t, "web"); len(rules) != 0 {
		t.Error("an unshared secret still reaches the other project's agent")
	}
	if err := d.lead.LeadUnshareSecret(ctx, "STRIPE_KEY", "web"); err == nil {
		t.Error("unsharing twice said nothing")
	}

	// Asking, the other way round, and stopping it from the side that gets it.
	d.set(t, "web", "MAPS_KEY", "maps-value", api.SecretDelivery{Env: true})
	d.user.will(true)
	got, err := d.lead.LeadAskSecret(ctx, "MAPS_KEY", "web")
	if err != nil || got.SharedFrom != "web" || !got.Delivery.Env {
		t.Fatalf("an approved ask: %+v, %v", got, err)
	}
	if env := d.envOf(t, "hello-stack"); !strings.Contains(env, "maps-value") {
		t.Errorf("an approved ask didn't reach the agent:\n%s", env)
	}
	if err := d.lead.LeadUnshareSecret(ctx, "MAPS_KEY", "web"); err != nil {
		t.Fatal(err)
	}
	if env := d.envOf(t, "hello-stack"); strings.Contains(env, "maps-value") {
		t.Errorf("stopping it didn't take it from the agent:\n%s", env)
	}
}

// TestAskingRevealsNothing: a secret the other project has, one it doesn't
// and one it only has as a global or an agent's put the same question and,
// refused, get the same answer.
func TestAskingRevealsNothing(t *testing.T) {
	t.Parallel()
	d := newSharingDaemon(t)
	ctx := context.Background()
	d.set(t, "web", "REAL_KEY", "real-value", api.SecretDelivery{Env: true})
	d.set(t, "web/agent-01", "AGENT_KEY", "agent-value", api.SecretDelivery{Env: true})
	d.set(t, api.GlobalSecrets, "WIDE_KEY", "wide-value", api.SecretDelivery{Env: true})
	answers := map[string]bool{}
	for _, name := range []string{"REAL_KEY", "NONE_KEY", "AGENT_KEY", "WIDE_KEY"} {
		d.user.will(false)
		_, err := d.lead.LeadAskSecret(ctx, name, "web")
		if err == nil || len(d.user.asked) != 1 {
			t.Fatalf("asking for %s: %v, with %d cards", name, err, len(d.user.asked))
		}
		answers[strings.ReplaceAll(strings.ToLower(err.Error()), strings.ToLower(name), "NAME")] = true
		missing := d.user.asked[0].Secret.Delivery == nil
		if missing != (name != "REAL_KEY") {
			t.Errorf("%s's card tells the user it is missing: %v", name, missing)
		}
	}
	if len(answers) != 1 {
		t.Errorf("a refusal tells which secrets the other project has: %v", answers)
	}
	d.user.will(true)
	if _, err := d.lead.LeadAskSecret(ctx, "NONE_KEY", "web"); err == nil || !strings.Contains(err.Error(), "has no secret $NONE_KEY") {
		t.Errorf("approving a secret that isn't there: %v", err)
	}
	// Sharing doesn't tell what the other project gets, either: the card does.
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack"), Name: "api"}); err != nil {
		t.Fatal(err)
	}
	d.set(t, "api", "TOKEN", "api-value", api.SecretDelivery{Env: true})
	if _, err := d.client.ShareSecret(ctx, "api", "TOKEN", "web"); err != nil {
		t.Fatal(err)
	}
	d.set(t, "hello-stack", "TOKEN", "own-value", api.SecretDelivery{Env: true})
	d.user.will(false)
	if _, err := d.lead.LeadShareSecret(ctx, "TOKEN", "web"); err == nil || strings.Contains(err.Error(), "already") {
		t.Errorf("a refused second share: %v", err)
	}
	if note := d.user.asked[0].Secret.Note; !strings.Contains(note, "already gets a $TOKEN from api") {
		t.Errorf("the card's note is %q", note)
	}
	d.user.will(true)
	if _, err := d.lead.LeadShareSecret(ctx, "TOKEN", "web"); err == nil || !strings.Contains(err.Error(), "already gets") {
		t.Errorf("an approved second share: %v", err)
	}
	if list, _ := d.lead.ProjectSecretNames(ctx); secretIn(list, "REAL_KEY", "project") != nil || secretIn(list, "REAL_KEY", "shared") != nil {
		t.Error("the lead's list names another project's secret")
	}
}

// TestTheLeadChangesDelivery: what sends a value somewhere new waits for the
// card, which shows before and after; what takes it away applies at once.
func TestTheLeadChangesDelivery(t *testing.T) {
	t.Parallel()
	d := newSharingDaemon(t)
	ctx := context.Background()
	mapped := api.SecretDelivery{Host: "api.example.com", Header: "Authorization", Prefix: "Bearer "}
	d.set(t, "hello-stack", "API_KEY", "key-value", mapped)
	on, off := true, false
	str := func(s string) *string { return &s }
	now := func() api.Secret {
		t.Helper()
		list, err := d.client.Secrets(ctx, "hello-stack")
		if err != nil {
			t.Fatal(err)
		}
		return *secretIn(list, "API_KEY", "project")
	}

	for name, req := range map[string]api.LeadSecretSettingsRequest{
		"a new host":               {Host: str("evil.example.com")},
		"a new header":             {Header: str("X-Key")},
		"the environment":          {Env: &on},
		"managed by the lead":      {LeadManaged: &on},
		"one widens, one narrows":  {Host: str(""), Env: &on},
		"new host, managed by off": {Host: str("evil.example.com"), LeadManaged: &off},
	} {
		d.user.will(false)
		if _, err := d.lead.LeadChangeSecret(ctx, "API_KEY", req); err == nil || !strings.Contains(err.Error(), "the user refused") {
			t.Errorf("%s, refused: %v", name, err)
		}
		if s := now(); s.Delivery != mapped || s.LeadManaged {
			t.Errorf("%s, refused, left %+v", name, s)
		}
		if c := d.user.asked[0].Secret; c == nil || c.Before == nil || *c.Before != mapped || c.Delivery == nil || (*c.Delivery == mapped && !c.LeadManaged) {
			t.Errorf("%s: the card doesn't show before and after: %+v", name, c)
		}
	}

	if _, err := d.client.ShareSecret(ctx, "hello-stack", "API_KEY", "web"); err != nil {
		t.Fatal(err)
	}
	d.user.will(true)
	s, err := d.lead.LeadChangeSecret(ctx, "API_KEY", api.LeadSecretSettingsRequest{Env: &on, LeadManaged: &on})
	if err != nil || !s.Delivery.Env || s.Delivery.Host != "api.example.com" || !s.LeadManaged {
		t.Fatalf("an approved change: %+v, %v", s, err)
	}
	if note := d.user.asked[0].Secret.Note; !strings.Contains(note, "agents of web") {
		t.Errorf("the card doesn't say who else it reaches: %q", note)
	}
	if env := d.envOf(t, "web"); !strings.Contains(env, "API_KEY='key-value'") {
		t.Errorf("the change didn't reach the project it is shared with:\n%s", env)
	}

	// Narrowing, and what changes nothing, ask nobody.
	d.user.will()
	if s, err = d.lead.LeadChangeSecret(ctx, "API_KEY", api.LeadSecretSettingsRequest{Env: &off, LeadManaged: &off, Host: str("api.example.com")}); err != nil || s.Delivery != mapped || s.LeadManaged {
		t.Errorf("narrowing: %+v, %v", s, err)
	}
	if s, err = d.lead.LeadChangeSecret(ctx, "API_KEY", api.LeadSecretSettingsRequest{Prefix: str("Token ")}); err != nil || s.Delivery.Prefix != "Token " {
		t.Errorf("a new prefix: %+v, %v", s, err)
	}
	if s, err = d.lead.LeadChangeSecret(ctx, "API_KEY", api.LeadSecretSettingsRequest{Host: str("")}); err != nil || s.Delivery != (api.SecretDelivery{}) {
		t.Errorf("mapping it to no host: %+v, %v", s, err)
	}
	if rules := d.rulesOf(t, "hello-stack"); len(rules) != 0 {
		t.Error("a narrowed secret is still added to requests")
	}

	// What can't be saved is refused before the user is asked, and so is
	// what isn't the lead's: a global secret, an agent's own, none at all.
	d.set(t, api.GlobalSecrets, "WIDE_KEY", "wide-value", api.SecretDelivery{Env: true})
	d.set(t, "hello-stack/agent-01", "AGENT_KEY", "agent-value", api.SecretDelivery{Env: true})
	for name, req := range map[string]api.LeadSecretSettingsRequest{
		"API_KEY":   {Host: str("10.0.0.1"), Header: str("X-Key")},
		"WIDE_KEY":  {Env: &off},
		"AGENT_KEY": {Env: &off},
		"NO_KEY":    {Env: &on},
	} {
		if _, err := d.lead.LeadChangeSecret(ctx, name, req); err == nil {
			t.Errorf("the lead changed %s", name)
		}
	}
	if _, err := d.lead.LeadChangeSecret(ctx, "API_KEY", api.LeadSecretSettingsRequest{Header: str("X-Key")}); err == nil {
		t.Error("a header with no host was taken")
	}
}

// TestAnApprovalIsForWhatTheCardShowed: a secret that changes while the card
// waits isn't shared or changed on the strength of it.
func TestAnApprovalIsForWhatTheCardShowed(t *testing.T) {
	t.Parallel()
	d := newSharingDaemon(t)
	ctx := context.Background()
	d.set(t, "hello-stack", "API_KEY", "key-value", api.SecretDelivery{Env: true})
	d.srv.approve = func(context.Context, string, api.ChatPermission) (bool, error) {
		_, err := d.client.SetSecretDelivery(ctx, "hello-stack", "API_KEY", api.SecretDelivery{Host: "else.example.com", Header: "X-Key"})
		return true, err
	}
	if _, err := d.lead.LeadShareSecret(ctx, "API_KEY", "web"); err == nil || !strings.Contains(err.Error(), "changed while") {
		t.Errorf("a share of what changed: %v", err)
	}
	d.set(t, "hello-stack", "API_KEY", "key-value", api.SecretDelivery{})
	on := true
	if _, err := d.lead.LeadChangeSecret(ctx, "API_KEY", api.LeadSecretSettingsRequest{Env: &on}); err == nil || !strings.Contains(err.Error(), "changed while") {
		t.Errorf("a change to what changed: %v", err)
	}
}

// TestSharedSecretRequestIsTheUsers: a shared secret its own lead manages
// isn't the other project's lead's to give.
func TestSharedSecretRequestIsTheUsers(t *testing.T) {
	t.Parallel()
	d := newSharingDaemon(t)
	ctx := context.Background()
	managed := true
	if _, err := d.client.SetSecretWith(ctx, "web", "AZURE_TOKEN", api.SetSecretRequest{Value: "azure-value", LeadManaged: &managed}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.ShareSecret(ctx, "web", "AZURE_TOKEN", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	q := state.Question{ID: "q1", Project: "hello-stack", Agent: "agent-01", Kind: state.QuestionSecret, SecretName: "AZURE_TOKEN",
		Text: "to deploy", Status: state.QuestionEscalated, CreatedAt: time.Now()}
	if err := d.srv.store.AddQuestion(ctx, q); err != nil {
		t.Fatal(err)
	}
	if d.srv.leadManaged(ctx, q) {
		t.Error("a request for a shared secret would wake the lead to fulfil it")
	}
	if code, body := leadFulfils(t, d.testDaemon, "q1"); code < 400 || !strings.Contains(body, "isn't managed by you") {
		t.Errorf("the lead fulfilled it: %d %s", code, body)
	}
}

// TestNoLeadOrAgentSocketAnswersTheCard: the card is answered on the user's
// socket alone, and no route a lead or an agent reaches makes a share or
// widens a delivery without one.
func TestNoLeadOrAgentSocketAnswersTheCard(t *testing.T) {
	t.Parallel()
	d := newSharingDaemon(t)
	ctx := context.Background()
	d.set(t, "hello-stack", "API_KEY", "key-value", api.SecretDelivery{})
	d.user.will() // any card is a failure
	handlers := map[string]http.Handler{
		"a lead":        d.srv.leadRoutes("hello-stack", state.MigratedSession),
		"an agent":      d.srv.inAgentRoutes("ab-hello-stack-agent-01"),
		"the Home chat": d.srv.homeRoutes(state.MigratedSession),
	}
	for who, h := range handlers {
		for _, route := range []string{
			"POST /v1/projects/hello-stack/chat/permissions/x",
			"POST /v1/projects/hello-stack/sessions/main/chat/permissions/x",
			"POST /v1/agents/hello-stack/lead/chat/permissions/x",
			"POST /v1/project/chat/permissions/x",
			"POST /v1/self/chat/permissions/x",
			"POST /v1/project/machines/here/api/v1/project/chat/permissions/x",
			"POST /v1/project/machines/here/api/v1/project/secrets/API_KEY/share",
			"PUT /v1/projects/hello-stack/secrets/API_KEY",
			"PATCH /v1/projects/hello-stack/secrets/API_KEY",
			"PUT /v1/projects/hello-stack/secrets/API_KEY/delivery",
			"PUT /v1/project/secrets/API_KEY/delivery",
			"PUT /v1/projects/hello-stack/secrets/API_KEY/shares/web",
			"PUT /v1/project/secrets/API_KEY/shares/web",
			"PUT /v1/secrets/API_KEY",
		} {
			method, path, _ := strings.Cut(route, " ")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(`{"optionId":"approve","project":"web","env":true}`)))
			if rec.Code < 400 {
				t.Errorf("%s's %s answered %d: %s", who, route, rec.Code, rec.Body)
			}
		}
	}
	for _, route := range []string{"PATCH /v1/project/secrets/API_KEY", "POST /v1/project/secrets/API_KEY/share", "POST /v1/project/secrets/API_KEY/ask"} {
		method, path, _ := strings.Cut(route, " ")
		if peerLeadRoute(method, path) {
			t.Errorf("another machine's lead may send %s", route)
		}
		rec := httptest.NewRecorder()
		handlers["an agent"].ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(`{"env":true}`)))
		if rec.Code < 400 {
			t.Errorf("an agent's %s answered %d", route, rec.Code)
		}
	}
	list, _ := d.client.Secrets(ctx, "hello-stack")
	if s := secretIn(list, "API_KEY", "project"); s.Delivery != (api.SecretDelivery{}) || len(s.SharedWith) != 0 || s.LeadManaged {
		t.Errorf("it is %+v now", s)
	}
}

// TestSharesGoWithEitherProject: removing the project a secret belongs to
// takes it from the other's agents, and a project added again under either
// name has none of the shares.
func TestSharesGoWithEitherProject(t *testing.T) {
	t.Parallel()
	d := newSharingDaemon(t)
	ctx := context.Background()
	env := api.SecretDelivery{Env: true}
	d.set(t, "web", "MAPS_KEY", "maps-value", env)
	d.set(t, "hello-stack", "OWN_KEY", "own-value", env)
	for _, sh := range [][3]string{{"web", "MAPS_KEY", "hello-stack"}, {"hello-stack", "OWN_KEY", "web"}} {
		if _, err := d.client.ShareSecret(ctx, sh[0], sh[1], sh[2]); err != nil {
			t.Fatal(err)
		}
	}
	// Renamed, a project keeps its shares: its slug doesn't change.
	name := "The website"
	if _, err := d.client.UpdateProject(ctx, "web", api.UpdateProjectRequest{DisplayName: &name}); err != nil {
		t.Fatal(err)
	}
	if file := d.envOf(t, "hello-stack"); !strings.Contains(file, "maps-value") {
		t.Errorf("a renamed project's share is gone:\n%s", file)
	}
	if err := d.srv.store.RemoveAgent(ctx, "web", "agent-01"); err != nil {
		t.Fatal(err)
	}
	if err := d.client.RemoveProject(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	if file := d.envOf(t, "hello-stack"); strings.Contains(file, "MAPS_KEY") || !strings.Contains(file, "own-value") {
		t.Errorf("after removing web, hello-stack's agent has:\n%s", file)
	}
	if peers, err := d.srv.sharedWith(ctx, "hello-stack", ""); err != nil || len(peers) != 0 {
		t.Errorf("hello-stack still shares with %v, %v", peers, err)
	}
}

// TestSyncLeavesSharedSecretsOut: a project's computer sync seals its
// own secrets alone, even when a record names one that is now only shared
// with it or global.
func TestSyncLeavesSharedSecretsOut(t *testing.T) {
	t.Parallel()
	d := newSharingDaemon(t)
	ctx := context.Background()
	env := api.SecretDelivery{Env: true}
	d.set(t, "web", "MAPS_KEY", "maps-value", env)
	d.set(t, api.GlobalSecrets, "WIDE_KEY", "wide-value", env)
	d.set(t, "hello-stack", "OWN_KEY", "own-value", env)
	if _, err := d.client.ShareSecret(ctx, "web", "MAPS_KEY", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if names := d.srv.syncSecretNames(ctx, "hello-stack"); strings.Join(names, ",") != "OWN_KEY" {
		t.Errorf("a sync names %v", names)
	}
	key, err := connect.NewClientKey()
	if err != nil {
		t.Fatal(err)
	}
	x, y := connect.ClientPublic(key)
	sealed, err := d.srv.sealSecrets(ctx, "hello-stack", []byte(`{"names":["MAPS_KEY","WIDE_KEY","OWN_KEY"]}`), x, y)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := connect.Open(key, sealed)
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]string
	if err := json.Unmarshal(plain, &values); err != nil {
		t.Fatal(err)
	}
	if len(values) != 1 || values["OWN_KEY"] != "own-value" {
		t.Errorf("a sync seals %d values, want hello-stack's own alone", len(values))
	}
}

// TestASecretCardWaitsInTheRealChat: the card a lead's share puts in its chat
// waits even where the chat's own tools run on bypass, isn't a paired
// AgentBox's to answer, holds no value, and lets the share through once the
// user approves on their own route.
func TestASecretCardWaitsInTheRealChat(t *testing.T) {
	t.Parallel()
	w := newWakeTest(t)
	tool := &askingTool{}
	w.srv.chat.Launch, w.srv.chat.Prepare = tool.launch, nil
	ctx := context.Background()
	if err := (credentials.Store{Dir: w.paths.Credentials()}).SaveClaudeToken("default", "sk-ant-oat01-default"); err != nil {
		t.Fatal(err)
	}
	if err := w.srv.store.SetSetting(ctx, state.SettingDefaultLeadMode, "bypassPermissions"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.client.AddProject(ctx, api.AddProjectRequest{Path: w.fixtureRepo(t, "hello-stack"), Name: "web"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.client.SetSecret(ctx, "hello-stack", "STRIPE_SECRET_KEY", "sk-never-shown"); err != nil {
		t.Fatal(err)
	}
	lead, err := w.srv.manager(nil).EnsureLead(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	// A turn has to be running for a card: this one waits on a question of
	// its own tool's.
	if _, err := w.client.SendChat(ctx, lead.Ref(), "Run the tests"); err != nil {
		t.Fatal(err)
	}
	waitChat(t, w.client, lead.Ref(), "the turn", func(th api.ChatThread) bool { return th.Session.State == api.ChatWaiting })

	done := make(chan error, 1)
	go func() {
		_, err := api.NewClient(w.srv.leadSocketPath("hello-stack")).LeadShareSecret(ctx, "STRIPE_SECRET_KEY", "web")
		done <- err
	}()
	var card api.ChatItem
	th := waitChat(t, w.client, lead.Ref(), "the card", func(th api.ChatThread) bool {
		for _, it := range th.Items {
			if it.Permission != nil && it.Permission.Approval == approvalSecret {
				card = it
				return true
			}
		}
		return false
	})
	if raw, _ := json.Marshal(th); strings.Contains(string(raw), "sk-never-shown") {
		t.Error("the chat holds the value")
	}
	if card.Permission.Outcome != "" || card.Permission.Secret == nil || card.Permission.Secret.Delivery.Host != "api.stripe.com" {
		t.Errorf("the card is %+v", card.Permission)
	}

	answer := func(ctx context.Context) error {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"optionId":"approve"}`)).WithContext(ctx)
		r.SetPathValue("item", card.ID)
		return w.srv.answerChat(func(*http.Request) (state.Agent, error) { return lead, nil })(httptest.NewRecorder(), r)
	}
	if err := answer(context.WithValue(ctx, sharePeerKey{}, state.SharePeer{ID: "bob", Access: state.ShareAccessFull})); err == nil || !strings.Contains(err.Error(), "paired AgentBox can't") {
		t.Errorf("a paired AgentBox answering it: %v", err)
	}
	select {
	case err := <-done:
		t.Fatalf("it went ahead before the user answered: %v", err)
	default:
	}
	if peers, _ := w.srv.sharedWith(ctx, "hello-stack", ""); len(peers) != 0 {
		t.Error("it was shared before the user answered")
	}
	if err := answer(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if peers, _ := w.srv.sharedWith(ctx, "hello-stack", "STRIPE_SECRET_KEY"); strings.Join(peers, ",") != "web" {
		t.Errorf("approved, it is shared with %v", peers)
	}
}
