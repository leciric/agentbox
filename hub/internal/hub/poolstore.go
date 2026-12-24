package hub

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"agentbox/hubapi"
)

// PoolToken is a pool token (hubapi.PoolTokenUser), which a user's daemon
// places agents with, or a runner secret (hubapi.PoolTokenRunner), which
// runner pods claim them with. Only the token's hash is stored.
type PoolToken struct {
	ID         string
	Kind       string
	Label      string
	TokenHash  string
	CreatedBy  string // the user who made it; "" from the hub's command line
	CreatedAt  time.Time
	LastUsedAt time.Time
}

// Placement is a machine a daemon asked the pool for (hubapi.PoolPlacement).
// Status is stored as queued, claimed or one of the ended ones: connected is
// a claimed placement whose runner's tunnel is up in the hub's memory, which
// a database can't tell.
type Placement struct {
	Seq            int64 // its place in the queue: lower is claimed first
	ID             string
	Pool           string // the hub pool whose queue it is in, by name (Server.hubPool)
	TokenID        string // the pool token that made it, whose placement it is
	IdempotencyKey string
	Label          string
	Repo           string
	Branch         string
	Ref            string
	Commit         string
	Status         string
	Runner         string // the runner pod's hostname, once claimed
	RunnerVersion  string
	RunnerArch     string
	RunnerNode     string // the Kubernetes node its pod is on, if it said
	// RunnerTokenHash opens the runner's tunnel; "" while queued.
	RunnerTokenHash string
	// Attempts counts the runners that claimed it and never connected.
	Attempts    int
	Error       string
	CreatedAt   time.Time
	ClaimedAt   time.Time
	ConnectedAt time.Time // when its runner's tunnel last came up
	EndedAt     time.Time
	// Left is why its runner left (hubapi.PoolLeft*), LeftPushed whether it
	// said its work is pushed, and LeftAt when.
	Left       string
	LeftPushed bool
	LeftAt     time.Time
}

// Request is what the placement asked for.
func (p Placement) Request() hubapi.PoolPlacementRequest {
	return hubapi.PoolPlacementRequest{IdempotencyKey: p.IdempotencyKey, Label: p.Label, Repo: p.Repo, Branch: p.Branch, Ref: p.Ref, Commit: p.Commit, Pool: p.Pool}
}

// QueuedPlacement is a placement with the label of the pool token that made
// it, for the hub's admin.
type QueuedPlacement struct {
	Placement
	TokenLabel string
}

// PoolCounts is how many placements are in each state (PoolStore.PoolCounts).
type PoolCounts struct {
	Queued, Waiting, Claimed    int
	Released, Cancelled, Failed int
}

// PoolHistoryFilter narrows PoolStore.PoolHistory: Status is one ended status
// or "" for all, Query words that must each be in the placement's label,
// repository, branch, runner pod, ID or pool token's label (any case).
type PoolHistoryFilter struct {
	Status        string
	Query         string
	Limit, Offset int
}

