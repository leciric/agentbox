package hub

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// What lives for minutes between two requests — a pairing waiting to be
// approved, a sign-in with Microsoft waiting for the browser to come back, an
// MCP pairing's code, an OAuth authorization code — is kept in the database
// (ClusterStore's ephemeral records), not in the process: the next request
// may land on another replica, or on the next version of the hub during a
// rolling upgrade.

// The kinds of ephemeral record.
const (
	ephPairing       = "pairing"        // by code, tagged with the asker's address
	ephPairingSecret = "pairing_secret" // by the secret's hash: the code
	ephEntra         = "entra"          // by state
	ephMCPCode       = "mcp_code"       // by code, tagged with the pairing
	ephOAuthCode     = "oauth_code"     // by the code's hash, tagged with the pairing
)

// pruneEphemeralEvery is how often, at most, expired records are deleted.
const pruneEphemeralEvery = time.Minute

// ephemeral is an ephemeral record decoded, with its value as stored, for
// SwapEphemeral.
type ephemeral[T any] struct {
	v   T
	raw string
}

func getEphemeral[T any](ctx context.Context, store Store, kind, id string, take bool) (ephemeral[T], error) {
	var raw string
	var err error
	if take {
		raw, err = store.TakeEphemeral(ctx, kind, id, time.Now())
	} else {
		raw, err = store.Ephemeral(ctx, kind, id, time.Now())
	}
	if err != nil {
		return ephemeral[T]{}, err
	}
	var out ephemeral[T]
	out.raw = raw
	if err := json.Unmarshal([]byte(raw), &out.v); err != nil {
		return ephemeral[T]{}, err
	}
	return out, nil
}

// putEphemeral stores v, and now and then deletes the records that expired.
func (s *Server) putEphemeral(ctx context.Context, kind, id, tag string, v any, expires time.Time) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	prune := time.Since(s.ephemeralPruned) > pruneEphemeralEvery
	if prune {
		s.ephemeralPruned = time.Now()
	}
	s.mu.Unlock()
	if prune {
		if err := s.Store.PruneEphemeral(ctx, time.Now()); err != nil {
			s.logf("forgetting expired pairings and codes: %v", err)
		}
	}
	return s.Store.PutEphemeral(ctx, kind, id, tag, string(b), expires)
}

// putNewCode stores value(code) under a code new makes, trying another while
// the one it made is taken, and answers the code.
func (s *Server) putNewCode(ctx context.Context, kind, tag string, value func(code string) any, expires time.Time, new func() string) (string, error) {
	for range 20 {
		code := new()
		err := s.putEphemeral(ctx, kind, code, tag, value(code), expires)
		if !errors.Is(err, ErrExists) {
			return code, err
		}
	}
	return "", errors.New("no free code: try again")
}

func swapEphemeral[T any](ctx context.Context, store Store, kind, id string, old ephemeral[T], v T) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return store.SwapEphemeral(ctx, kind, id, old.raw, string(b), time.Now())
}
