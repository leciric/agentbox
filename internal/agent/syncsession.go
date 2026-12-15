package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agentbox/internal/claudesession"
	"agentbox/internal/state"
)

// MaxSyncSession is the largest packed session computer sync carries: a
// larger one stays behind, and a computer carrying the agent on starts a new
// session told the conversation, as a move does when its session can't come.
const MaxSyncSession = 64 << 20

// ErrNoSession is an agent whose AI tool's session can't be packed: none yet,
// a tool whose sessions AgentBox doesn't know how to carry, or a pool agent,
// whose runner keeps its own on the hub.
var ErrNoSession = errors.New("no session to carry")

// PackedSession is an agent's AI tool session as computer sync carries it
// with the agent's record, for another computer to resume.
type PackedSession struct {
	// Tool is the agent's AI tool (claude, codex) and ID the session's.
	Tool string `json:"tool"`
	ID   string `json:"id"`
	// Cwd is the worktree the session ran in, which the other computer
	// rewrites to its own (claudesession.Unpack does for Claude Code).
	Cwd string `json:"cwd"`
	// Data is a gzipped tar: for Claude Code what claudesession.Pack makes
	// (its transcript and the directory beside it); for Codex the rollout
	// file, under its path relative to ~/.codex/sessions.
	Data []byte `json:"data"`
}

// PackSession copies a's AI tool session out of its machine and packs it.
// Claude Code keeps it under ~/.claude/projects, Codex its rollout under
// ~/.codex/sessions/YYYY/MM/DD/rollout-…-<id>.jsonl.
func (m *Manager) PackSession(ctx context.Context, a state.Agent) (PackedSession, error) {
	if _, ok := PoolOf(a); ok || a.IsLead() || a.Instance == "" {
		return PackedSession{}, ErrNoSession
	}
	c, err := m.Store.Chat(ctx, a.Project, a.Name)
	if err != nil || c.SessionID == "" {
		return PackedSession{}, ErrNoSession
	}
	out := PackedSession{Tool: a.AI, ID: c.SessionID, Cwd: a.Worktree}
	tmp, err := os.MkdirTemp("", "agentbox-sync-session-")
	if err != nil {
		return out, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	home := "/home/" + m.User.Name
	switch a.AI {
	case "claude":
		if !claudesession.ValidID(c.SessionID) {
			return out, fmt.Errorf("its session ID %q isn't one", c.SessionID)
		}
		if err := m.localRuntime().PullDir(ctx, a.Instance, home+"/.claude/projects", tmp); err != nil {
			return out, fmt.Errorf("copying its sessions out: %w", err)
		}
		found, _ := filepath.Glob(filepath.Join(tmp, "projects", "*", c.SessionID+".jsonl"))
		if len(found) == 0 {
			return out, ErrNoSession
		}
		out.Data, err = claudesession.Pack(filepath.Dir(found[0]), c.SessionID, a.Worktree)
	case "codex":
		if strings.ContainsAny(c.SessionID, "/\\*?[") {
			return out, fmt.Errorf("its session ID %q isn't one", c.SessionID)
		}
		if err := m.localRuntime().PullDir(ctx, a.Instance, home+"/.codex/sessions", tmp); err != nil {
			return out, fmt.Errorf("copying its sessions out: %w", err)
		}
		root := filepath.Join(tmp, "sessions")
		found, _ := filepath.Glob(filepath.Join(root, "*", "*", "*", "rollout-*"+c.SessionID+".jsonl"))
		if len(found) == 0 {
			return out, ErrNoSession
		}
		out.Data, err = packFiles(root, found[len(found)-1])
	default:
		return out, ErrNoSession
	}
	if err != nil {
		return out, err
	}
	if len(out.Data) > MaxSyncSession {
		return out, fmt.Errorf("its session is %d MB packed, more than computer sync carries", len(out.Data)>>20)
	}
	return out, nil
}

// packFiles is a gzipped tar of files, named by their paths under root.
func packFiles(root string, files ...string) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, f)
		if err != nil {
			return nil, err
		}
		if err := tw.WriteHeader(&tar.Header{Name: filepath.ToSlash(rel), Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
