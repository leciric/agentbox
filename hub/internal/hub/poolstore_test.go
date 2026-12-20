package hub

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"agentbox/hubapi"
)

func TestPoolStoreTokens(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		user, secret, err := NewPoolToken(ctx, s, hubapi.PoolTokenUser, " ana-laptop ", "usr_1")
		if err != nil {
			t.Fatal(err)
		}
		if user.Label != "ana-laptop" || len(secret) < 40 || secret[:len(hubapi.PoolTokenPrefix)] != hubapi.PoolTokenPrefix {
			t.Fatalf("pool token = %+v, %q", user, secret)
		}
		runners, runnerSecret, err := NewPoolToken(ctx, s, hubapi.PoolTokenRunner, "", "")
		if err != nil || runners.Label != "runners" || runnerSecret[:len(hubapi.RunnerSecretPrefix)] != hubapi.RunnerSecretPrefix {
			t.Fatalf("runner secret = %+v, %q, %v", runners, runnerSecret, err)
		}
		if _, _, err := NewPoolToken(ctx, s, hubapi.PoolTokenUser, "", ""); err == nil {
			t.Error("a pool token with no label was made")
		}
		if _, _, err := NewPoolToken(ctx, s, "admin", "x", ""); err == nil {
			t.Error("a token of another kind was made")
		}

		got, err := s.PoolTokenByHash(ctx, hashToken(secret))
		if err != nil || got.ID != user.ID || got.Kind != hubapi.PoolTokenUser || got.CreatedBy != "usr_1" {
			t.Fatalf("by hash = %+v, %v", got, err)
		}
		used := time.Now().UTC().Truncate(time.Millisecond)
		if err := s.TouchPoolToken(ctx, user.ID, used); err != nil {
			t.Fatal(err)
		}
		all, err := s.PoolTokens(ctx)
		if err != nil || len(all) != 2 {
			t.Fatalf("tokens = %+v, %v", all, err)
		}
		for _, x := range all {
			if x.ID == user.ID && !x.LastUsedAt.Equal(used) || x.ID == runners.ID && !x.LastUsedAt.IsZero() {
				t.Errorf("token = %+v", x)
			}
		}
		if err := s.DeletePoolToken(ctx, user.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PoolTokenByHash(ctx, hashToken(secret)); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted token: %v", err)
		}
		if err := s.DeletePoolToken(ctx, user.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("deleting it again: %v", err)
		}
	})
}

// queue adds a placement of token with the key key.
func queue(t *testing.T, s Store, token, key string) Placement {
	t.Helper()
	p, created, err := s.CreatePlacement(context.Background(), Placement{
		ID: newID("plc_"), Pool: hubapi.PoolDefault, TokenID: token, IdempotencyKey: key, Label: "agentbox/" + key,
		Repo: "https://github.com/o/r.git", Branch: "agentbox/" + key, Ref: "refs/agentbox/tmp/" + key, Commit: "abc", CreatedAt: time.Now(),
	})
	if err != nil || !created {
		t.Fatalf("queueing %s: %v (created %v)", key, err, created)
	}
	return p
}

