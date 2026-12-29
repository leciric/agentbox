package state

import (
	"context"
	"math/bits"
	"slices"
	"time"

	"agentbox/internal/trace"
)

// Where agents' time goes (internal/meter): how much of it waited for CPU,
// disk and memory. Rows are queued with the timing rows, written by the same
// timer and dropped after the same KeepTiming.

// ResourceStall is how long something stalled on one resource, out of the
// Measured time it could be read over: Some is at least one task waiting,
// Full every task that wasn't idle.
type ResourceStall struct {
	Some, Full, Measured time.Duration
}

// ResourceTime is an agent's time in one hour, added up. Steal is only the
// VM's, whose rows have no agent.
type ResourceTime struct {
	Project, Agent, AgentID string
	Hour                    time.Time

	Model, Compute, ResourceWait, Waiting, Idle, Unmeasured time.Duration

	CPU, IO, Memory      ResourceStall
	Steal, StealMeasured time.Duration
}

// ResourceCall is a tool call that waited for resources.
type ResourceCall struct {
	Project, Agent, AgentID string
	Turn, Tool, Command     string
	At                      time.Time
	Wall, Waited            time.Duration
	CPU, IO, Memory         time.Duration // full stall of each, while it ran
}

// Add adds o's durations to r's.
func (r *ResourceTime) Add(o ResourceTime) {
	from := o.durations()
	for i, d := range r.durations() {
		*d += *from[i]
	}
}

// ByHour is r, what an interval of long from from went on, as one row for each
// hour the interval touches, each with its share.
func (r ResourceTime) ByHour(from time.Time, long time.Duration) []ResourceTime {
	var out []ResourceTime
	for {
		part := r
		part.Hour = from.Truncate(time.Hour)
		here := part.Hour.Add(time.Hour).Sub(from)
		if here >= long {
			return append(out, part)
		}
		rest := r.durations()
		for i, d := range part.durations() {
			*d = share(*d, here, long)
			*rest[i] -= *d
		}
		out = append(out, part)
		from, long = from.Add(here), long-here
	}
}

// share is d*part/whole, whose product may not fit an int64.
func share(d, part, whole time.Duration) time.Duration {
	if d < 0 {
		return -share(-d, part, whole)
	}
	hi, lo := bits.Mul64(uint64(d), uint64(part))
	q, _ := bits.Div64(hi, lo, uint64(whole))
	return time.Duration(q)
}

// dropResources forgets the queued rows of a project that was removed. The
// caller holds timing.write, so none are on their way.
func (s *Store) dropResources(project string) {
	b := &s.timing
	b.mu.Lock()
	defer b.mu.Unlock()
	b.resources = slices.DeleteFunc(b.resources, func(r ResourceTime) bool { return r.Project == project })
	b.resourceCalls = slices.DeleteFunc(b.resourceCalls, func(c ResourceCall) bool { return c.Project == project })
}

// RecordResources queues rows to be written within timingDelay: the times add
// to what their agent's hour already has. It never waits on the database.
func (s *Store) RecordResources(times []ResourceTime, calls []ResourceCall) {
	b := &s.timing
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || len(times)+len(calls) == 0 {
		return
	}
	if len(b.resources)+len(times) > maxTimingQueue || len(b.resourceCalls)+len(calls) > maxTimingQueue {
		b.dropped += len(times) + len(calls)
		return
	}
	b.resources = append(b.resources, times...)
	b.resourceCalls = append(b.resourceCalls, calls...)
	s.scheduleTiming()
}

// requeueResources puts back the rows of a write that failed, ahead of any
// queued since, for the next one: they are sums, so a lost row is time gone
// from its hour. A closing store has no next one.
func (s *Store) requeueResources(times []ResourceTime, calls []ResourceCall) {
	b := &s.timing
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || len(times)+len(calls) == 0 {
		return
	}
	b.resources = append(times, b.resources...)
	b.resourceCalls = append(calls, b.resourceCalls...)
	if over := len(b.resources) - maxTimingQueue; over > 0 {
		b.resources, b.dropped = b.resources[:maxTimingQueue], b.dropped+over
	}
	if over := len(b.resourceCalls) - maxTimingQueue; over > 0 {
		b.resourceCalls, b.dropped = b.resourceCalls[:maxTimingQueue], b.dropped+over
	}
	s.scheduleTiming()
}

