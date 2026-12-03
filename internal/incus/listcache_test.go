package incus

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// countingIncus is a fake whose `list` appends a line to a counter file and
// answers with one instance whose status is the file state.
func countingIncus(t *testing.T) (Client, func() int, string) {
	t.Helper()
	dir := t.TempDir()
	count, status := filepath.Join(dir, "count"), filepath.Join(dir, "status")
	if err := os.WriteFile(status, []byte("Stopped"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := fakeIncus(t, `case "$1" in
list) echo x >> `+count+`; sleep 0.2; echo "[{\"name\":\"a\",\"status\":\"$(cat `+status+`)\"}]";;
start) echo Running > `+status+`;;
esac`)
	n := func() int { b, _ := os.ReadFile(count); return strings.Count(string(b), "x") }
	return c, n, status
}

func TestInstancesCoalesceAndCache(t *testing.T) {
	invalidateListings()
	c, n, _ := countingIncus(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Instance(context.Background(), "a"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := n(); got != 1 {
		t.Fatalf("20 concurrent callers ran %d listings, want 1", got)
	}
	if _, err := c.Instances(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := n(); got != 1 {
		t.Fatalf("a listing right after another ran again: %d", got)
	}
}

func TestMutationInvalidatesListing(t *testing.T) {
	invalidateListings()
	c, n, _ := countingIncus(t)
	ctx := context.Background()
	inst, err := c.Instance(ctx, "a")
	if err != nil || inst.Status != "Stopped" {
		t.Fatalf("before: %v %v", inst.Status, err)
	}
	if err := c.Start(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	inst, err = c.Instance(ctx, "a")
	if err != nil || inst.Status != "Running" {
		t.Fatalf("after Start the listing still says %q (%v)", inst.Status, err)
	}
	if got := n(); got != 2 {
		t.Fatalf("listings = %d, want 2", got)
	}
}

func TestMutates(t *testing.T) {
	for args, want := range map[string]bool{
		"list --format json": false, "query /1.0": false, "query -X POST /x": true,
		"start a": true, "delete --force a": true, "config show a": false, "config set a k=v": true,
		"exec a -- ls": false,
	} {
		if got := mutates(strings.Fields(args)); got != want {
			t.Errorf("mutates(%q) = %v", args, got)
		}
	}
}
