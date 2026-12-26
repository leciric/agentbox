package trace

import (
	"context"
	"errors"
	"testing"
)

type sqliteError struct{}

func (sqliteError) Error() string { return `fts5: syntax error near "hunter2"` }
func (sqliteError) Code() int     { return 1 }

// A failed read's span says what kind of failure it was, never the message,
// which may quote what was searched for.
func TestSQLErrorKeepsNoMessage(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{nil, ""},
		{errors.Join(errors.New("hunter2"), context.Canceled), "context canceled"},
		{context.DeadlineExceeded, "context deadline exceeded"},
		{sqliteError{}, "sqlite error 1"},
		{errors.New("hunter2"), "failed"},
	} {
		if got := sqlError(c.err); got != c.want {
			t.Errorf("sqlError(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