// PoolStore keeps the agent pool. SQLStore claims with FOR UPDATE SKIP
// LOCKED on Postgres and a single UPDATE … RETURNING on SQLite, so that two
// runners never claim the same placement.
type PoolStore interface {
	CreatePoolToken(ctx context.Context, t PoolToken) error
	// PoolTokens are every pool token and runner secret, oldest first.
	PoolTokens(ctx context.Context) ([]PoolToken, error)
	PoolTokenByHash(ctx context.Context, tokenHash string) (PoolToken, error)
	TouchPoolToken(ctx context.Context, id string, used time.Time) error
	DeletePoolToken(ctx context.Context, id string) error

	// CreatePlacement queues p, or answers the placement its token made
	// before with the same idempotency key, with created false.
	CreatePlacement(ctx context.Context, p Placement) (out Placement, created bool, err error)
	Placement(ctx context.Context, id string) (Placement, error)
	// PlacementByRunner is the placement a runner token was answered for.
	PlacementByRunner(ctx context.Context, runnerTokenHash string) (Placement, error)
	// QueuePosition is where the queued placement seq is in its pool's
	// queue, 1 being the next claimed.
	QueuePosition(ctx context.Context, pool string, seq int64) (int, error)
	// CountQueued counts a pool's queued placements.
	CountQueued(ctx context.Context, pool string) (int, error)
	// ClaimPlacement gives the oldest queued placement of a pool to a
	// runner, or answers ErrNotFound when none is queued there.
	ClaimPlacement(ctx context.Context, c RunnerClaim) (Placement, error)
	// ClaimedRunners are the claimed placements, by id: the pool each is in
	// and the node its runner reported, if it did.
	ClaimedRunners(ctx context.Context) (map[string]ClaimedRunner, error)
	// RunnersClaimed answers which of the runners with these hostnames ever
	// claimed a placement, ended or not.
	RunnersClaimed(ctx context.Context, hostnames []string) (map[string]bool, error)
	// PlacementConnected records that the runner of a claimed placement
	// connected, answering ErrNotFound when it isn't claimed any more.
	PlacementConnected(ctx context.Context, id string, now time.Time) error
	// EndPlacement cancels a queued placement and releases a claimed one,
	// and answers it as it ended; one that ended already stays as it was.
	EndPlacement(ctx context.Context, id string, now time.Time) (Placement, error)
	// PlacementLeft records why the runner of a claimed placement left it
	// (hubapi.PoolLeft*). A runner's own word stands over PoolLeftVanished,
	// which is recorded only when nothing was said; pushed, once said,
	// stays. A placement that isn't claimed is left as it is.
	PlacementLeft(ctx context.Context, id, reason string, pushed bool, now time.Time) error
	// EndTokenPlacements ends every placement of a pool token that hasn't
	// ended, answering their IDs.
	EndTokenPlacements(ctx context.Context, tokenID string, now time.Time) ([]string, error)
	// RequeueClaims puts back in the queue the placements claimed before
	// claimedBefore whose runner never connected, keeping their place, and
	// fails those that had maxAttempts runners already. It answers how
	// many it queued again.
	RequeueClaims(ctx context.Context, claimedBefore, now time.Time, maxAttempts int, why string) (int, error)
	// FailQueued ends a pool's queued placements as failed, with why, and
	// answers how many.
	FailQueued(ctx context.Context, pool, why string, now time.Time) (int, error)
	// MoveQueued moves the placements queued in pool from to pool to's
	// queue, where they keep their place by age, answering how many.
	MoveQueued(ctx context.Context, from, to string) (int, error)
	// ReleaseClaim puts the placement id back in the queue, keeping its place
	// and not counting an attempt, when it is claimed and its runner hasn't
	// connected: a runner that is stopping hands it back. It answers whether
	// it did; any other placement is left as it is.
	ReleaseClaim(ctx context.Context, id string) (bool, error)
	// PoolQueue is every placement that hasn't ended and those that ended
	// at or after endedSince, oldest first.
	PoolQueue(ctx context.Context, endedSince time.Time) ([]QueuedPlacement, error)
	// PoolCounts counts a pool's placements ("": every pool's) that haven't
	// ended, and those that ended at or after endedSince; Waiting counts
	// those queued before waitingBefore.
	PoolCounts(ctx context.Context, pool string, waitingBefore, endedSince time.Time) (PoolCounts, error)
	// PoolHistory is a page of the placements that ended, newest first, and
	// how many there are in all.
	PoolHistory(ctx context.Context, f PoolHistoryFilter) ([]QueuedPlacement, int, error)
	// PrunePlacements deletes the placements that ended before a time.
	PrunePlacements(ctx context.Context, endedBefore time.Time) error

	// ReportPlacements are the placements f matches that were in the pool at
	// some time in [f.From, f.To): queued before To, and not ended before
	// From. Oldest first.
	ReportPlacements(ctx context.Context, f PoolReportFilter) ([]QueuedPlacement, error)
	// ReportOptions are the values the report's filters can take over the
	// placements in [from, to), as ReportPlacements picks them unfiltered.
	ReportOptions(ctx context.Context, from, to time.Time) (hubapi.PoolReportOptions, error)
	// FirstNodeReport is when the first runner that reported its node
	// claimed; zero when none has.
	FirstNodeReport(ctx context.Context) (time.Time, error)
	// PoolTotals adds up every placement kept, for the hub's metrics.
	PoolTotals(ctx context.Context) (PoolTotals, error)
}

