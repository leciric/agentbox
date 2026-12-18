//go:build integration

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/agentrt"
	"agentbox/internal/incus"
)

// A project base saved by a release before this one, on a real Incus: its
// ready snapshot has a disk for the saved agent's folder under .git/worktrees,
// and once that folder is gone Incus refuses to copy it. cleanBase takes the
// device out of the base and its snapshot, and the copy works. Needs no base
// image: the instance is an empty one.
//
//	go test -tags integration -run TestCleanBaseOnIncus ./internal/agent
func TestCleanBaseOnIncus(t *testing.T) {
	ctx := context.Background()
	inc := incus.Client{}
	if _, err := inc.Instances(ctx); err != nil {
		t.Skipf("no Incus to talk to: %v", err)
	}
	const base, copied = "ab-cleanbase-base", "ab-cleanbase-agent-01"
	for _, name := range []string{base, copied} {
		_ = inc.Delete(ctx, name)
		t.Cleanup(func() { _ = inc.Delete(context.WithoutCancel(ctx), name) })
	}
	if out, err := inc.Command(ctx, "create", "--empty", base).CombinedOutput(); err != nil {
		t.Fatalf("incus create --empty: %v: %s", err, out)
	}
	admin := filepath.Join(t.TempDir(), ".git", "worktrees", "agent-07")
	if err := os.MkdirAll(admin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range [][]string{
		{gitRWDevice + "worktree", "source=" + admin, "path=" + admin},
		{"node-modules-web", "source=" + admin, "path=/srv/node_modules"},
		{"pkgcache", "source=" + t.TempDir(), "path=/var/cache/pkg"},
	} {
		if err := inc.AddDevice(ctx, base, d[0], "disk", d[1:]...); err != nil {
			t.Fatal(err)
		}
	}
	if err := inc.CreateSnapshot(ctx, base, projectBaseSnapshot); err != nil {
		t.Fatal(err)
	}
	// The saved agent is destroyed.
	if err := os.RemoveAll(filepath.Dir(filepath.Dir(admin))); err != nil {
		t.Fatal(err)
	}
	ref := base + "/" + projectBaseSnapshot
	if err := inc.Copy(ctx, ref, copied); err == nil || !strings.Contains(err.Error(), "Missing source path") {
		t.Fatalf("copying the stale base: %v, want Incus's Missing source path", err)
	}

	m := &Manager{Runtime: agentrt.Incus{Client: inc}}
	if err := m.cleanBase(ctx, base); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{base, ref} {
		d, err := inc.Details(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if stale := agentDevices(d.Devices); len(stale) > 0 {
			t.Errorf("%s still has %v", name, stale)
		}
		if _, ok := d.Devices["pkgcache"]; !ok {
			t.Errorf("%s lost the machine's own pkgcache: %v", name, d.Devices)
		}
	}
	if err := inc.Copy(ctx, ref, copied); err != nil {
		t.Fatalf("copying the cleaned base: %v", err)
	}
	// Clean now: nothing more to do.
	if err := m.cleanBase(ctx, base); err != nil {
		t.Fatal(err)
	}
}
