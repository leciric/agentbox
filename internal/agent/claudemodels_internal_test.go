package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/credentials"
	"agentbox/internal/image"
)

// The menu is read from the Claude Code project chats run, in a throwaway home
// with the account's login and nothing of this machine's, which is gone
// afterwards: Claude Code, the adapter's child, must not outlive it and write
// there again.
func TestClaudeModelsReadsTheMenuOfANewSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, _ := leadToolsManager(t)
	m.Creds = credentials.Store{Dir: t.TempDir()}
	m.claudeInstaller, _ = fakeClaudeInstaller(t)
	if v := m.ClaudeMenuVersion(ctx); v != "" {
		t.Errorf("with nothing installed there is a menu to read with %q", v)
	}
	// Not ensureClaude and ensureAdapter: they take what this machine has on
	// its PATH.
	pin := image.Overrides(nil).Version("claude")
	if _, err := m.installClaude(ctx, pin); err != nil {
		t.Fatal(err)
	}
	if err := m.installAdapter(ctx, func(string) {}, ChatAdapters["claude"].Package, false); err != nil {
		t.Fatal(err)
	}
	if v := m.ClaudeMenuVersion(ctx); v != "" {
		t.Errorf("with no login there is a menu to read with %q", v)
	}
	if err := m.Creds.SaveClaudeToken("", "sk-ant-oat01-test"); err != nil {
		t.Fatal(err)
	}
	if v := m.ClaudeMenuVersion(ctx); !strings.HasPrefix(v, pin+" ") {
		t.Errorf("ClaudeMenuVersion() = %q, want one naming %s", v, pin)
	}

	seen := filepath.Join(t.TempDir(), "seen")
	adapter, err := filepath.EvalSymlinks(m.adapterPath())
	if err != nil {
		t.Fatal(err)
	}
	writeExec(t, adapter, `#!/bin/sh
echo "$HOME" > `+seen+`
echo "$CLAUDE_CODE_OAUTH_TOKEN $CLAUDE_CODE_EXECUTABLE" >> `+seen+`
(sleep 1; mkdir -p "$HOME/back") &
while read -r line; do
  id=$(printf '%s' "$line" | sed 's/.*"id":\([0-9]*\).*/\1/')
  case $line in
  *'"initialize"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":1}}' ;;
  *'"session/new"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"sessionId":"s","configOptions":[{"id":"model","name":"Model","category":"model","type":"select","currentValue":"default","options":[{"value":"default","name":"Default"},{"value":"opus","name":"Opus 5.6","description":"new"}]}]}}' ;;
  *) echo "$line" >> `+seen+` ;;
  esac
done
`)
	got, err := m.ClaudeModels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Value != "opus" || got[1].Name != "Opus 5.6" || got[1].Description != "new" {
		t.Errorf("ClaudeModels() = %+v", got)
	}
	raw, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[1], "sk-ant-oat01-test ") || !strings.HasSuffix(lines[1], "/"+pin) {
		t.Errorf("the adapter saw %q, want the login, AgentBox's Claude Code and no other request", lines)
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(lines[0]); !os.IsNotExist(err) {
		t.Errorf("the throwaway home %s is still there (%v)", lines[0], err)
	}

	// One that starts no session is an error, with what it said.
	writeExec(t, adapter, "#!/bin/sh\necho 'no can do' >&2\nexit 1\n")
	if _, err := m.ClaudeModels(ctx); err == nil || !strings.Contains(err.Error(), "no can do") {
		t.Errorf("a broken adapter: %v", err)
	}
}