// PoolReportFilter narrows PoolStore.ReportPlacements: each field set must
// match. Left is a hubapi.PoolLeft* or hubapi.PoolFailed (the placement
// failed).
type PoolReportFilter struct {
	From, To                     time.Time
	Repo, Label, TokenID, Status string
	Left, Node, Arch, Version    string
	Pool                         string
}

// RunnerClaim is a runner asking for a placement (PoolStore.ClaimPlacement):
// the pool it serves (by name, as Server.hubPool resolved it), who it is, and the hash of
// the runner token the claim answers.
type RunnerClaim struct {
	Pool, Runner, Version, Arch, Node string
	RunnerTokenHash                   string
	Now                               time.Time
}

// ClaimedRunner is a claimed placement's pool, and the node its runner
// reported ("" when it didn't).
type ClaimedRunner struct {
	Pool, Node string
}

// PoolTotals adds up the placements kept (PoolStore.PoolTotals). Waits are
// those of the placements whose runner connected, in WaitBuckets.
type PoolTotals struct {
	// Ended counts the placements that ended, by status, and Left the
	// runners that left, by why.
	Ended map[string]int
	Left  map[string]int
	// Runs counts the placements whose runner connected and that ended,
	// and RunSeconds their run time.
	Runs       int
	RunSeconds float64
	// WaitCounts[i] is how many waited at most WaitBuckets[i] seconds;
	// Waits how many in all, and WaitSeconds their waits added up.
	WaitCounts  []int
	Waits       int
	WaitSeconds float64
}

// WaitBuckets are the hub's metrics' queue-wait histogram bounds, in seconds.
var WaitBuckets = []float64{5, 15, 30, 60, 120, 300, 600, 1800, 3600}

const poolTokenColumns = `id, kind, label, token_hash, created_by, created_at, last_used_at`

func scanPoolToken(row scanner) (PoolToken, error) {
	var t PoolToken
	var created, used int64
	if err := row.Scan(&t.ID, &t.Kind, &t.Label, &t.TokenHash, &t.CreatedBy, &created, &used); err != nil {
		return PoolToken{}, notFound(err)
	}
	t.CreatedAt, t.LastUsedAt = fromMillis(created), fromMillis(used)
	return t, nil
}

func (s *SQLStore) CreatePoolToken(ctx context.Context, t PoolToken) error {
	_, err := s.exec(ctx, `INSERT INTO pool_tokens (`+poolTokenColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Kind, t.Label, t.TokenHash, t.CreatedBy, millis(t.CreatedAt), millis(t.LastUsedAt))
	return err
}

