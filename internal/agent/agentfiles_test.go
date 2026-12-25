package agent_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/agent"
	"agentbox/internal/testutil"
)

func TestCreateGivesTheIgnoredFilesTheRepositoryAsksFor(t *testing.T) {
	f := setup(t, fakeIncus(t, `case "$1" in
  list) echo '[{"name":"ab-hello-stack-agent-01","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}},{"name":"ab-hello-stack-agent-02","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}},{"name":"ab-hello-stack-agent-03","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}},{"name":"ab-hello-stack-agent-04","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}}]' ;;
  query)
    case "$2" in
      */agentbox-base/snapshots) echo '["/1.0/instances/agentbox-base/snapshots/ready"]' ;;
      */snapshots) echo '[]' ;;
      *) echo '{"config": {}, "devices": {}}' ;;
    esac ;;
esac
exit 0`))
	var log bytes.Buffer
	f.m.Log = &log
	ctx := context.Background()
	outside := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root := f.repo.Root
	// The branch has a link where the main checkout has a folder of ignored
	// files: nothing may be written through it.
	if err := os.Symlink(outside, filepath.Join(root, "local")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(root, ".worktreeinclude"), "*.pem\n")
	testutil.Git(t, root, "add", "local", ".worktreeinclude")
	testutil.Git(t, root, "commit", "-qm", "Ask for certificates")
	if err := os.Remove(filepath.Join(root, "local")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(root, ".git/info/exclude"), ".env\n*.pem\n")
	write(filepath.Join(root, ".env"), "SECRET=1\n")
	write(filepath.Join(root, "certs/dev.pem"), "cert\n")
	write(filepath.Join(root, "local/x.pem"), "key\n")

	create := func(copyEnv bool) string {
		t.Helper()
		log.Reset()
		a, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", CopyEnv: copyEnv})
		if err != nil {
			t.Fatalf("%v\n%s", err, log.String())
		}
		if a.NoFiles == copyEnv {
			t.Errorf("NoFiles = %v with CopyEnv %v", a.NoFiles, copyEnv)
		}
		return a.Worktree
	}

	wt := create(true)
	for _, name := range []string{".env", "certs/dev.pem"} {
		if _, err := os.Stat(filepath.Join(wt, name)); err != nil {
			t.Errorf("%s: %v\n%s", name, err, log.String())
		}
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("wrote outside the worktree: %v", entries)
	}
	// Before any agent, what the file adds is new; .env is not.
	if out := log.String(); !strings.Contains(out, "New since the last agent: certs/dev.pem, local/x.pem (") || !strings.Contains(out, "Left local/x.pem as the branch has it") {
		t.Errorf("log:\n%s", out)
	}

	write(filepath.Join(root, "certs/added.pem"), "cert\n")
	create(true)
	if out := log.String(); !strings.Contains(out, "New since the last agent: certs/added.pem (") {
		t.Errorf("log:\n%s", out)
	}

	// A key only root may read, say, is left out rather than failing the create.
	write(filepath.Join(root, "certs/root.pem"), "key\n")
	if err := os.Chmod(filepath.Join(root, "certs/root.pem"), 0); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 { // root reads it anyway
		wt = create(true)
		if _, err := os.Lstat(filepath.Join(wt, "certs/root.pem")); !os.IsNotExist(err) {
			t.Errorf("an unreadable file was copied: %v", err)
		}
		if out := log.String(); !strings.Contains(out, "Skipped certs/root.pem: not a file that can be read") {
			t.Errorf("log:\n%s", out)
		}
	}

	wt = create(false)
	for _, name := range []string{".env", "certs/dev.pem"} {
		if _, err := os.Stat(filepath.Join(wt, name)); !os.IsNotExist(err) {
			t.Errorf("--no-env copied %s: %v", name, err)
		}
	}
}