func TestPoolStoreQueue(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		a := queue(t, s, "tok_a", "one")
		if a.Status != hubapi.PoolQueued || a.Ref != "refs/agentbox/tmp/one" || a.Commit != "abc" || a.Seq == 0 {
			t.Fatalf("queued = %+v", a)
		}
		again, created, err := s.CreatePlacement(ctx, Placement{Pool: hubapi.PoolDefault, ID: newID("plc_"), TokenID: "tok_a", IdempotencyKey: "one", Repo: "x", Branch: "y", CreatedAt: time.Now()})
		if err != nil || created || again.ID != a.ID || again.Repo != a.Repo {
			t.Fatalf("the same key again = %+v, %v, %v", again, created, err)
		}
		b := queue(t, s, "tok_b", "one") // the same key from another token
		c := queue(t, s, "tok_a", "two")
		for i, p := range []Placement{a, b, c} {
			if n, err := s.QueuePosition(ctx, hubapi.PoolDefault, p.Seq); err != nil || n != i+1 {
				t.Errorf("position of %s = %d, %v; want %d", p.IdempotencyKey, n, err, i+1)
			}
		}
		if n, err := s.CountQueued(ctx, hubapi.PoolDefault); err != nil || n != 3 {
			t.Fatalf("queued = %d, %v", n, err)
		}

		// Claims take the oldest first.
		now := time.Now().UTC().Truncate(time.Millisecond)
		got, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: hubapi.PoolDefault, Runner: "pod-1", Version: "1.0", Arch: "arm64", Node: "node-x", RunnerTokenHash: "hash-1", Now: now})
		if err != nil || got.RunnerNode != "node-x" || got.ID != a.ID || got.Status != hubapi.PoolClaimed || got.Runner != "pod-1" || got.RunnerArch != "arm64" || !got.ClaimedAt.Equal(now) {
			t.Fatalf("claim = %+v, %v", got, err)
		}
		if p, err := s.PlacementByRunner(ctx, "hash-1"); err != nil || p.ID != a.ID || p.RunnerNode != "node-x" {
			t.Fatalf("by runner = %+v, %v", p, err)
		}
		// Only claimed placements whose runner said its node are listed.
		if nodes, err := s.ClaimedRunners(ctx); err != nil || len(nodes) != 1 || nodes[a.ID] != (ClaimedRunner{Pool: hubapi.PoolDefault, Node: "node-x"}) {
			t.Fatalf("claimed nodes = %v, %v", nodes, err)
		}
		if _, err := s.PlacementByRunner(ctx, ""); !errors.Is(err, ErrNotFound) {
			t.Errorf("by no runner token: %v", err)
		}
		if n, _ := s.QueuePosition(ctx, hubapi.PoolDefault, b.Seq); n != 1 {
			t.Errorf("b moved up to %d", n)
		}
		if err := s.PlacementConnected(ctx, a.ID, now); err != nil {
			t.Fatal(err)
		}

		// Ending: queued is cancelled, claimed released, ended stays.
		ended, err := s.EndPlacement(ctx, b.ID, now)
		if err != nil || ended.Status != hubapi.PoolCancelled || !ended.EndedAt.Equal(now) {
			t.Fatalf("ending a queued one = %+v, %v", ended, err)
		}
		if ended, err = s.EndPlacement(ctx, a.ID, now); err != nil || ended.Status != hubapi.PoolReleased {
			t.Fatalf("ending a claimed one = %+v, %v", ended, err)
		}
		if ended, err = s.EndPlacement(ctx, a.ID, now.Add(time.Hour)); err != nil || ended.Status != hubapi.PoolReleased || !ended.EndedAt.Equal(now) {
			t.Fatalf("ending it again = %+v, %v", ended, err)
		}
		if err := s.PlacementConnected(ctx, a.ID, now); !errors.Is(err, ErrNotFound) {
			t.Errorf("connecting to a released one: %v", err)
		}
		if _, err := s.EndPlacement(ctx, "plc_nope", now); !errors.Is(err, ErrNotFound) {
			t.Errorf("ending none: %v", err)
		}
		if got, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: hubapi.PoolDefault, Runner: "pod-2", RunnerTokenHash: "hash-2", Now: now}); err != nil || got.ID != c.ID {
			t.Fatalf("second claim = %+v, %v", got, err)
		}
		if _, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: hubapi.PoolDefault, Runner: "pod-3", RunnerTokenHash: "hash-3", Now: now}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("a claim with nothing queued: %v", err)
		}

		// A token's placements end with it.
		d := queue(t, s, "tok_a", "three")
		ids, err := s.EndTokenPlacements(ctx, "tok_a", now)
		sort.Strings(ids)
		want := []string{c.ID, d.ID}
		sort.Strings(want)
		if err != nil || fmt.Sprint(ids) != fmt.Sprint(want) {
			t.Fatalf("ended %v, %v; want %v", ids, err, want)
		}
		if p, _ := s.Placement(ctx, c.ID); p.Status != hubapi.PoolReleased {
			t.Errorf("claimed c is %s", p.Status)
		}
		if p, _ := s.Placement(ctx, d.ID); p.Status != hubapi.PoolCancelled {
			t.Errorf("queued d is %s", p.Status)
		}

		// The admin's queue: what hasn't ended, and what ended since.
		if err := s.CreatePoolToken(ctx, PoolToken{ID: "tok_b", Kind: hubapi.PoolTokenUser, Label: "bo", TokenHash: "h", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		e := queue(t, s, "tok_b", "four")
		list, err := s.PoolQueue(ctx, now.Add(time.Minute))
		if err != nil || len(list) != 1 || list[0].ID != e.ID || list[0].TokenLabel != "bo" {
			t.Fatalf("queue = %+v, %v", list, err)
		}
		if list, _ = s.PoolQueue(ctx, now); len(list) != 5 || list[0].ID != a.ID || list[0].TokenLabel != "" {
			t.Fatalf("queue with the ended = %+v", list)
		}
		if err := s.PrunePlacements(ctx, now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if list, _ = s.PoolQueue(ctx, time.Time{}); len(list) != 1 {
			t.Fatalf("after pruning = %+v", list)
		}
	})
}