func (s *SQLStore) PoolTokens(ctx context.Context) ([]PoolToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+poolTokenColumns+` FROM pool_tokens ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []PoolToken{}
	for rows.Next() {
		t, err := scanPoolToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *SQLStore) PoolTokenByHash(ctx context.Context, tokenHash string) (PoolToken, error) {
	return scanPoolToken(s.queryRow(ctx, `SELECT `+poolTokenColumns+` FROM pool_tokens WHERE token_hash = ?`, tokenHash))
}

func (s *SQLStore) TouchPoolToken(ctx context.Context, id string, used time.Time) error {
	_, err := s.exec(ctx, `UPDATE pool_tokens SET last_used_at = ? WHERE id = ?`, millis(used), id)
	return err
}

func (s *SQLStore) DeletePoolToken(ctx context.Context, id string) error {
	res, err := s.exec(ctx, `DELETE FROM pool_tokens WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const placementColumns = `seq, id, token_id, idempotency_key, label, repo, branch, from_ref, from_commit, status,
	runner, runner_version, runner_arch, runner_token_hash, attempts, error, created_at, claimed_at, connected_at, ended_at,
	left_reason, left_pushed, left_at, runner_node, pool`

func scanPlacement(row scanner, extra ...any) (Placement, error) {
	var p Placement
	var created, claimed, connected, ended, left int64
	var pushed int
	dest := []any{&p.Seq, &p.ID, &p.TokenID, &p.IdempotencyKey, &p.Label, &p.Repo, &p.Branch, &p.Ref, &p.Commit, &p.Status,
		&p.Runner, &p.RunnerVersion, &p.RunnerArch, &p.RunnerTokenHash, &p.Attempts, &p.Error, &created, &claimed, &connected, &ended,
		&p.Left, &pushed, &left, &p.RunnerNode, &p.Pool}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return Placement{}, notFound(err)
	}
	p.CreatedAt, p.ClaimedAt, p.ConnectedAt, p.EndedAt = fromMillis(created), fromMillis(claimed), fromMillis(connected), fromMillis(ended)
	p.LeftPushed, p.LeftAt = pushed != 0, fromMillis(left)
	return p, nil
}

func (s *SQLStore) CreatePlacement(ctx context.Context, p Placement) (Placement, bool, error) {
	_, err := s.exec(ctx, `INSERT INTO pool_placements (id, token_id, idempotency_key, label, repo, branch, from_ref, from_commit, status,
		runner, runner_version, runner_arch, runner_token_hash, attempts, error, created_at, claimed_at, connected_at, ended_at, pool)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', '', '', '', 0, '', ?, 0, 0, 0, ?)`,
		p.ID, p.TokenID, p.IdempotencyKey, p.Label, p.Repo, p.Branch, p.Ref, p.Commit, hubapi.PoolQueued, millis(p.CreatedAt), p.Pool)
	created := err == nil
	if err != nil && !errors.Is(err, ErrExists) {
		return Placement{}, false, err
	}
	// The same key again, now or in a race with another request: the first.
	out, err := scanPlacement(s.queryRow(ctx, `SELECT `+placementColumns+` FROM pool_placements WHERE token_id = ? AND idempotency_key = ?`, p.TokenID, p.IdempotencyKey))
	return out, created, err
}

func (s *SQLStore) Placement(ctx context.Context, id string) (Placement, error) {
	return scanPlacement(s.queryRow(ctx, `SELECT `+placementColumns+` FROM pool_placements WHERE id = ?`, id))
}

func (s *SQLStore) PlacementByRunner(ctx context.Context, runnerTokenHash string) (Placement, error) {
	if runnerTokenHash == "" {
		return Placement{}, ErrNotFound
	}
	return scanPlacement(s.queryRow(ctx, `SELECT `+placementColumns+` FROM pool_placements WHERE runner_token_hash = ?`, runnerTokenHash))
}

func (s *SQLStore) QueuePosition(ctx context.Context, pool string, seq int64) (int, error) {
	var n int
	err := s.queryRow(ctx, `SELECT COUNT(*) FROM pool_placements WHERE pool = ? AND status = ? AND seq <= ?`, pool, hubapi.PoolQueued, seq).Scan(&n)
	return n, err
}

func (s *SQLStore) CountQueued(ctx context.Context, pool string) (int, error) {
	var n int
	err := s.queryRow(ctx, `SELECT COUNT(*) FROM pool_placements WHERE pool = ? AND status = ?`, pool, hubapi.PoolQueued).Scan(&n)
	return n, err
}

