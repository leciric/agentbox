package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/credentials"
	"agentbox/internal/image"
	"agentbox/internal/state"
)

func openInternalStore(t *testing.T) *state.Store {
	t.Helper()
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// A chat starts the adapter at the version "Keep Claude Code up to date"
// moved agents to, installing it and Claude Code's own command line first in
// an agent made before, and at the pin when nothing moved it.
func TestTheChatRunsTheVersionAgentsWereMovedTo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	calls := filepath.Join(t.TempDir(), "calls")
	m := &Manager{Creds: credentials.Store{Dir: t.TempDir()}, Store: openInternalStore(t), Runtime: fakeIncus(t, `echo "$*" >>`+calls+`
case "$*" in
  list*) echo '[{"name":"ab-sai-agent-01","status":"Running"}]' ;;
  *"mise where 'npm:@agentclientprotocol/claude-agent-acp@99.0.0'"*|*"mise where 'claude@99.1.0'"*|*"= '99.1.0' ]"*) exit 1 ;;
esac`)}
	m.User.Name = "dev"
	a := claudeAgent("")
	a.Interface = state.InterfaceChat
	start := func() (script, ran string) {
		t.Helper()
		_ = os.Remove(calls)
		cmd, err := m.ChatCommand(ctx, a, func(string) {})
		if err != nil {
			t.Fatal(err)
		}
		out, _ := os.ReadFile(calls)
		return cmd.Args[len(cmd.Args)-1], string(out)
	}

	pinned := image.Pin("npm:@agentclientprotocol/claude-agent-acp")
	if script, ran := start(); !strings.Contains(script, "mise exec '"+pinned+"'") || strings.Contains(ran, "mise use") || strings.Contains(ran, "mise install") {
		t.Errorf("with nothing moved, ran %q and started %q", ran, script)
	}

	for name, v := range map[string]string{"claude": "99.1.0", "npm:@agentclientprotocol/claude-agent-acp": "99.0.0"} {
		if err := m.Store.SetToolVersion(ctx, state.ToolVersion{Name: name, Version: v}); err != nil {
			t.Fatal(err)
		}
	}
	script, ran := start()
	if !strings.Contains(script, "mise exec 'npm:@agentclientprotocol/claude-agent-acp@99.0.0'") {
		t.Errorf("the chat runs %q, not the adapter it was moved to", script)
	}
	// And the adapter runs that Claude Code, not the one its SDK bundles.
	if want := `CLAUDE_CODE_EXECUTABLE="$(mise where 'claude@99.1.0')/claude"`; !strings.Contains(script, want) {
		t.Errorf("the chat runs %q, without %s", script, want)
	}
	for _, want := range []string{"MISE_YES=1 mise install 'npm:@agentclientprotocol/claude-agent-acp@99.0.0'", "MISE_YES=1 mise install 'claude@99.1.0'", "MISE_YES=1 mise use -g 'claude@99.1.0'"} {
		if !strings.Contains(ran, want) {
			t.Errorf("didn't run %q:\n%s", want, ran)
		}
	}
}

// Turned off, the setting puts an agent that was moved past the pin back on
// it: its command line runs the pinned Claude Code again, though the newer
// one is still installed.
func TestTheChatPutsTheCommandLineBackOnThePin(t *testing.T) {
	t.Parallel()
	calls := filepath.Join(t.TempDir(), "calls")
	m := &Manager{Creds: credentials.Store{Dir: t.TempDir()}, Store: openInternalStore(t), Runtime: fakeIncus(t, `echo "$*" >>`+calls+`
case "$*" in
  list*) echo '[{"name":"ab-sai-agent-01","status":"Running"}]' ;;
  *"mise current"*) exit 1 ;;
esac`)}
	m.User.Name = "dev"
	a := claudeAgent("")
	a.Interface = state.InterfaceChat
	if _, err := m.ChatCommand(context.Background(), a, func(string) {}); err != nil {
		t.Fatal(err)
	}
	ran, _ := os.ReadFile(calls)
	if want := "MISE_YES=1 mise use -g '" + image.Pin("claude") + "'"; !strings.Contains(string(ran), want) {
		t.Errorf("didn't run %q:\n%s", want, ran)
	}
}

// Claude Code's adapter runs with node's memory flags wherever mise put it,
// with the NODE_PATH its bin would have set, and as its bin otherwise.
func TestClaudesAdapterRunsWithNodesMemoryFlags(t *testing.T) {
	t.Parallel()
	const entry = "@agentclientprotocol/claude-agent-acp/dist/index.js"
	flags := strings.Join(claudeAdapterNode, " ")
	for _, tc := range []struct {
		name, layout string
		want         func(install string) string
	}{
		{"node_modules", "node_modules/", func(d string) string {
			return "node " + flags + " " + d + "/node_modules/" + entry + " NODE_PATH=" + d + "/node_modules:" + d + "/node_modules/.mise/node_modules"
		}},
		{"lib/node_modules", "lib/node_modules/", func(d string) string {
			return "node " + flags + " " + d + "/lib/node_modules/" + entry + " NODE_PATH="
		}},
		{"neither", "", func(string) string { return "the bin" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bin, install := t.TempDir(), t.TempDir()
			writeExec(t, filepath.Join(bin, "mise"), "#!/bin/sh\n[ \"$1\" = where ] && echo "+install+"\n")
			writeExec(t, filepath.Join(bin, "node"), "#!/bin/sh\necho node \"$@\" NODE_PATH=$NODE_PATH\n")
			writeExec(t, filepath.Join(bin, ChatAdapters["claude"].Command), "#!/bin/sh\necho the bin\n")
			if tc.layout != "" {
				writeExec(t, filepath.Join(install, tc.layout, entry), "")
			}
			cmd := exec.Command("sh", "-c", claudeAdapterCommand("npm:@agentclientprotocol/claude-agent-acp@1.0.0"))
			cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
			out, err := cmd.CombinedOutput()
			if got := strings.TrimSpace(string(out)); err != nil || got != tc.want(install) {
				t.Errorf("ran %q (%v), want %q", got, err, tc.want(install))
			}
		})
	}
}
