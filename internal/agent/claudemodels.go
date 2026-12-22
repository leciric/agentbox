package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/shim"
)

// claudeModelsTimeout bounds asking Claude Code for its model menu.
const claudeModelsTimeout = 2 * time.Minute

// ClaudeMenuVersion names what decides the menu ClaudeModels reads: the
// versions of Claude Code and of its adapter that project chats run on this
// machine. It is "" when there is nothing to ask: AgentBox installed neither
// yet, which the first project chat does; they are behind the versions agents
// run, so asking would download them; or agents have no Claude login.
func (m *Manager) ClaudeMenuVersion(ctx context.Context) string {
	adapter := m.npmVersion(strings.TrimPrefix(ChatAdapters["claude"].Package, "npm:"))
	if adapter == "" || m.LeadToolsBehind(ctx, "claude") {
		return ""
	}
	if token, err := m.Creds.ClaudeToken(""); err != nil || token == "" {
		return ""
	}
	return m.claudeVersion(ctx) + " " + adapter
}

// ClaudeModels asks the Claude Code project chats run which models the default
// account's menu lists: it starts its adapter in a throwaway home holding only
// the login, and reads the menu of a new session. Nothing is sent to a model,
// so it spends no tokens.
func (m *Manager) ClaudeModels(ctx context.Context) ([]api.ChatOptionChoice, error) {
	token, err := m.Creds.ClaudeToken("")
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("agents have no Claude login")
	}
	ctx, cancel := context.WithTimeout(ctx, claudeModelsTimeout)
	defer cancel()
	quiet := func(string) {}
	claude, err := m.ensureClaude(ctx, quiet)
	if err != nil {
		return nil, err
	}
	adapter, err := m.ensureAdapter(ctx, quiet)
	if err != nil {
		return nil, err
	}
	nodeBin, err := m.ensureNode(ctx, quiet)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.Creds.Dir, 0o700); err != nil {
		return nil, err
	}
	home, err := os.MkdirTemp(m.Creds.Dir, ".claude-models-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(home) }()
	command, args := hostTools{Adapter: adapter, Node: nodeBin + "/node"}.command()
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = home
	// Nothing of this machine's but its PATH, so no login or setting of the
	// user's stands in for the account's.
	cmd.Env = append([]string{
		"HOME=" + home,
		"PATH=" + nodeBin + string(os.PathListSeparator) + shim.WithoutShims(os.Getenv("PATH")),
		"LANG=C.UTF-8", claudeEntrypoint,
		"CLAUDE_CODE_EXECUTABLE=" + claude, "CLAUDE_CODE_OAUTH_TOKEN=" + token,
	}, toolEnv()...)
	// A group of its own: Claude Code is the adapter's child, and one that
	// outlived it would write into the home again after it is removed.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	stop := func() {
		_ = stdin.Close()
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}
	choices, err := claudeMenuOf(ctx, acp.NewConn(stdout, stdin, quietClient{}), home)
	stop()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, tail(stderr.String()))
	}
	return choices, nil
}

// claudeMenuOf starts a session over conn and reads its model menu.
func claudeMenuOf(ctx context.Context, conn *acp.Conn, cwd string) ([]api.ChatOptionChoice, error) {
	var init acp.InitializeResponse
	if err := conn.Call(ctx, acp.MethodInitialize, acp.InitializeRequest{ProtocolVersion: acp.ProtocolVersion}, &init); err != nil {
		return nil, err
	}
	var session acp.SessionResponse
	if err := conn.Call(ctx, acp.MethodSessionNew, acp.NewSessionRequest{Cwd: cwd, McpServers: []acp.McpServer{}}, &session); err != nil {
		return nil, err
	}
	var out []api.ChatOptionChoice
	for _, o := range session.ConfigOptions {
		if o.Category == "model" {
			for _, c := range o.Choices {
				out = append(out, api.ChatOptionChoice{Value: c.Value, Name: c.Name, Description: c.Description, Group: c.Group, Kind: c.Kind})
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("the session listed no models")
	}
	return out, nil
}
