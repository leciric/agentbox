package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/secrets"
)

// A command the AI tool runs (bash -c, through BASH_ENV, as its Bash tool
// does) sees no secret's value in `env` unless the user opted that secret into
// the environment: a secret mapped to a host is a stand-in, and one delivered
// neither way isn't there at all.
func TestEnvInACommandShowsNoSecret(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	ctx := context.Background()
	store := openInternalStore(t)
	sec := secrets.Store{State: store, KeyPath: filepath.Join(t.TempDir(), "secrets.key")}
	m := &Manager{Secrets: sec, SecretProxyCA: []byte("ca")}
	m.User.Name = "dev"
	a := claudeAgent("")
	set := func(name, value string, d secrets.Delivery) {
		t.Helper()
		if _, err := sec.Set(ctx, a.Project, "", name, value); err != nil {
			t.Fatal(err)
		}
		if _, err := sec.SetDelivery(ctx, a.Project, "", name, d); err != nil {
			t.Fatal(err)
		}
	}
	set("OPENAI_API_KEY", "sk-proj-mapped-value", secrets.Delivery{Host: "api.openai.com", Header: "Authorization", Prefix: "Bearer "})
	set("LEGACY_TOKEN", "legacy-undelivered-value", secrets.Delivery{})
	set("NPM_TOKEN", "npm-opted-in-value", secrets.Delivery{Env: true})

	file, err := m.secretsFile(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	local := func(s string) string {
		s = strings.ReplaceAll(s, m.SecretsPath(), filepath.Join(dir, "secrets.env"))
		return strings.ReplaceAll(s, "/home/dev/", dir+"/")
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets.env"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bash_env"), []byte(local(m.bashEnv())), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", "env")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "BASH_ENV=" + filepath.Join(dir, "bash_env")}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	env := string(out)
	for _, value := range []string{"sk-proj-mapped-value", "legacy-undelivered-value"} {
		if strings.Contains(env, value) {
			t.Errorf("env in a command shows %q", value)
		}
	}
	if strings.Contains(env, "LEGACY_TOKEN") {
		t.Error("a secret delivered neither way is in the environment")
	}
	for _, want := range []string{"OPENAI_API_KEY=" + secrets.Placeholder, "NPM_TOKEN=npm-opted-in-value", "NODE_EXTRA_CA_CERTS=" + secretProxyCAPath, "SSL_CERT_FILE=" + secrets.SystemBundle} {
		if !strings.Contains(env, want+"\n") {
			t.Errorf("env in a command lacks %s:\n%s", want, env)
		}
	}
	// Nor is a mapped value anywhere in the file the machine holds.
	if strings.Contains(file, "sk-proj-mapped-value") || strings.Contains(file, "legacy-undelivered-value") {
		t.Errorf("the secrets file holds a value it shouldn't:\n%s", file)
	}
}

// The /etc/hosts block is AgentBox's alone: replaced in place, the rest of
// the file kept, and gone when no secret is mapped.
func TestSecretProxyScriptRewritesItsHostsBlock(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("awk"); err != nil {
		t.Skip("no awk")
	}
	dir := t.TempDir()
	hosts := filepath.Join(dir, "hosts")
	ca := filepath.Join(dir, "ca.crt")
	original := "127.0.0.1 localhost\n::1 localhost\n"
	if err := os.WriteFile(hosts, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(hostsList ...string) string {
		t.Helper()
		script := strings.ReplaceAll(secretProxyScript(hostsBlock(hostsList)), "/etc/hosts", hosts)
		script = strings.ReplaceAll(script, secretProxyCAPath, ca)
		if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		b, _ := os.ReadFile(hosts)
		return string(b)
	}
	got := run("api.openai.com", "api.stripe.com")
	if !strings.HasPrefix(got, original) || !strings.Contains(got, "127.10.0.1 api.openai.com\n127.10.0.1 api.stripe.com\n") {
		t.Errorf("hosts:\n%s", got)
	}
	if again := run("api.openai.com"); again != original+hostsBlock([]string{"api.openai.com"}) {
		t.Errorf("hosts after a change:\n%s", again)
	}
	if empty := run(); empty != original {
		t.Errorf("hosts with nothing mapped:\n%s", empty)
	}
}

// Each host a secret is mapped to is listed once.
func TestProxiedHosts(t *testing.T) {
	got := proxiedHosts([]secrets.Value{
		{Name: "B", Delivery: secrets.Delivery{Host: "b.example.com", Header: "x"}},
		{Name: "A", Delivery: secrets.Delivery{Host: "a.example.com", Header: "x"}},
		{Name: "A2", Delivery: secrets.Delivery{Host: "a.example.com", Header: "y", Env: true}},
		{Name: "E", Delivery: secrets.Delivery{Env: true}},
	})
	if strings.Join(got, ",") != "a.example.com,b.example.com" {
		t.Errorf("proxiedHosts = %v", got)
	}
}

// A fork, a project base and an agent made from one are copies of a machine:
// with its way to the secret proxy, they would use its agent's secrets.
func TestACopyLeavesTheSecretTunnelBehind(t *testing.T) {
	t.Parallel()
	if !agentDevice(secretProxyDevice) {
		t.Errorf("a copy of a machine keeps %s, which reaches one agent's socket", secretProxyDevice)
	}
}