// ClaimPlacement is one statement on either database. On Postgres, runners
// claiming at once each lock the oldest queued row nobody else has locked
// (FOR UPDATE SKIP LOCKED), so none waits on another and none gets the same
// one. SQLite has one writer at a time, and the UPDATE picks and takes the
// row in the same statement.
func (s *SQLStore) ClaimPlacement(ctx context.Context, c RunnerClaim) (Placement, error) {
	lock := ""
	if s.postgres {
		lock = ` FOR UPDATE SKIP LOCKED`
	}
	return scanPlacement(s.queryRow(ctx, `UPDATE pool_placements
		SET status = ?, runner = ?, runner_version = ?, runner_arch = ?, runner_node = ?, runner_token_hash = ?, claimed_at = ?, connected_at = 0
		WHERE seq = (SELECT seq FROM pool_placements WHERE pool = ? AND status = ? ORDER BY seq LIMIT 1`+lock+`) AND status = ?
		RETURNING `+placementColumns,
		hubapi.PoolClaimed, c.Runner, c.Version, c.Arch, c.Node, c.RunnerTokenHash, millis(c.Now), c.Pool, hubapi.PoolQueued, hubapi.PoolQueued))
}

func (s *SQLStore) PlacementConnected(ctx context.Context, id string, now time.Time) error {
	// A runner that vanished and dials again is back; one that said it is
	// leaving still is, whatever its tunnel does while it pushes.
	res, err := s.exec(ctx, `UPDATE pool_placements SET connected_at = ?,
		left_at = CASE WHEN left_reason = ? THEN 0 ELSE left_at END,
		left_reason = CASE WHEN left_reason = ? THEN '' ELSE left_reason END
		WHERE id = ? AND status = ?`, millis(now), hubapi.PoolLeftVanished, hubapi.PoolLeftVanished, id, hubapi.PoolClaimed)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLStore) PlacementLeft(ctx context.Context, id, reason string, pushed bool, now time.Time) error {
	p := 0
	if pushed {
		p = 1
	}
	q := `UPDATE pool_placements SET left_reason = ?, left_at = ?, left_pushed = CASE WHEN ? = 1 THEN 1 ELSE left_pushed END
		WHERE id = ? AND status = ?`
	args := []any{reason, millis(now), p, id, hubapi.PoolClaimed}
	if reason == hubapi.PoolLeftVanished {
		q += ` AND left_reason = ''`
	}
	_, err := s.exec(ctx, q, args...)
	return err
}

// endLeft is why a claimed placement's runner left, as it ends: released,
// unless it had said or done otherwise already.
const endLeft = `left_reason = CASE WHEN status = 'claimed' AND left_reason = '' AND connected_at > 0 THEN 'released' ELSE left_reason END,
	left_at = CASE WHEN status = 'claimed' AND left_reason = '' AND connected_at > 0 THEN ? ELSE left_at END`

// endStatus is what a placement that hasn't ended ends as: cancelled while
// queued, released once claimed.
const endStatus = `CASE status WHEN 'queued' THEN 'cancelled' ELSE 'released' END`

func (s *SQLStore) EndPlacement(ctx context.Context, id string, now time.Time) (Placement, error) {
	if _, err := s.exec(ctx, `UPDATE pool_placements SET `+endLeft+`, status = `+endStatus+`, ended_at = ? WHERE id = ? AND status IN (?, ?)`,
		millis(now), millis(now), id, hubapi.PoolQueued, hubapi.PoolClaimed); err != nil {
		return Placement{}, err
	}
	return s.Placement(ctx, id)
}

