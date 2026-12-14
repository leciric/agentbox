package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/codex"
	"agentbox/internal/credentials"
	"agentbox/internal/opencode"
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
// device-code login: the browser's callback would be inside the VM.
func TestAuthCodexInTheVMRunsAgentBoxsOwnCodex(t *testing.T) {
	for _, tc := range []struct {
		hostOS string
		args   []string
		want   string
	}{
		{hostOS: "linux", want: "login --device-auth"},
		{hostOS: "darwin", want: "login --device-auth"},
		{hostOS: "windows", want: "login --device-auth"},
		{hostOS: "linux", args: []string{"--api-key-stdin"}, want: "login --with-api-key"},
	} {
		t.Run(tc.hostOS+strings.Join(tc.args, ""), func(t *testing.T) {
			home := isolate(t)
			t.Setenv("PATH", t.TempDir()+string(os.PathListSeparator)+"/usr/bin:/bin")
			t.Setenv("AGENTBOX_HOST_OS", tc.hostOS)
			own := fakeCodex(t, home)

			out, err := run(t, "sk-test\n", append([]string{"auth", "codex", "--account", "work"}, tc.args...)...)
			if err != nil {
				t.Fatalf("auth codex: %v\n%s", err, out)
			}
			if args, _ := os.ReadFile(filepath.Join(filepath.Dir(own), "args")); strings.TrimSpace(string(args)) != tc.want {
				t.Errorf("ran codex %q, want %q", args, tc.want)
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
