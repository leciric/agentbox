package cli_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"agentbox/internal/codex"
	"agentbox/internal/credentials"
	"agentbox/internal/inagent"
	"agentbox/internal/lan"
	"agentbox/internal/opencode"
	"agentbox/internal/paths"
)

func TestAuthSaysHowToInstallAMissingTool(t *testing.T) {
	isolate(t)
	t.Setenv("PATH", t.TempDir())

	_, err := run(t, "", "auth", "codex")
	if err == nil || !strings.Contains(err.Error(), "the Codex CLI on this machine, and it isn't installed") || !strings.Contains(err.Error(), "npm install -g @openai/codex") {
		t.Errorf("auth codex without codex: err = %v", err)
	}

}

// The VM `agentbox auth opencode` runs in has no OpenCode on PATH, which used
// to end the login before it began. It runs AgentBox's own pinned copy, the
// one opencode.Installer downloads into the tools directory (faked here, as a
// download leaves it), against AgentBox's own data directory.
func TestAuthOpenCodeRunsAgentBoxsOwnOpenCode(t *testing.T) {
	home := isolate(t)
	t.Setenv("PATH", t.TempDir())
	own := opencode.Installer{Dir: filepath.Join(home, ".local", "share", "agentbox", "tools")}.Path()
	if err := os.MkdirAll(filepath.Dir(own), 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$@\" >\"${0%/*}/args\"\necho \"$XDG_CONFIG_HOME\" >\"${0%/*}/confighome\"\nprintf '{\"anthropic\":{\"type\":\"api\",\"key\":\"k\"}}' >\"$XDG_DATA_HOME/opencode/auth.json\"\n"
	if err := os.WriteFile(own, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, "", "auth", "opencode", "--provider", "anthropic", "--account", "work")
	if err != nil {
		t.Fatalf("auth opencode: %v\n%s", err, out)
	}
	if args, _ := os.ReadFile(filepath.Join(filepath.Dir(own), "args")); strings.TrimSpace(string(args)) != "auth login --provider anthropic" {
		t.Errorf("ran opencode %q", args)
	}
	creds := credentials.Store{Dir: filepath.Join(home, ".config", "agentbox", "credentials")}
	// The login must not read the host's opencode.json: this test's XDG home
	// has one, and a config written for the other release is one this OpenCode
	// refuses. It reads an empty config directory of AgentBox's instead.
	configHome, _ := os.ReadFile(filepath.Join(filepath.Dir(own), "confighome"))
	if got := strings.TrimSpace(string(configHome)); !strings.HasPrefix(got, creds.Dir) {
		t.Errorf("the login's XDG_CONFIG_HOME = %q, want one under %s", got, creds.Dir)
	}
	// Kept as the provider's account of that name, and nothing else.
	if ok, _ := creds.HasToolAccount("opencode", "anthropic", "work"); !ok || !creds.HasOpenCodeLogin(nil) {
		t.Errorf("no anthropic account \"work\" after: %s", out)
	}
	if entries, _ := os.ReadDir(creds.Dir); len(entries) != 1 {
		t.Errorf("the login's scratch directory was left behind: %v", entries)
	}
}

// fakeCodex stands in for the Codex AgentBox downloads into its tools
// directory: it records its arguments and stdin, and writes a login.
func fakeCodex(t *testing.T, home string) string {
	t.Helper()
	own := codex.Installer{Dir: filepath.Join(home, ".local", "share", "agentbox", "tools")}.Path()
	if err := os.MkdirAll(filepath.Dir(own), 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$@\" >\"${0%/*}/args\"\ncat >\"${0%/*}/stdin\" </dev/stdin 2>/dev/null || true\n" +
		"echo 'Follow these steps to sign in with ChatGPT using device code authorization:'\n" +
		"echo '   https://auth.openai.com/codex/device'\necho '   ABCD-EFGHI'\n" +
		"printf '{\"auth_mode\":\"chatgpt\",\"tokens\":{}}' >\"$CODEX_HOME/auth.json\"\n"
	if err := os.WriteFile(own, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return own
}

// The VM `agentbox auth codex` runs in has no Codex on PATH, which used to end
// the login before it began. It runs AgentBox's own pinned copy, and the
// browser login: on Linux and a Mac once the computer has opened Codex's
// callback port and passes it on (lan.Forward, run here against the daemon),
// on Windows straight away, as WSL2 shares Windows' localhost. A one-time
// code only when asked.
func TestAuthCodexInVM(t *testing.T) {
	for _, tc := range []struct {
		hostOS string
		args   []string
		want   string
		// forward is whether the computer's forwarder runs, and opened
		// whether it should have opened the callback port.
		forward, opened bool
	}{
		{hostOS: "linux", want: "login", forward: true, opened: true},
		{hostOS: "darwin", want: "login", forward: true, opened: true},
		{hostOS: "windows", want: "login"},
		{hostOS: "linux", args: []string{"--device-auth"}, want: "login --device-auth", forward: true},
		{hostOS: "linux", args: []string{"--api-key-stdin"}, want: "login --with-api-key", forward: true},
	} {
		t.Run(tc.hostOS+strings.Join(tc.args, ""), func(t *testing.T) {
			home := isolate(t)
			t.Setenv("PATH", t.TempDir()+string(os.PathListSeparator)+"/usr/bin:/bin")
			t.Setenv("AGENTBOX_HOST_OS", tc.hostOS)
			own := fakeCodex(t, home)
			var opened atomic.Bool
			if tc.forward {
				startDaemon(t)
				runCallbackForward(t, func(int) (net.Listener, error) {
					opened.Store(true)
					return net.Listen("tcp", "127.0.0.1:0")
				})
			}

			out, err := run(t, "sk-test\n", append([]string{"auth", "codex", "--account", "work"}, tc.args...)...)
			if err != nil {
				t.Fatalf("auth codex: %v\n%s", err, out)
			}
			if args, _ := os.ReadFile(filepath.Join(filepath.Dir(own), "args")); strings.TrimSpace(string(args)) != tc.want {
				t.Errorf("ran codex %q, want %q", args, tc.want)
			}
			if opened.Load() != tc.opened {
				t.Errorf("the computer opened Codex's callback port: %v", opened.Load())
			}
			if note := strings.Contains(out, "device code login"); note != (tc.want == "login --device-auth") {
				t.Errorf("said how to allow device code login: %v, in %q", note, out)
			}
			if stdin, _ := os.ReadFile(filepath.Join(filepath.Dir(own), "stdin")); tc.want == "login --with-api-key" && string(stdin) != "sk-test\n" {
				t.Errorf("codex read %q from stdin", stdin)
			}
			creds := credentials.Store{Dir: filepath.Join(home, ".config", "agentbox", "credentials")}
			if ok, _ := creds.HasToolAccount("codex", "", "work"); !ok {
				t.Errorf("no codex account \"work\" after: %s", out)
			}
			if entries, _ := os.ReadDir(creds.Dir); len(entries) != 1 {
				t.Errorf("the login's scratch directory was left behind: %v", entries)
			}
		})
	}
}

// runCallbackForward runs what the computer beside AgentBox's VM runs
// (lan.Forward) against the test's daemon, with listen opening Codex's
// callback port.
func runCallbackForward(t *testing.T, listen func(int) (net.Listener, error)) {
	t.Helper()
	// Run in an agent's machine too, which a daemon client otherwise refuses.
	none := filepath.Join(t.TempDir(), "none")
	t.Setenv(inagent.MarkerEnv, none)
	t.Setenv(inagent.SocketEnv, none)
	p, err := paths.Default()
	if err != nil {
		t.Fatal(err)
	}
	f := lan.NewForward(func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", p.Socket())
	}, t.Logf)
	f.Listen = func(int) (net.Listener, error) { return nil, net.ErrClosed }
	f.ListenLocal = f.Listen
	f.ListenCallback = listen
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

// With port 1455 taken on the computer (a Codex login of its own), the
// browser login can't finish: it says so, and how to sign in instead,
// without starting Codex.
func TestAuthCodexPortTaken(t *testing.T) {
	home := isolate(t)
	t.Setenv("PATH", t.TempDir()+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Setenv("AGENTBOX_HOST_OS", "linux")
	own := fakeCodex(t, home)
	startDaemon(t)
	runCallbackForward(t, func(int) (net.Listener, error) {
		return nil, errors.New("listen tcp 127.0.0.1:1455: bind: address already in use")
	})
	out, err := run(t, "", "auth", "codex")
	if err == nil || !strings.Contains(err.Error(), "address already in use") || !strings.Contains(err.Error(), "agentbox auth codex --device-auth") {
		t.Errorf("auth codex with the port taken: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(own), "args")); err == nil {
		t.Error("codex ran with nowhere for its callback to arrive")
	}
}

// --from imports the auth.json Codex wrote on this computer, from its
// directory or the file itself, and refuses what isn't a login.
func TestAuthCodexFrom(t *testing.T) {
	home := isolate(t)
	t.Setenv("PATH", t.TempDir()+string(os.PathListSeparator)+"/usr/bin:/bin")
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	login := `{"auth_mode":"chatgpt","tokens":{"account_id":"a"}}`
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(login), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, "", "auth", "codex", "--from", dir); err != nil {
		t.Fatalf("auth codex --from: %v\n%s", err, out)
	}
	if out, err := run(t, "", "auth", "codex", "--from", filepath.Join(dir, "auth.json"), "--account", "work"); err != nil {
		t.Fatalf("auth codex --from <file>: %v\n%s", err, out)
	}
	creds := credentials.Store{Dir: filepath.Join(home, ".config", "agentbox", "credentials")}
	for _, name := range []string{credentials.DefaultAccount, "work"} {
		got, _, err := creds.ToolAuth("codex", "", name)
		if err != nil || string(got) != login {
			t.Errorf("account %q = %q, %v", name, got, err)
		}
	}

	if _, err := run(t, "", "auth", "codex", "--from", t.TempDir()); err == nil || !strings.Contains(err.Error(), "no Codex login at") {
		t.Errorf("--from a directory with no login: %v", err)
	}
	empty := filepath.Join(t.TempDir(), "auth.json")
	_ = os.WriteFile(empty, []byte(`{"OPENAI_API_KEY":null,"tokens":null}`), 0o600)
	if _, err := run(t, "", "auth", "codex", "--from", empty); err == nil || !strings.Contains(err.Error(), "neither a ChatGPT login nor an API key") {
		t.Errorf("--from a signed-out auth.json: %v", err)
	}
	if _, err := run(t, "", "auth", "codex", "--from", dir, "--device-auth"); err == nil {
		t.Error("--from with --device-auth was accepted")
	}
}