func (s *SQLStore) EndTokenPlacements(ctx context.Context, tokenID string, now time.Time) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`UPDATE pool_placements SET `+endLeft+`, status = `+endStatus+`, ended_at = ?
		WHERE token_id = ? AND status IN (?, ?) RETURNING id`), millis(now), millis(now), tokenID, hubapi.PoolQueued, hubapi.PoolClaimed)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *SQLStore) MoveQueued(ctx context.Context, from, to string) (int, error) {
	res, err := s.exec(ctx, `UPDATE pool_placements SET pool = ? WHERE pool = ? AND status = ?`, to, from, hubapi.PoolQueued)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

func (s *SQLStore) RequeueClaims(ctx context.Context, claimedBefore, now time.Time, maxAttempts int, why string) (int, error) {
	stale := `status = 'claimed' AND connected_at = 0 AND claimed_at < ?`
	if _, err := s.exec(ctx, `UPDATE pool_placements SET status = ?, error = ?, ended_at = ?, attempts = attempts + 1
		WHERE `+stale+` AND attempts + 1 >= ?`, hubapi.PoolFailed, why, millis(now), millis(claimedBefore), maxAttempts); err != nil {
		return 0, err
	}
	res, err := s.exec(ctx, `UPDATE pool_placements SET status = ?, runner = '', runner_version = '', runner_arch = '', runner_token_hash = '',
		claimed_at = 0, attempts = attempts + 1 WHERE `+stale, hubapi.PoolQueued, millis(claimedBefore))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *SQLStore) FailQueued(ctx context.Context, pool, why string, now time.Time) (int, error) {
	res, err := s.exec(ctx, `UPDATE pool_placements SET status = ?, error = ?, ended_at = ? WHERE pool = ? AND status = ?`,
		hubapi.PoolFailed, why, millis(now), pool, hubapi.PoolQueued)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *SQLStore) ReleaseClaim(ctx context.Context, id string) (bool, error) {
	res, err := s.exec(ctx, `UPDATE pool_placements SET status = ?, runner = '', runner_version = '', runner_arch = '', runner_token_hash = '',
		claimed_at = 0 WHERE id = ? AND status = ? AND connected_at = 0`, hubapi.PoolQueued, id, hubapi.PoolClaimed)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *SQLStore) PoolQueue(ctx context.Context, endedSince time.Time) ([]QueuedPlacement, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT `+placementColumns+`,
		(SELECT t.label FROM pool_tokens t WHERE t.id = pool_placements.token_id)
		FROM pool_placements WHERE status IN (?, ?) OR ended_at >= ? ORDER BY seq`), hubapi.PoolQueued, hubapi.PoolClaimed, millis(endedSince))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []QueuedPlacement{}
	for rows.Next() {
		var q QueuedPlacement
		var label sql.NullString
		if q.Placement, err = scanPlacement(rows, &label); err != nil {
			return nil, err
		}
		q.TokenLabel = label.String
		out = append(out, q)
	}
	return out, rows.Err()
}

func (s *SQLStore) PrunePlacements(ctx context.Context, endedBefore time.Time) error {
	_, err := s.exec(ctx, `DELETE FROM pool_placements WHERE status NOT IN (?, ?) AND ended_at < ?`, hubapi.PoolQueued, hubapi.PoolClaimed, millis(endedBefore))
	return err
}

func (s *SQLStore) ClaimedRunners(ctx context.Context) (map[string]ClaimedRunner, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT id, pool, runner_node FROM pool_placements WHERE status = ?`), hubapi.PoolClaimed)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]ClaimedRunner{}
	for rows.Next() {
		var id string
		var c ClaimedRunner
		if err := rows.Scan(&id, &c.Pool, &c.Node); err != nil {
			return nil, err
		}
		out[id] = c
	}
	return out, rows.Err()
}

