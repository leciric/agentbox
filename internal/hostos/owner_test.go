package hostos

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"agentbox/internal/testguard"
)

func TestOwnsVM(t *testing.T) {
	t.Cleanup(func() { SetVMOwner(false) })
	t.Setenv(Env, Linux)
	if OwnsVM() {
		t.Error("being in the VM is taken for owning it")
	}
	SetVMOwner(true)
	if !OwnsVM() {
		t.Error("its own daemon doesn't own it")
	}
	t.Setenv(Env, "")
	if OwnsVM() {
		t.Error("a VM is owned where there is none")
	}
}

// A test is refused even one that made itself the VM's owner.
func TestSudoIsRefusedInTests(t *testing.T) {
	t.Cleanup(func() { SetVMOwner(false) })
	t.Setenv(Env, Linux)
	SetVMOwner(true)
	if err := Sudo(t.Context(), "true").Run(); !errors.Is(err, testguard.Err) {
		t.Errorf("sudo ran: %v", err)
	}
	for path, refused := range map[string]bool{
		"/sys/fs/cgroup/agentbox.leads/chat.x/cgroup.kill": true,
		"/proc/sys/vm/drop_caches":                         true,
		filepath.Join(t.TempDir(), "cgroup.kill"):          false,
	} {
		if err := MayWrite(path); (err != nil) != refused {
			t.Errorf("MayWrite(%s) = %v, want refused: %t", path, err, refused)
		}
	}
}

// Sudo is where root is refused to whoever mustn't have it, so nothing runs
// sudo past it.
func TestEverySudoGoesThroughSudo(t *testing.T) {
	direct := regexp.MustCompile(`exec\.Command(Context)?\([^\n]*"sudo"`)
	for _, dir := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || filepath.Base(path) == "owner.go" {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if m := direct.Find(b); m != nil {
				t.Errorf("%s runs sudo itself (%s): use hostos.Sudo", path, m)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
