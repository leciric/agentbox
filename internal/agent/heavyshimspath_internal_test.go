package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// rustupEnv is the ~/.cargo/env rustup writes.
const rustupEnv = `#!/bin/sh
case ":${PATH}:" in
    *:"$HOME/.cargo/bin":*)
        ;;
    *)
        export PATH="$HOME/.cargo/bin:$PATH"
        ;;
esac
`

// An agent's command that starts with rustup's `. ~/.cargo/env`, as agents
// that installed Rust write them, still runs cargo's shim, in the terminal's
// login shell and in what the chat's AI tool runs. Without a shim for it, a
// program beside cargo is found all the same.
func TestCargoEnvKeepsTheShimsFirst(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		path = filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(ShimDir+"/cargo", "")
	write(".cargo/bin/cargo", "")
	write(".cargo/bin/rustup", "")
	write(".cargo/env", rustupEnv)
	const ask = `. ~/.cargo/env; command -v cargo; command -v rustup`
	want := filepath.Join(home, ShimDir, "cargo") + "\n" + filepath.Join(home, ".cargo/bin/rustup")
	for name, script := range map[string]string{
		"terminal":           shimPathLine + ask,
		"chat":               withShimsFirst("sh -c " + shellQuote(ask)),
		"chat, from a login": shimPathLine + withShimsFirst("sh -c "+shellQuote(ask)),
	} {
		cmd := exec.Command("bash", "-c", script)
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
		out, err := cmd.CombinedOutput()
		if got := strings.TrimSpace(string(out)); err != nil || got != want {
			t.Errorf("%s: cargo and rustup are\n%s\n(%v), want\n%s", name, got, err, want)
		}
	}
}