func (s *SQLStore) RunnersClaimed(ctx context.Context, hostnames []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(hostnames) == 0 {
		return out, nil
	}
	args := make([]any, len(hostnames))
	for i, h := range hostnames {
		args[i] = h
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT DISTINCT runner FROM pool_placements WHERE runner IN (?`+strings.Repeat(`, ?`, len(args)-1)+`)`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out[h] = true
	}
	return out, rows.Err()
}

func (s *SQLStore) PoolCounts(ctx context.Context, pool string, waitingBefore, endedSince time.Time) (PoolCounts, error) {
	var c PoolCounts
	count := func(cond string) string { return `COALESCE(SUM(CASE WHEN ` + cond + ` THEN 1 ELSE 0 END), 0)` }
	where := `(status IN ('queued', 'claimed') OR ended_at >= ?)`
	args := []any{millis(waitingBefore), millis(endedSince)}
	if pool != "" {
		where += ` AND pool = ?`
		args = append(args, pool)
	}
	err := s.queryRow(ctx, `SELECT `+count(`status = 'queued'`)+`, `+count(`status = 'queued' AND created_at < ?`)+`, `+count(`status = 'claimed'`)+`,
		`+count(`status = 'released'`)+`, `+count(`status = 'cancelled'`)+`, `+count(`status = 'failed'`)+`
		FROM pool_placements WHERE `+where, args...).
		Scan(&c.Queued, &c.Waiting, &c.Claimed, &c.Released, &c.Cancelled, &c.Failed)
	return c, err
}

// likeEscaper escapes what LIKE would read as a wildcard.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (s *SQLStore) PoolHistory(ctx context.Context, f PoolHistoryFilter) ([]QueuedPlacement, int, error) {
	where := `status IN ('released', 'cancelled', 'failed')`
	var args []any
	if f.Status != "" {
		where += ` AND status = ?`
		args = append(args, f.Status)
	}
	for _, word := range strings.Fields(strings.ToLower(f.Query)) {
		like := "%" + likeEscaper.Replace(word) + "%"
		where += ` AND (LOWER(label) LIKE ? ESCAPE '\' OR LOWER(repo) LIKE ? ESCAPE '\' OR LOWER(branch) LIKE ? ESCAPE '\'
			OR LOWER(runner) LIKE ? ESCAPE '\' OR LOWER(id) LIKE ? ESCAPE '\'
			OR token_id IN (SELECT t.id FROM pool_tokens t WHERE LOWER(t.label) LIKE ? ESCAPE '\'))`
		args = append(args, like, like, like, like, like, like)
	}
	var total int
	if err := s.queryRow(ctx, `SELECT COUNT(*) FROM pool_placements WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = hubapi.PoolHistoryDefaultLimit
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT `+placementColumns+`,
		(SELECT t.label FROM pool_tokens t WHERE t.id = pool_placements.token_id)
		FROM pool_placements WHERE `+where+` ORDER BY ended_at DESC, seq DESC LIMIT ? OFFSET ?`), append(args, limit, max(f.Offset, 0))...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []QueuedPlacement{}
	for rows.Next() {
		var q QueuedPlacement
		var label sql.NullString
		if q.Placement, err = scanPlacement(rows, &label); err != nil {
			return nil, 0, err
		}
		q.TokenLabel = label.String
		out = append(out, q)
	}
	return out, total, rows.Err()
}

// reportWhere is the condition ReportPlacements and ReportOptions pick with.
func reportWhere(f PoolReportFilter) (string, []any) {
	where := `created_at < ? AND (ended_at = 0 OR ended_at >= ?)`
	args := []any{millis(f.To), millis(f.From)}
	for _, c := range []struct{ col, v string }{
		{"repo", f.Repo}, {"label", f.Label}, {"token_id", f.TokenID}, {"status", f.Status},
		{"runner_node", f.Node}, {"runner_arch", f.Arch}, {"runner_version", f.Version}, {"pool", f.Pool},
	} {
		if c.v != "" {
			where += ` AND ` + c.col + ` = ?`
			args = append(args, c.v)
		}
	}
	switch f.Left {
	case "":
	case hubapi.PoolFailed:
		where += ` AND status = 'failed'`
	default:
		where += ` AND left_reason = ?`
		args = append(args, f.Left)
	}
	return where, args
}

func (s *SQLStore) ReportPlacements(ctx context.Context, f PoolReportFilter) ([]QueuedPlacement, error) {
	where, args := reportWhere(f)
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT `+placementColumns+`,
		(SELECT t.label FROM pool_tokens t WHERE t.id = pool_placements.token_id)
		FROM pool_placements WHERE `+where+` ORDER BY created_at, seq`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []QueuedPlacement{}
	for rows.Next() {
		var q QueuedPlacement
		var label sql.NullString
		if q.Placement, err = scanPlacement(rows, &label); err != nil {
			return nil, err
		}
		q.TokenLabel = label.String
		out = append(out, q)
	}
	return out, rows.Err()
}

func (s *SQLStore) ReportOptions(ctx context.Context, from, to time.Time) (hubapi.PoolReportOptions, error) {
	out := hubapi.PoolReportOptions{Repos: []string{}, Tokens: []hubapi.PoolReportTokenID{}, Nodes: []string{}, Arches: []string{}, Versions: []string{}, Pools: []string{}}
	where, args := reportWhere(PoolReportFilter{From: from, To: to})
	for _, c := range []struct {
		col string
		dst *[]string
	}{{"repo", &out.Repos}, {"runner_node", &out.Nodes}, {"runner_arch", &out.Arches}, {"runner_version", &out.Versions}, {"pool", &out.Pools}} {
		if err := s.distinct(ctx, `SELECT DISTINCT `+c.col+` FROM pool_placements WHERE `+where+` AND `+c.col+` <> '' ORDER BY `+c.col, args, c.dst); err != nil {
			return out, err
		}
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT DISTINCT p.token_id, COALESCE(t.label, '')
		FROM pool_placements p LEFT JOIN pool_tokens t ON t.id = p.token_id
		WHERE p.created_at < ? AND (p.ended_at = 0 OR p.ended_at >= ?) ORDER BY 2, 1`), args...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var t hubapi.PoolReportTokenID
		if err := rows.Scan(&t.ID, &t.Label); err != nil {
			return out, err
		}
		out.Tokens = append(out.Tokens, t)
	}
	return out, rows.Err()
}

