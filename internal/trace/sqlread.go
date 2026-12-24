package trace

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"
)

// SlowRead is how long a read of state.db outside a transaction takes before
// it gets a span. A daemon with the app open reads hundreds of times a second,
// nearly always in far under a millisecond: a span each would push everything
// else out of the files. Past this, one goroutine can make 40 a second.
const SlowRead = 25 * time.Millisecond

// SQLRead is a query being measured, from its start until its rows are read or
// closed, so with whatever its reader does between one row and the next. Its
// span, when it was slow, is named after the function that asked database/sql
// for it ("sqlite read state.(*Store).Agents"), with how long the query took
// before there were rows to read (queryMs) and how many were read (rows).
// Neither the query nor its arguments are given to it, so none can be kept.
//
// A nil *SQLRead is valid, and does nothing.
type SQLRead struct {
	rec    *Recorder // nil once ended
	start  time.Time
	query  time.Duration
	parent *Live
	// Who asked, as program counters: only a slow read needs the name. With
	// database/sql's own frames in between, 20 reach past it.
	pcs  [20]uintptr
	n    int
	rows int
}

// StartSQLRead starts measuring a query, for a database/sql driver to call as
// it's asked for one. It returns nil when nothing is recording.
func StartSQLRead(ctx context.Context) *SQLRead {
	rec := current.Load()
	if rec == nil {
		return nil
	}
	r := &SQLRead{rec: rec, start: time.Now()}
	r.parent, _ = ctx.Value(ctxKey{}).(*Live)
	r.n = runtime.Callers(3, r.pcs[:]) // past Callers, this and the driver
	return r
}

// Queried says that the query is done and its rows can be read.
func (r *SQLRead) Queried() {
	if r != nil {
		r.query = time.Since(r.start)
	}
}

// Row counts a row read.
func (r *SQLRead) Row() {
	if r != nil {
		r.rows++
	}
}

// End finishes the read, failed if err isn't nil, and records it if it was
// slow. Only the first End counts.
func (r *SQLRead) End(err error) {
	if r == nil || r.rec == nil {
		return
	}
	rec := r.rec
	r.rec = nil
	took := time.Since(r.start)
	if took < SlowRead {
		return
	}
	s := Span{
		Name: "sqlite read " + sqlCaller(r.pcs[:r.n]), Start: r.start, DurationMS: ms(took),
		Error: sqlError(err), Attrs: map[string]any{"queryMs": ms(r.query), "rows": r.rows},
	}
	if r.parent != nil {
		s.Parent = r.parent.span.ID
	}
	rec.Record(s)
}

// sqlError says what kind of failure err is, and no more: SQLite puts what was
// searched for in some of its messages.
func sqlError(err error) string {
	var sqlite interface{ Code() int }
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return context.Canceled.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded.Error()
	case errors.As(err, &sqlite):
		return fmt.Sprintf("sqlite error %d", sqlite.Code())
	}
	return "failed"
}

// sqlCaller names the function that called into database/sql, the way BeginTx's
// caller is named.
func sqlCaller(pcs []uintptr) string {
	frames := runtime.CallersFrames(pcs)
	for inside := false; ; {
		f, more := frames.Next()
		if sql := strings.HasPrefix(f.Function, "database/sql."); sql {
			inside = true
		} else if inside && f.Function != "" {
			return f.Function[strings.LastIndex(f.Function, "/")+1:]
		}
		if !more {
			return "?"
		}
	}
}
