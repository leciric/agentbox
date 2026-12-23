package testguard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOnInTests(t *testing.T) {
	if realMachine {
		t.Skip("built to run against the real machine")
	}
	if !On() || Path("/sys/fs/cgroup") != "/nonexistent/agentbox-test/sys/fs/cgroup" {
		t.Errorf("On() = %t, Path() = %s", On(), Path("/sys/fs/cgroup"))
	}
	if os.Getenv(env) == "" {
		t.Error("what a test starts isn't guarded")
	}
	for _, name := range theirs {
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("%s is still %q", name, v)
		}
	}
}

// The tags that let a test reach the machine don't in the VM.
func TestInVM(t *testing.T) {
	none := func(string) string { return "" }
	marker := filepath.Join(t.TempDir(), "vm")
	if inVM(none, []string{marker}) {
		t.Error("no marker, and it's the VM")
	}
	if err := os.WriteFile(marker, []byte("linux"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !inVM(none, []string{marker}) {
		t.Error("the VM's marker isn't seen")
	}
	if !inVM(func(string) string { return "linux" }, nil) {
		t.Error("the front end's variable isn't seen")
	}
}