func (s *SQLStore) distinct(ctx context.Context, query string, args []any, dst *[]string) error {
	rows, err := s.db.QueryContext(ctx, s.rebind(query), args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return err
		}
		*dst = append(*dst, v)
	}
	return rows.Err()
}

func (s *SQLStore) FirstNodeReport(ctx context.Context) (time.Time, error) {
	var first sql.NullInt64
	if err := s.queryRow(ctx, `SELECT MIN(claimed_at) FROM pool_placements WHERE runner_node <> '' AND claimed_at > 0`).Scan(&first); err != nil {
		return time.Time{}, err
	}
	return fromMillis(first.Int64), nil
}

func (s *SQLStore) PoolTotals(ctx context.Context) (PoolTotals, error) {
	t := PoolTotals{Ended: map[string]int{}, Left: map[string]int{}, WaitCounts: make([]int, len(WaitBuckets))}
	for _, g := range []struct {
		col string
		dst map[string]int
	}{{"status", t.Ended}, {"left_reason", t.Left}} {
		rows, err := s.db.QueryContext(ctx, `SELECT `+g.col+`, COUNT(*) FROM pool_placements WHERE ended_at > 0 AND `+g.col+` <> '' GROUP BY `+g.col)
		if err != nil {
			return t, err
		}
		for rows.Next() {
			var k string
			var n int
			if err := rows.Scan(&k, &n); err != nil {
				_ = rows.Close()
				return t, err
			}
			g.dst[k] = n
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return t, err
		}
	}
	var runMillis sql.NullInt64
	if err := s.queryRow(ctx, `SELECT COUNT(*), CAST(SUM(ended_at - connected_at) AS BIGINT) FROM pool_placements WHERE connected_at > 0 AND ended_at >= connected_at`).
		Scan(&t.Runs, &runMillis); err != nil {
		return t, err
	}
	t.RunSeconds = float64(runMillis.Int64) / 1000
	// One pass for every bucket: SUM(CASE …) per bound.
	q := `SELECT COUNT(*), CAST(SUM(connected_at - created_at) AS BIGINT)`
	args := []any{}
	for _, b := range WaitBuckets {
		q += `, COALESCE(SUM(CASE WHEN connected_at - created_at <= ? THEN 1 ELSE 0 END), 0)`
		args = append(args, int64(b*1000))
	}
	dest := []any{&t.Waits, &runMillis}
	for i := range t.WaitCounts {
		dest = append(dest, &t.WaitCounts[i])
	}
	if err := s.queryRow(ctx, q+` FROM pool_placements WHERE connected_at > 0`, args...).Scan(dest...); err != nil {
		return t, err
	}
	t.WaitSeconds = float64(runMillis.Int64) / 1000
	return t, nil
}
