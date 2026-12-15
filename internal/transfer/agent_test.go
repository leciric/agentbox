package transfer

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A session's files go through a tar and come out the same, and a tar that
// names a path outside where it is read is refused.
func TestAgentSessionTar(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, ".claude", "projects", "-w-agent-01", "s1.jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"cwd":"/w/agent-01"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := writeTar(&buf, src); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "out")
	if err := readTar(&buf, dst); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, ".claude", "projects", "-w-agent-01", "s1.jsonl")); err != nil || !strings.Contains(string(got), "/w/agent-01") {
		t.Errorf("the session after the tar = %q, %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "link")); !os.IsNotExist(err) {
		t.Errorf("a symlink came through: %v", err)
	}

	for _, name := range []string{"../escape", "/abs", "a/../../escape"} {
		var evil bytes.Buffer
		tw := tar.NewWriter(&evil)
		_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o600, Size: 1})
		_, _ = tw.Write([]byte("x"))
		_ = tw.Close()
		if err := readTar(&evil, filepath.Join(t.TempDir(), "in")); err == nil {
			t.Errorf("a tar naming %q was read", name)
		}
	}
}
