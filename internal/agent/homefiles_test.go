package agent_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/agent"
)

// machineIncus is a stand-in incus whose one agent can be stopped and
// started, and whose home is a real directory under $MACHINE: the scripts
// AgentBox runs on the agent's files (incus.WriteFile's, and the check for
// files its home has lost) run for real, with /home and /t moved under it and
// every chown made to the test's own user. Anything else, a file outside /home included, it runs is accepted
// and does nothing.
func machineIncus(t *testing.T) string {
	t.Helper()
	machine := t.TempDir()
	t.Setenv("MACHINE", machine)
	if err := os.WriteFile(filepath.Join(machine, "status"), []byte("Running"), 0o644); err != nil {
		t.Fatal(err)
	}
	return machine
}

const machineScript = `status=$(cat "$MACHINE/status")
case "$1" in
  list) echo '[{"name":"ab-hello-stack-agent-01","status":"'"$status"'","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}}]' ;;
  query)
    case "$2" in
      */agentbox-base/snapshots) echo '["/1.0/instances/agentbox-base/snapshots/ready"]' ;;
      */snapshots) echo '[]' ;;
      *) echo '{"config": {}, "devices": {}}' ;;
    esac ;;
  start) echo Running > "$MACHINE/status" ;;
  stop) echo Stopped > "$MACHINE/status" ;;
  exec)
    while [ "$1" != -- ]; do shift; done; shift
    [ "$1" = sh ] && [ "$2" = -c ] || exit 0
    case "$3" in
      'set -e; d="$(dirname "$1")"'*|'# agentbox: missing home files'*) ;;
      *) cat >/dev/null 2>&1; exit 0 ;;
    esac
    script=$3; shift 4
    case "$1" in /home/*) ;; *) cat >/dev/null 2>&1; exit 0 ;; esac
    me="$(id -u):$(id -g)"
    for arg; do
      case "$arg" in
        /home/*) arg="$MACHINE$arg" ;;
        *[0-9]:[0-9]*) arg=$me ;;
      esac
      set -- "$@" "$arg"; shift
    done
    sh -c "$script" sh "$@" >"$MACHINE/out"; rc=$?
    sed "s|^$MACHINE||" "$MACHINE/out"; exit $rc ;;
esac
exit 0`

// TestStartRestoresAHomeWhoseFilesLinkedIntoTheGoneTmp reproduces agent-196:
// its credentials and the tools' configuration were links into /t, a tmpfs,
// and once the machine had been stopped and started again they pointed at
// nothing. Starting must not fail writing through them, and the AI tool must
// start with its login and ~/.claude.json in place.
func TestStartRestoresAHomeWhoseFilesLinkedIntoTheGoneTmp(t *testing.T) {
	machine := machineIncus(t)
	f := setup(t, fakeIncus(t, machineScript))
	ctx := context.Background()
	if err := f.m.Creds.SaveClaudeToken("", "sk-ant-oat01-test"); err != nil {
		t.Fatal(err)
	}
	a, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(machine, "home/dev")
	userState := `{"hasCompletedOnboarding":true,"userID":"kept"}`

	// What `agentbox runner` did, run by hand inside the machine: every file
	// only its owner reads moved to the tmpfs, a link left in its place.
	tmp := filepath.Join(machine, "t/abs/sec")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	linked := []string{".claude.json", ".config/agentbox/env", ".config/agentbox/secrets.env", ".codex/config.toml"}
	for _, rel := range linked {
		p := filepath.Join(home, rel)
		target := filepath.Join(tmp, filepath.Base(rel))
		if err := os.Rename(p, target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	// A file the tool made its own since is a regular file, and stays.
	if err := os.WriteFile(filepath.Join(home, ".gemini/settings.json"), []byte(userState), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(machine, "t")); err != nil { // the tmpfs, gone with the machine
		t.Fatal(err)
	}
	if _, err := f.m.Start(ctx, a); err != nil {
		t.Fatalf("Start() with the home's links dangling = %v", err)
	}

	for _, rel := range linked {
		fi, err := os.Lstat(filepath.Join(home, rel))
		if err != nil {
			t.Fatalf("%s isn't in the home after the start: %v", rel, err)
		}
		if !fi.Mode().IsRegular() {
			t.Errorf("%s is %v after the start, want a regular file", rel, fi.Mode().Type())
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v, want 0600", rel, fi.Mode().Perm())
		}
	}
	env, _ := os.ReadFile(filepath.Join(home, ".config/agentbox/env"))
	if !strings.Contains(string(env), "CLAUDE_CODE_OAUTH_TOKEN=") {
		t.Error("the env file the AI tool starts with has no Claude login")
	}
	var claudeState struct {
		HasCompletedOnboarding bool `json:"hasCompletedOnboarding"`
	}
	raw, _ := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err := json.Unmarshal(raw, &claudeState); err != nil || !claudeState.HasCompletedOnboarding {
		t.Errorf("~/.claude.json after the start = %q (%v), want AgentBox's", raw, err)
	}
	if got, _ := os.ReadFile(filepath.Join(home, ".gemini/settings.json")); string(got) != userState {
		t.Errorf("a file the home still had was rewritten on start: %s", got)
	}
}