const resourceColumns = `model_us, compute_us, resource_wait_us, waiting_us, idle_us, unmeasured_us,
	cpu_some_us, cpu_full_us, cpu_measured_us, io_some_us, io_full_us, io_measured_us,
	memory_some_us, memory_full_us, memory_measured_us, steal_us, steal_measured_us`

func (r *ResourceTime) durations() []*time.Duration {
	return []*time.Duration{&r.Model, &r.Compute, &r.ResourceWait, &r.Waiting, &r.Idle, &r.Unmeasured,
		&r.CPU.Some, &r.CPU.Full, &r.CPU.Measured, &r.IO.Some, &r.IO.Full, &r.IO.Measured,
		&r.Memory.Some, &r.Memory.Full, &r.Memory.Measured, &r.Steal, &r.StealMeasured}
}

// projectThere keeps a late row from coming back with a removed project's
// name. The VM's rows have no project.
const projectThere = ` WHERE ? = '' OR EXISTS (SELECT 1 FROM projects WHERE name = ?)`

func (s *Store) addResources(ctx context.Context, times []ResourceTime, calls []ResourceCall) error {
	if len(times)+len(calls) == 0 {
		return nil
	}
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range times {
		args := []any{r.AgentID, r.Hour.Unix(), r.Project, r.Agent}
		for _, d := range r.durations() {
			args = append(args, d.Microseconds())
		}
		args = append(args, r.Project, r.Project)
		if _, err := tx.ExecContext(ctx, `INSERT INTO resource_time (agent_id, hour, project, agent, `+resourceColumns+`)
			SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?`+projectThere+`
			ON CONFLICT (agent_id, hour) DO UPDATE SET
			model_us = model_us + excluded.model_us, compute_us = compute_us + excluded.compute_us,
			resource_wait_us = resource_wait_us + excluded.resource_wait_us, waiting_us = waiting_us + excluded.waiting_us,
			idle_us = idle_us + excluded.idle_us, unmeasured_us = unmeasured_us + excluded.unmeasured_us,
			cpu_some_us = cpu_some_us + excluded.cpu_some_us, cpu_full_us = cpu_full_us + excluded.cpu_full_us,
			cpu_measured_us = cpu_measured_us + excluded.cpu_measured_us, io_some_us = io_some_us + excluded.io_some_us,
			io_full_us = io_full_us + excluded.io_full_us, io_measured_us = io_measured_us + excluded.io_measured_us,
			memory_some_us = memory_some_us + excluded.memory_some_us, memory_full_us = memory_full_us + excluded.memory_full_us,
			memory_measured_us = memory_measured_us + excluded.memory_measured_us, steal_us = steal_us + excluded.steal_us,
			steal_measured_us = steal_measured_us + excluded.steal_measured_us`, args...); err != nil {
			return err
		}
	}
	for _, c := range calls {
		if _, err := tx.ExecContext(ctx, `INSERT INTO resource_calls
			(project, agent, agent_id, turn, tool, command, started_at, ms, waited_us, cpu_us, io_us, memory_us)
			SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?`+projectThere, c.Project, c.Agent, c.AgentID, c.Turn, c.Tool, c.Command,
			c.At.UnixMilli(), c.Wall.Milliseconds(), c.Waited.Microseconds(), c.CPU.Microseconds(), c.IO.Microseconds(), c.Memory.Microseconds(), c.Project, c.Project); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) pruneResources(ctx context.Context, cutoff time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM resource_time WHERE hour < ?`, cutoff.Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM resource_calls WHERE started_at < ?`, cutoff.UnixMilli())
	return err
}

// ResourceFilter says whose time to read, and from when to when (zero is
// unbounded). Project "" is every project, AgentID "" every agent of them: an
// id, as a later agent may take a removed one's name. VM reads the VM's own
// rows instead.
type ResourceFilter struct {
	Project, AgentID string
	Since, Until     time.Time
	VM               bool
}

