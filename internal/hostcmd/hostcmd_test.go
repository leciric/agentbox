package hostcmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSpec(t *testing.T) {
	t.Parallel()
	s := Spec{Command: "/opt/my app/run", Args: []string{"--name", "it's", "", "$HOME;rm"}}
	if got := s.Line(); got != `'/opt/my app/run' --name 'it'\''s' '' '$HOME;rm'` {
		t.Errorf("Line() = %s", got)
	}
	// Where one argument ends counts, and so does what a variable is called.
	prints := map[string]Spec{}
	for _, s := range []Spec{
		{Command: "a", Args: []string{"b c"}}, {Command: "a", Args: []string{"b", "c"}}, {Command: "a b", Args: []string{"c"}},
		{Command: "a", Args: []string{"b"}, Env: []string{"c"}}, {Command: "a", Args: []string{"b", "c"}, Revision: "2"},
	} {
		if other, dup := prints[s.Fingerprint()]; dup {
			t.Errorf("%+v and %+v are taken for the same", s, other)
		}
		prints[s.Fingerprint()] = s
	}
	if a, b := (Spec{Command: "a", Env: []string{"X", "Y"}}), (Spec{Command: "a", Args: []string{}, Env: []string{"Y", "X"}}); a.Fingerprint() != b.Fingerprint() {
		t.Error("the order of its variables changes what a command is")
	}
	for _, bad := range []Spec{{}, {Command: "a/b"}, {Command: " a"}, {Command: "a", Args: []string{"\x1b[2K"}}, {Command: "a", Env: []string{"A=B"}}, {Command: "a", Env: []string{"A", "A"}},
		{Command: "a", Args: []string{strings.Repeat("x", 40<<10)}}} {
		if bad.Validate() == nil {
			t.Errorf("%.80q is fine", bad)
		}
	}
	for _, good := range []Spec{{Command: "npx", Args: []string{"-y", "é"}}, {Command: "~/bin/x"}, {Command: "/x y"}, {Command: "C:/Program Files/x.exe"}} {
		if err := good.Validate(); err != nil {
			t.Errorf("%+v: %v", good, err)
		}
	}
}

func TestDigest(t *testing.T) {
	t.Parallel()
	values := map[string]string{"A": "1", "B": "2"}
	d := digest(values)
	if strings.Contains(d, "1:2") || d == digest(values) {
		t.Error("the digest isn't salted")
	}
	if !sameDigest(d, map[string]string{"B": "2", "A": "1"}) || sameDigest(d, map[string]string{"A": "1", "B": "3"}) || sameDigest(d, nil) || sameDigest("", nil) {
		t.Error("the digest tells the wrong values from the right ones")
	}
}

func TestResolveAndEnviron(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(bin, "studio-mcp-test")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "notes"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"studio-mcp-test", "~/.local/bin/studio-mcp-test", prog} {
		if got, err := resolve(c, home); err != nil || got != prog {
			t.Errorf("resolve(%s) = %s, %v", c, got, err)
		}
	}
	for _, c := range []string{"no-such-program-x", bin, filepath.Join(bin, "notes")} {
		if got, err := resolve(c, home); err == nil {
			t.Errorf("resolve(%s) = %s", c, got)
		}
	}
	env := environ([]string{"PATH=/usr/bin:.:/opt/x", "HOME=/elsewhere", "XDG_RUNTIME_DIR=/run/user/7", "LD_LIBRARY_PATH=/tmp/.mount_AgentBox", "ANTHROPIC_API_KEY=k",
		"AGENTBOX_VM=x", "WAYLAND_DISPLAY=wayland-0", "LC_ALL=C"}, home, "/opt/node/bin")
	for _, want := range []string{"HOME=" + home, "XDG_RUNTIME_DIR=/run/user/7", "WAYLAND_DISPLAY=wayland-0", "LC_ALL=C"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %s in %v", want, env)
		}
	}
	all := strings.Join(env, "\n")
	for _, not := range []string{"LD_LIBRARY_PATH", "ANTHROPIC", "AGENTBOX", "/elsewhere"} {
		if strings.Contains(all, not) {
			t.Errorf("%s is passed on", not)
		}
	}
	if path := env[1]; !strings.HasPrefix(path, "PATH=/opt/node/bin:/usr/bin:/opt/x:"+bin) || strings.Contains(path, ":.:") {
		t.Errorf("its %s", path)
	}
}
