package daemon

import (
	"context"
	"errors"
	"net/http"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Keeping state.db small: past agents' tool calls and thoughts are compressed
// (state's chatpack.go), losing nothing, and what that and deleting free goes
// back to the disk (state's reclaim.go). Both go a little at a time, and
// slower while an agent works. A daemon that stops goes on where it left off.
// Rebuilding a database that can't give space back is only ever the user's
// doing.

const (
	// packDelay holds the first pass back after the daemon starts, past the
	// agents' own starts, and packEvery is how often it looks again.
	packDelay = 5 * time.Minute
	packEvery = time.Hour
	// packAfter is how long an agent has been archived before its chat is
	// compressed: most of those restored are within hours.
	packAfter = 24 * time.Hour
	// packPause is the least time between two steps, and packPauseBusy
	// between two while an agent works. A step takes some 10 milliseconds, of
	// which the write lock is held for half.
	packPause     = 50 * time.Millisecond
	packPauseBusy = 2 * time.Second
	// A step that took packSlow found the disk busy: its commit waits for the
	// disk now and then, as anybody's does, and holds the lock meanwhile, for
	// seconds when builds write a lot. The disk is then left alone for
	// packPauseSlow.
	packSlow      = 250 * time.Millisecond
	packPauseSlow = time.Minute
)

func (s *Server) runPackChats(ctx context.Context) {
	wait := time.NewTimer(packDelay)
	defer wait.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wait.C:
		}
		s.packChats(ctx, time.Now(), func(took time.Duration) error { return s.packYield(ctx, took) })
		wait.Reset(packEvery)
	}
}

// packYield waits between two steps.
func (s *Server) packYield(ctx context.Context, took time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(packWait(took, s.anyWorking(ctx))):
		return nil
	}
}

// packWait is how long to wait after a step: four times what it took, at
// least, so that this never has more than a fifth of a core or of the lock.
func packWait(took time.Duration, working bool) time.Duration {
	wait := max(packPause, 4*took)
	if working {
		wait = max(wait, packPauseBusy)
	}
	if took >= packSlow {
		wait = max(wait, packPauseSlow)
	}
	return wait
}

// anyWorking says whether any project's agent or lead is in a turn.
func (s *Server) anyWorking(ctx context.Context) bool {
	agents, err := s.store.Agents(ctx, "")
	if err != nil {
		return true
	}
	for _, a := range agents {
		if s.chatWorking(a.Ref()) {
			return true
		}
	}
	return false
}

// packChats does one pass, as of now.
func (s *Server) packChats(ctx context.Context, now time.Time, yield func(took time.Duration) error) {
	chats, err := s.store.ChatsToPack(ctx, now.Add(-packAfter))
	if err != nil {
		s.logf("compressing past agents' chats: %v", err)
		return
	}
	var total state.PackResult
	for _, c := range chats {
		res, err := s.store.PackChat(ctx, c, yield)
		total.Items += res.Items
		total.Before += res.Before
		total.After += res.After
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.logf("compressing %s/%s's chat: %v; trying again later", c.Project, c.Agent, err)
		}
	}
	if total.Items > 0 {
		s.logf("compressed %d tool calls and thoughts of past agents, %d KB to %d KB", total.Items, total.Before>>10, total.After>>10)
	}
	given, err := s.store.GiveBackSpace(ctx, yield)
	if err != nil && ctx.Err() == nil {
		s.logf("giving state.db's free space back: %v", err)
	}
	if given > 0 {
		s.logf("state.db gave %d KB back to the disk", given>>10)
		s.trim.Kick()
	}
}

// databaseSpace is GET /v1/usage/disk/database.
func (s *Server) databaseSpace(w http.ResponseWriter, r *http.Request) error {
	sp, err := s.store.Space(r.Context())
	if err != nil {
		return err
	}
	packed, left, err := s.store.PackedChats(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, api.DatabaseSpace{
		Bytes: sp.Bytes, Free: sp.Free, Needed: sp.Needed, Available: sp.Available,
		GivesBack: sp.Itself, Compressed: packed, ToCompress: left, Reclaiming: s.store.Reclaiming(),
	})
}

// reclaimDatabase is POST /v1/usage/disk/database/reclaim. It answers when the
// database is rebuilt, and an app that goes away meanwhile doesn't stop it: it
// would only have to be done again.
func (s *Server) reclaimDatabase(w http.ResponseWriter, r *http.Request) error {
	start := time.Now()
	s.logf("rebuilding state.db, which the user asked for: nothing is written until it is done")
	before, after, err := s.store.Reclaim(context.WithoutCancel(r.Context()))
	var room state.NoRoomError
	if errors.Is(err, state.ErrReclaiming) || errors.As(err, &room) {
		return writeJSON(w, http.StatusConflict, api.Error{Error: err.Error()})
	}
	if err != nil {
		s.logf("rebuilding state.db: %v", err)
		return err
	}
	s.logf("rebuilt state.db in %s: %d KB to %d KB", time.Since(start).Round(time.Millisecond), before>>10, after>>10)
	s.trim.Kick()
	return writeJSON(w, http.StatusOK, api.DatabaseReclaimed{Before: before, After: after})
}