// end is where the last hour the range touches does.
func (f ResourceFilter) end() time.Time {
	end := f.Until.Truncate(time.Hour)
	if end.Before(f.Until) {
		end = end.Add(time.Hour)
	}
	return end
}

// ResourceSums is each agent's time in the hours the range touches, added
// up, by project and name.
func (s *Store) ResourceSums(ctx context.Context, f ResourceFilter) ([]ResourceTime, error) {
	where, args := `agent_id <> ''`, []any{}
	if f.VM {
		where = `agent_id = ''`
	}
	if f.Project != "" {
		where, args = where+` AND project = ?`, append(args, f.Project)
	}
	if f.AgentID != "" {
		where, args = where+` AND agent_id = ?`, append(args, f.AgentID)
	}
	if !f.Since.IsZero() {
		where, args = where+` AND hour >= ?`, append(args, f.Since.Truncate(time.Hour).Unix())
	}
	if !f.Until.IsZero() {
		where, args = where+` AND hour < ?`, append(args, f.end().Unix())
	}
	rows, err := s.db.QueryContext(ctx, `SELECT project, agent, agent_id, SUM(model_us), SUM(compute_us), SUM(resource_wait_us),
		SUM(waiting_us), SUM(idle_us), SUM(unmeasured_us), SUM(cpu_some_us), SUM(cpu_full_us), SUM(cpu_measured_us),
		SUM(io_some_us), SUM(io_full_us), SUM(io_measured_us), SUM(memory_some_us), SUM(memory_full_us),
		SUM(memory_measured_us), SUM(steal_us), SUM(steal_measured_us)
		FROM resource_time WHERE `+where+` GROUP BY agent_id ORDER BY project, agent, agent_id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ResourceTime
	for rows.Next() {
		var r ResourceTime
		ds := r.durations()
		us := make([]int64, len(ds))
		dest := []any{&r.Project, &r.Agent, &r.AgentID}
		for i := range us {
			dest = append(dest, &us[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		for i, d := range ds {
			*d = time.Duration(us[i]) * time.Microsecond
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ResourceCalls is the top calls that waited most, of those that started in
// the hours the range touches, as ResourceSums counts them.
func (s *Store) ResourceCalls(ctx context.Context, f ResourceFilter, top int) ([]ResourceCall, error) {
	where, args := `1`, []any{}
	if f.Project != "" {
		where, args = where+` AND project = ?`, append(args, f.Project)
	}
	if f.AgentID != "" {
		where, args = where+` AND agent_id = ?`, append(args, f.AgentID)
	}
	if !f.Since.IsZero() {
		where, args = where+` AND started_at >= ?`, append(args, f.Since.Truncate(time.Hour).UnixMilli())
	}
	if !f.Until.IsZero() {
		where, args = where+` AND started_at < ?`, append(args, f.end().UnixMilli())
	}
	rows, err := s.db.QueryContext(ctx, `SELECT project, agent, agent_id, turn, tool, command, started_at, ms, waited_us, cpu_us, io_us, memory_us
		FROM resource_calls WHERE `+where+` ORDER BY waited_us DESC LIMIT ?`, append(args, top)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ResourceCall
	for rows.Next() {
		var c ResourceCall
		var at, ms, waited, cpu, io, mem int64
		if err := rows.Scan(&c.Project, &c.Agent, &c.AgentID, &c.Turn, &c.Tool, &c.Command, &at, &ms, &waited, &cpu, &io, &mem); err != nil {
			return nil, err
		}
		c.At, c.Wall = time.UnixMilli(at), time.Duration(ms)*time.Millisecond
		c.Waited, c.CPU = time.Duration(waited)*time.Microsecond, time.Duration(cpu)*time.Microsecond
		c.IO, c.Memory = time.Duration(io)*time.Microsecond, time.Duration(mem)*time.Microsecond
		out = append(out, c)
	}
	return out, rows.Err()
}
