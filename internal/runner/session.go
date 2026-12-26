//go:build linux

package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/claudesession"
	"agentbox/internal/poolkey"
	"agentbox/internal/runnerapi"
)

// The AI tool's session lives on the pod's disk, in its user's home
// (~/.claude/projects), and goes with the pod: on the runner that replaces
// a preempted or evicted one, the chat couldn't resume it. So the runner
// keeps the sessions on the hub (hubapi.PoolRunnerSession) after each turn
// (a detached adapter answered a prompt, rpcWatch.ended), every PushEvery,
// and as it stops, beside the work-in-progress push; the next runner of the
// agent brings back the one its Setup names before the chat starts.
//
// The hub can't read them: they are sealed with the key in the Setup, which
// the daemon gives each of the agent's runners and nobody else. A session that
// doesn't open with it — one from before sealing, or that somebody made up or
// changed — isn't brought back: what a chat resumes is the agent's memory of
// what it was told.

// sessionGap is the least time between two saves a turn's end starts: a
// chat taking turns quickly sends its session once in a while, not on every
// answer.
var sessionGap = 30 * time.Second

// sessions is what the runner kept of its agent's sessions.
type sessions struct {
	mu    sync.Mutex       // one save at a time
	kept  map[string]stamp // what the hub has of each session, by ID
	off   bool             // the hub keeps no sessions (an older one)
	ended chan struct{}    // a turn ended: there may be something to keep
}

// stamp is a transcript as it was kept: the same one isn't sent again.
type stamp struct {
	size int64
	mod  time.Time
}

func newSessions() *sessions {
	return &sessions{kept: map[string]stamp{}, ended: make(chan struct{}, 1)}
}

// turnEnded notes that a turn ended, for keepSessions to save; it never
// waits.
func (r *runner) turnEnded() {
	select {
	case r.sessions.ended <- struct{}{}:
	default:
	}
}

// keepSessions saves the sessions after each turn, at most every sessionGap,
// until ctx ends.
func (r *runner) keepSessions(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.sessions.ended:
		}
		if err := r.saveSessions(ctx); err != nil && ctx.Err() == nil {
			r.logf("keeping the AI tool's session on the hub: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(sessionGap):
		}
	}
}

// home is the agent's user's home in the pod; a runner under test runs as
// itself, at home in $HOME.
func (r *runner) home(u runnerapi.User) string {
	if r.cfg.Home != "" {
		return r.cfg.Home
	}
	if os.Geteuid() != 0 {
		if h, err := os.UserHomeDir(); err == nil {
			return h
		}
	}
	return "/home/" + u.Name
}

// sessionDir is where Claude Code keeps the sessions of chats in the
// workspace.
func (r *runner) sessionDir(s runnerapi.Setup) string {
	return filepath.Join(r.home(s.User), ".claude", "projects", claudesession.ProjectDir(r.cfg.Workspace))
}

// saveSessions sends the hub every session in the workspace's session
// directory that changed since it last did. Nothing before the setup.
func (r *runner) saveSessions(ctx context.Context) error {
	r.mu.Lock()
	s := r.setup
	r.mu.Unlock()
	if s == nil {
		return nil
	}
	k := r.sessions
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.off {
		return nil
	}
	if len(s.SessionKey) == 0 {
		r.logf("the daemon is older than encrypted sessions, and gave no key to keep them with: the agent's next runner starts a new one")
		k.off = true
		return nil
	}
	dir := r.sessionDir(*s)
	found, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	var errs []error
	for _, path := range found {
		id := strings.TrimSuffix(filepath.Base(path), ".jsonl")
		fi, err := os.Stat(path)
		if err != nil || !claudesession.ValidID(id) {
			continue
		}
		now := stamp{size: fi.Size(), mod: fi.ModTime()}
		if k.kept[id] == now {
			continue
		}
		data, err := claudesession.Pack(dir, id, r.cfg.Workspace)
		if err != nil {
			errs = append(errs, fmt.Errorf("packing %s: %w", id, err))
			continue
		}
		if data, err = poolkey.SealSession(s.SessionKey, id, data); err != nil {
			return fmt.Errorf("sealing %s: %w", id, err)
		}
		code, _, err := r.hubSession(ctx, http.MethodPut, id, data)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("sending %s: %w", id, err))
		case code == http.StatusNotFound:
			r.logf("the hub keeps no sessions: the agent's next runner starts a new one")
			k.off = true
			return nil
		case code == http.StatusRequestEntityTooLarge:
			// Too big for the hub: not tried again until it changes.
			r.logf("session %s is too big for the hub to keep (%d bytes packed)", id, len(data))
			k.kept[id] = now
		case code != http.StatusNoContent:
			errs = append(errs, fmt.Errorf("sending %s: the hub answered %d", id, code))
		default:
			k.kept[id] = now
			r.logf("kept session %s on the hub (%d bytes packed)", id, len(data))
		}
	}
	return errors.Join(errs...)
}

// restoreSession brings session s.Session back from the hub into the
// workspace's session directory, answering whether it did. One the hub
// doesn't have is no error: the chat starts a new one.
func (r *runner) restoreSession(ctx context.Context, s runnerapi.Setup) (bool, error) {
	if s.Session == "" || len(s.SessionKey) == 0 {
		return false, nil
	}
	if !claudesession.ValidID(s.Session) {
		return false, fmt.Errorf("%q isn't a session ID", s.Session)
	}
	code, data, err := r.hubSession(ctx, http.MethodGet, s.Session, nil)
	switch {
	case err != nil:
		return false, err
	case code == http.StatusNotFound:
		return false, nil
	case code != http.StatusOK:
		return false, fmt.Errorf("the hub answered %d", code)
	}
	if data, err = poolkey.OpenSession(s.SessionKey, s.Session, data); err != nil {
		return false, err
	}
	dir := r.sessionDir(s)
	if err := claudesession.Unpack(data, s.Session, dir, r.cfg.Workspace, func(p string) {
		chown(p, s.User.UID, s.User.GID)
	}); err != nil {
		return false, err
	}
	// What came back is what the hub has: not sent again unless it changes.
	if fi, err := os.Stat(filepath.Join(dir, s.Session+".jsonl")); err == nil {
		r.sessions.mu.Lock()
		r.sessions.kept[s.Session] = stamp{size: fi.Size(), mod: fi.ModTime()}
		r.sessions.mu.Unlock()
	}
	return true, nil
}

// hubSession sends one request about session id to the hub, with the runner
// token, answering its status and body.
func (r *runner) hubSession(ctx context.Context, method, id string, body []byte) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var in io.Reader
	if body != nil {
		in = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.cfg.Hub+hubapi.PoolRunnerSession(id), in)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.claim.RunnerToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	resp, err := r.cfg.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(io.LimitReader(resp.Body, hubapi.PoolSessionMax+1))
	return resp.StatusCode, out, err
}
