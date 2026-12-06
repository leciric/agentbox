package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestOpenStoreRetryGivesUpOnAnUnreachablePostgres(t *testing.T) {
	var out bytes.Buffer
	start := time.Now()
	// Port 1 refuses at once, so every attempt fails fast.
	_, err := openStoreRetry(context.Background(), "postgres://u:secret@127.0.0.1:1/db", &out, 300*time.Millisecond, 50*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "didn't come up") {
		t.Fatalf("err = %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) < 2 || !strings.Contains(lines[0], "attempt 1") || !strings.Contains(lines[1], "attempt 2") {
		t.Fatalf("want one line per attempt, got %q", out.String())
	}
	if strings.Contains(out.String(), "secret") {
		t.Fatalf("the password was logged: %q", out.String())
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("took %s", time.Since(start))
	}
}

func TestOpenStoreRetryStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := openStoreRetry(ctx, "postgres://u@127.0.0.1:1/db", &bytes.Buffer{}, time.Minute, time.Second); err == nil {
		t.Fatal("want an error")
	}
}

func TestOpenStoreRetryDoesNotRetrySQLite(t *testing.T) {
	var out bytes.Buffer
	s, err := openStoreRetry(context.Background(), "sqlite:"+t.TempDir()+"/h.db", &out, time.Minute, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if out.Len() != 0 {
		t.Fatalf("unexpected log %q", out.String())
	}
}
