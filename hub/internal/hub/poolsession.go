package hub

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"agentbox/hubapi"
)

// A pool agent's AI tool keeps its session on its runner pod's disk, which
// goes with the pod: a Spot node preempted, a pod evicted or drained. The
// runner saves the session here after each turn and as it stops, and the
// agent's next runner fetches it back before the chat resumes
// (hubapi.PoolRunnerSession). The hub keeps it because the runner always
// reaches the hub — while its daemon is closed too; the repository (beside the
// work-in-progress ref) would put it in the repository's history for good.
//
// The hub can't read it: the runner encrypts it first, with a key only the
// agent's daemon and runners have (internal/poolkey), and one that doesn't
// say it is encrypted (hubapi.PoolSessionSealed) isn't kept. Those kept in the
// clear before that, in the table pool_sessions, are deleted.
//
// Sessions are an agent's, which the hub knows as its pool token's
// repository and branch, the placement's: a runner reaches only those of
// the placement its runner token is for.

// PoolSession is one session the hub keeps.
type PoolSession struct {
	TokenID, Repo, Branch, ID string
	Data                      []byte
	SavedAt                   time.Time
}

// PoolSessionStore keeps pool agents' sessions.
type PoolSessionStore interface {
	// SavePoolSession keeps s, replacing the one with its ID, and forgets
	// the agent's sessions past the keep latest.
	SavePoolSession(ctx context.Context, s PoolSession, keep int) error
	// PoolSession is one, or ErrNotFound.
	PoolSession(ctx context.Context, tokenID, repo, branch, id string) (PoolSession, error)
	// PrunePoolSessions forgets the sessions saved before a time, and any in
	// the clear, which an older version of the hub kept.
	PrunePoolSessions(ctx context.Context, before time.Time) error
}

// keepPoolSessions is how long a session nobody saved again is kept: an
// agent stopped longer than this starts a new one.
const keepPoolSessions = 30 * 24 * time.Hour

func (s *SQLStore) SavePoolSession(ctx context.Context, ps PoolSession, keep int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO pool_sealed_sessions (token_id, repo, branch, id, data, size, saved_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (token_id, repo, branch, id) DO UPDATE SET data = excluded.data, size = excluded.size, saved_at = excluded.saved_at`),
		ps.TokenID, ps.Repo, ps.Branch, ps.ID, ps.Data, len(ps.Data), millis(ps.SavedAt)); err != nil {
		return err
	}
	if keep > 0 {
		if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM pool_sealed_sessions WHERE token_id = ? AND repo = ? AND branch = ? AND id NOT IN (
			SELECT id FROM pool_sealed_sessions WHERE token_id = ? AND repo = ? AND branch = ? ORDER BY saved_at DESC, id LIMIT ?)`),
			ps.TokenID, ps.Repo, ps.Branch, ps.TokenID, ps.Repo, ps.Branch, keep); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLStore) PoolSession(ctx context.Context, tokenID, repo, branch, id string) (PoolSession, error) {
	out := PoolSession{TokenID: tokenID, Repo: repo, Branch: branch, ID: id}
	var saved int64
	err := s.queryRow(ctx, `SELECT data, saved_at FROM pool_sealed_sessions WHERE token_id = ? AND repo = ? AND branch = ? AND id = ?`,
		tokenID, repo, branch, id).Scan(&out.Data, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		return PoolSession{}, ErrNotFound
	}
	out.SavedAt = fromMillis(saved)
	return out, err
}

func (s *SQLStore) PrunePoolSessions(ctx context.Context, before time.Time) error {
	_, err := s.exec(ctx, `DELETE FROM pool_sealed_sessions WHERE saved_at < ?`, millis(before))
	if _, cerr := s.exec(ctx, `DELETE FROM pool_sessions`); err == nil {
		err = cerr
	}
	return err
}

// runnerSession keeps (PUT) or answers (GET) one session of the agent of a
// runner's placement (hubapi.PoolRunnerSession).
func (s *Server) runnerSession(w http.ResponseWriter, r *http.Request) error {
	token := bearer(r)
	if !strings.HasPrefix(token, hubapi.RunnerTokenPrefix) {
		return httpError{http.StatusUnauthorized, "send the runner token your claim answered"}
	}
	p, err := s.Store.PlacementByRunner(r.Context(), hashToken(token))
	if errors.Is(err, ErrNotFound) {
		return httpError{http.StatusUnauthorized, "unknown runner token"}
	} else if err != nil {
		return err
	}
	id := r.PathValue("id")
	if !validSessionID(id) {
		return httpError{http.StatusBadRequest, "a session ID is letters, digits, - and _"}
	}
	if r.Method == http.MethodGet {
		ps, err := s.Store.PoolSession(r.Context(), p.TokenID, p.Repo, p.Branch, id)
		if errors.Is(err, ErrNotFound) {
			return httpError{http.StatusNotFound, "no session " + id + " is kept for this agent"}
		} else if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(ps.Data)
		return nil
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, hubapi.PoolSessionMax))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return httpError{http.StatusRequestEntityTooLarge, fmt.Sprintf("a session is at most %d bytes packed", hubapi.PoolSessionMax)}
	} else if err != nil {
		return err
	}
	if len(data) == 0 {
		return httpError{http.StatusBadRequest, "the session is empty"}
	}
	if !bytes.HasPrefix(data, []byte(hubapi.PoolSessionSealed)) {
		// 404, which a runner older than sealing takes for a hub that keeps
		// no sessions: it stops sending them.
		return httpError{http.StatusNotFound, "this hub keeps only encrypted sessions: the pool needs a newer runner image"}
	}
	if err := s.Store.SavePoolSession(r.Context(), PoolSession{
		TokenID: p.TokenID, Repo: p.Repo, Branch: p.Branch, ID: id, Data: data, SavedAt: time.Now(),
	}, hubapi.PoolSessionsKept); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// validSessionID is claudesession.ValidID, which the hub can't import.
func validSessionID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	return strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") == ""
}