func TestPoolStoreRequeuesClaimsThatNeverConnected(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		a := queue(t, s, "tok", "a")
		b := queue(t, s, "tok", "b")
		now := time.Now()
		if _, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: hubapi.PoolDefault, Runner: "pod-1", RunnerTokenHash: "hash-1", Now: now}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: hubapi.PoolDefault, Runner: "pod-2", RunnerTokenHash: "hash-2", Now: now}); err != nil {
			t.Fatal(err)
		}
		if err := s.PlacementConnected(ctx, b.ID, now); err != nil {
			t.Fatal(err)
		}
		// Not stale yet: nothing moves.
		if n, err := s.RequeueClaims(ctx, now.Add(-time.Minute), now, 3, "gone"); err != nil || n != 0 {
			t.Fatalf("requeued %d, %v", n, err)
		}
		// a's runner never connected; b's did, and stays.
		for attempt := 1; attempt <= 2; attempt++ {
			if n, err := s.RequeueClaims(ctx, now.Add(time.Second), now, 3, "gone"); err != nil || n != 1 {
				t.Fatalf("attempt %d: requeued %d, %v", attempt, n, err)
			}
			p, _ := s.Placement(ctx, a.ID)
			if p.Status != hubapi.PoolQueued || p.Attempts != attempt || p.Runner != "" || p.RunnerTokenHash != "" || p.Seq != a.Seq {
				t.Fatalf("attempt %d: a = %+v", attempt, p)
			}
			if _, err := s.PlacementByRunner(ctx, fmt.Sprintf("hash-%d", 2*attempt-1)); !errors.Is(err, ErrNotFound) {
				t.Fatalf("the old runner token still finds it: %v", err)
			}
			c := queue(t, s, "tok", fmt.Sprintf("later-%d", attempt))
			// It keeps its place, ahead of what was queued since.
			got, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: hubapi.PoolDefault, Runner: "pod", RunnerTokenHash: fmt.Sprintf("hash-%d", 2*attempt+1), Now: now})
			if err != nil || got.ID != a.ID {
				t.Fatalf("attempt %d: claimed %+v, %v", attempt, got, err)
			}
			if _, err := s.EndPlacement(ctx, c.ID, now); err != nil {
				t.Fatal(err)
			}
		}
		// The third runner that doesn't connect fails it.
		if n, err := s.RequeueClaims(ctx, now.Add(time.Second), now, 3, "three runners and none connected"); err != nil || n != 0 {
			t.Fatalf("third: requeued %d, %v", n, err)
		}
		p, _ := s.Placement(ctx, a.ID)
		if p.Status != hubapi.PoolFailed || p.Error != "three runners and none connected" || p.EndedAt.IsZero() || p.Attempts != 3 {
			t.Fatalf("a = %+v", p)
		}
		if p, _ := s.Placement(ctx, b.ID); p.Status != hubapi.PoolClaimed || p.Attempts != 0 {
			t.Fatalf("b = %+v", p)
		}
	})
}

// TestPoolStoreClaimsAtOnce has as many runners as placements claim at the
// same moment, on as many connections as the database allows: each runner
// gets one, and no two the same. Without SKIP LOCKED on Postgres, the runners
// that lose the race for the oldest row would find nothing to claim.
func TestPoolStoreClaimsAtOnce(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		const n = 16
		for round := range 5 {
			for i := range n {
				queue(t, s, "tok", fmt.Sprintf("%d-%d", round, i))
			}
			var mu sync.Mutex
			claimed := map[string]string{}
			start := make(chan struct{})
			var wg sync.WaitGroup
			errs := make(chan error, n)
			for r := range n {
				wg.Add(1)
				go func() {
					defer wg.Done()
					runner := fmt.Sprintf("pod-%d-%d", round, r)
					<-start
					p, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: hubapi.PoolDefault, Runner: runner, RunnerTokenHash: "hash-" + runner, Now: time.Now()})
					if err != nil {
						errs <- fmt.Errorf("%s: %w", runner, err)
						return
					}
					mu.Lock()
					defer mu.Unlock()
					if other, ok := claimed[p.ID]; ok {
						errs <- fmt.Errorf("%s was claimed by %s and %s", p.ID, other, runner)
					}
					claimed[p.ID] = runner
				}()
			}
			close(start)
			wg.Wait()
			close(errs)
			for err := range errs {
				t.Errorf("round %d: %v", round, err)
			}
			if len(claimed) != n {
				t.Fatalf("round %d: claimed %d placements, want %d", round, len(claimed), n)
			}
		}
		if q, _ := s.CountQueued(ctx, hubapi.PoolDefault); q != 0 {
			t.Fatalf("%d still queued", q)
		}
	})
}

func TestPoolStoreCountsAndHistory(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Millisecond)
		if c, err := s.PoolCounts(ctx, "", now, now); err != nil || c != (PoolCounts{}) {
			t.Fatalf("counts of nothing = %+v, %v", c, err)
		}
		if err := s.CreatePoolToken(ctx, PoolToken{ID: "tok_a", Kind: hubapi.PoolTokenUser, Label: "Ana-Laptop", TokenHash: "ha", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		// released (a), cancelled (b), failed (c), claimed (d), queued (e, f).
		a, b, c := queue(t, s, "tok_a", "alpha"), queue(t, s, "tok_b", "beta"), queue(t, s, "tok_b", "gamma_1")
		if _, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: hubapi.PoolDefault, Runner: "pod-a", Version: "1.0", Arch: "amd64", Node: "", RunnerTokenHash: "ha1", Now: now}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.EndPlacement(ctx, a.ID, now.Add(-2*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.EndPlacement(ctx, b.ID, now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: hubapi.PoolDefault, Runner: "pod-c", RunnerTokenHash: "hc1", Now: now.Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RequeueClaims(ctx, now, now.Add(-30*time.Minute), 1, "no runner connected"); err != nil {
			t.Fatal(err)
		}
		d := queue(t, s, "tok_a", "delta")
		if _, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: hubapi.PoolDefault, Runner: "pod-d", RunnerTokenHash: "hd1", Now: now}); err != nil {
			t.Fatal(err)
		}
		queue(t, s, "tok_a", "epsilon")
		queue(t, s, "tok_a", "zeta")

		got, err := s.PoolCounts(ctx, "", now.Add(time.Minute), now.Add(-90*time.Minute))
		want := PoolCounts{Queued: 2, Waiting: 2, Claimed: 1, Released: 0, Cancelled: 1, Failed: 1}
		if err != nil || got != want {
			t.Fatalf("counts = %+v, %v; want %+v", got, err, want)
		}
		if got, _ = s.PoolCounts(ctx, "", now.Add(-time.Hour), time.Time{}); got.Waiting != 0 || got.Released != 1 {
			t.Errorf("counts since ever = %+v", got)
		}

		ids := func(list []QueuedPlacement) string {
			var out []string
			for _, p := range list {
				out = append(out, p.ID)
			}
			return fmt.Sprint(out)
		}
		list, total, err := s.PoolHistory(ctx, PoolHistoryFilter{})
		if err != nil || total != 3 || ids(list) != fmt.Sprint([]string{c.ID, b.ID, a.ID}) {
			t.Fatalf("history = %s (%d), %v", ids(list), total, err)
		}
		if list[2].TokenLabel != "Ana-Laptop" || list[0].Error != "no runner connected" || list[2].Runner != "pod-a" {
			t.Errorf("history entries = %+v", list)
		}
		for _, tc := range []struct {
			f     PoolHistoryFilter
			want  []string
			total int
		}{
			{PoolHistoryFilter{Status: hubapi.PoolFailed}, []string{c.ID}, 1},
			{PoolHistoryFilter{Query: "ana-LAPTOP"}, []string{a.ID}, 1},     // the token's label, any case
			{PoolHistoryFilter{Query: "agentbox/ beta"}, []string{b.ID}, 1}, // every word
			{PoolHistoryFilter{Query: "pod-a"}, []string{a.ID}, 1},
			{PoolHistoryFilter{Query: "a_1"}, []string{c.ID}, 1}, // _ is no wildcard
			{PoolHistoryFilter{Query: "%"}, nil, 0},
			{PoolHistoryFilter{Query: "delta"}, nil, 0}, // not ended
			{PoolHistoryFilter{Limit: 2}, []string{c.ID, b.ID}, 3},
			{PoolHistoryFilter{Limit: 2, Offset: 2}, []string{a.ID}, 3},
		} {
			list, total, err := s.PoolHistory(ctx, tc.f)
			if err != nil || total != tc.total || ids(list) != fmt.Sprint(tc.want) {
				t.Errorf("history %+v = %s (%d), %v; want %v (%d)", tc.f, ids(list), total, err, tc.want, tc.total)
			}
		}
		_ = d
	})
}
