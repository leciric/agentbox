package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/hostos"
	"agentbox/internal/incus"
	"agentbox/internal/paths"
	"agentbox/internal/testguard"
)

// fakeVM makes this process look as if it ran in AgentBox's VM, with an
// installation in it: its agents' disk mounted and holding its data, a lead
// chat of its daemon's running, and the front end's variables naming the
// user's worktrees and media, as in every shell there. Everything is in
// directories of the test's own.
type fakeVM struct {
	mount, chat, share, media string
}

func newFakeVM(t *testing.T) fakeVM {
	t.Helper()
	root := t.TempDir()
	vm := fakeVM{
		mount: filepath.Join(root, "pool"),
		chat:  filepath.Join(root, "cgroup", "agentbox.leads", "chat.web_lead.4242"),
		share: filepath.Join(root, "share", "worktrees"), media: filepath.Join(root, "share", "media"),
	}
	for _, it := range poolItems {
		write(t, filepath.Join(vm.mount, it.name, "real"), it.name)
	}
	write(t, filepath.Join(vm.chat, "cgroup.kill"), "")
	write(t, filepath.Join(root, "share", "worktrees-trash", "web-agent-1", "f"), "trash")
	device := filepath.Join(root, "device")
	write(t, device, "")

	t.Setenv(hostos.Env, hostos.Linux)
	t.Setenv("AGENTBOX_WORKTREES", "")
	t.Setenv(paths.SharedWorktreesEnv, vm.share)
	t.Setenv("AGENTBOX_MEDIA", vm.media)
	oldDevice, oldMount, oldMounted, oldLeads := poolDevice, poolDataMount, poolMounted, agent.LeadsDir
	poolDevice, poolDataMount, poolMounted = device, vm.mount, func() bool { return true }
	agent.LeadsDir = filepath.Dir(vm.chat)
	t.Cleanup(func() {
		poolDevice, poolDataMount, poolMounted, agent.LeadsDir = oldDevice, oldMount, oldMounted, oldLeads
	})
	return vm
}

// installedAt has the daemon on data be the VM's own.
func installedAt(t *testing.T, data string) {
	t.Helper()
	old := ownsInstallation
	ownsInstallation = func(d string) error {
		if d != data {
			return errors.New("another data directory")
		}
		return nil
	}
	t.Cleanup(func() { ownsInstallation = old })
}

func (vm fakeVM) checkDataUntouched(t *testing.T) {
	t.Helper()
	for _, it := range poolItems {
		dir := filepath.Join(vm.mount, it.name)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Errorf("the installation's %s: %v", it.name, err)
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, "real")); err != nil || string(b) != it.name || len(entries) != 1 {
			t.Errorf("the installation's %s was changed: %v, %q, %v", it.name, entries, b, err)
		}
	}
}

// What 23 Dec 2026 did: a daemon with a data directory of its own, started in
// the VM, some of its directories already there. The installation keeps its
// data, its chats and its worktrees' trash, and the package caches it clears
// are its own.
func TestASecondDaemonLeavesTheVMAlone(t *testing.T) {
	vm := newFakeVM(t)
	root := t.TempDir()
	data := testDataDir(t, root)
	write(t, filepath.Join(data, "tools", "mine"), "mine")
	var log syncBuffer
	d := startTestDaemon(t, root, "exit 0\n", testConfig{log: &log, setup: func(s *Server) {
		s.shared = newSharedCgroups() // the real ones, on the fake VM's directory
	}})
	if hostos.OwnsVM() {
		t.Error("the second daemon took the VM for its own")
	}
	d.srv.setAgentsLimit()
	d.srv.runDiskCaps(t.Context())
	d.srv.watchShared(1 << 34)
	if err := d.srv.setPackageCache(t.Context(), nil, nil, true); err != nil {
		t.Fatal(err)
	}
	d.srv.emptyTrashOnce(t)

	vm.checkDataUntouched(t)
	if b, _ := os.ReadFile(filepath.Join(vm.chat, "cgroup.kill")); len(b) > 0 {
		t.Error("it killed a chat of the VM's own daemon")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(vm.share), "worktrees-trash", "web-agent-1", "f")); err != nil {
		t.Errorf("it emptied the user's worktrees' trash: %v", err)
	}
	if got := d.srv.cfg.Paths.Media(); !within(data, got) {
		t.Errorf("its media is in %s, not in its own data directory", got)
	}
	for _, it := range poolItems {
		if info, err := os.Lstat(filepath.Join(data, it.name)); err == nil && info.Mode()&os.ModeSymlink != 0 {
			t.Errorf("its %s is a link", it.name)
		}
	}
	if b, err := os.ReadFile(filepath.Join(data, "tools", "mine")); err != nil || string(b) != "mine" {
		t.Errorf("its own tools: %q, %v", b, err)
	}
	if !strings.Contains(log.String(), "this isn't the VM's own AgentBox daemon") {
		t.Errorf("nothing in its log says so:\n%s", log.String())
	}
}

// emptyTrashOnce is one pass of emptyWorktreeTrash, over before it returns.
func (s *Server) emptyTrashOnce(t *testing.T) {
	t.Helper()
	agent.EmptyWorktreeTrash(t.Context(), s.cfg.Paths, s.shareRoom, s.logf)
}

// The installation's own daemon still moves its data, and clears the chats a
// daemon before it left.
func TestTheVMsOwnDaemonMovesItsDataAndClearsLeftoverChats(t *testing.T) {
	vm := newFakeVM(t)
	if err := os.RemoveAll(filepath.Join(vm.mount, "tools")); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	data := testDataDir(t, root)
	installedAt(t, data)
	write(t, filepath.Join(data, "tools", "claude"), "#!/bin/sh")
	d := startTestDaemon(t, root, "exit 0\n", testConfig{setup: func(s *Server) {
		s.shared = newSharedCgroups()
		// The limits are the VM's, which a test can't write.
		s.shared.setAgents = func(agent.VMMemory) error { return nil }
		s.shared.setLeads = func(int64) error { return nil }
	}})
	if !hostos.OwnsVM() {
		t.Fatal("the VM's own daemon doesn't own it")
	}
	if b, err := os.ReadFile(filepath.Join(vm.mount, "tools", "claude")); err != nil || string(b) != "#!/bin/sh" {
		t.Errorf("its tools aren't on the agents' disk: %q, %v", b, err)
	}
	for _, it := range poolItems {
		if to, err := os.Readlink(filepath.Join(data, it.name)); err != nil || to != filepath.Join(vm.mount, it.name) {
			t.Errorf("%s links to %q, %v", it.name, to, err)
		}
	}
	d.srv.setAgentsLimit()
	d.srv.stepDiskCaps(time.Now())
	d.srv.watchShared(1 << 34)
	if b, _ := os.ReadFile(filepath.Join(vm.chat, "cgroup.kill")); string(b) != "1" {
		t.Errorf("the chat an earlier daemon left wasn't cleared: cgroup.kill = %q", b)
	}
}

// Two daemons on the installation's data directory, each on a socket of its
// own: one is refused, whatever AGENTBOX_SOCKET says.
func TestOneDaemonOwnsTheVM(t *testing.T) {
	newFakeVM(t)
	data := t.TempDir() // with no run/, as when AGENTBOX_SOCKET is elsewhere
	s := &Server{cfg: Config{Paths: paths.Paths{Data: data}, Log: &syncBuffer{}}}
	release, err := s.claimVM()
	if err != nil || !hostos.OwnsVM() {
		t.Fatalf("claimVM() = %v; owns: %t", err, hostos.OwnsVM())
	}
	if unlock, err := lockDaemon(filepath.Join(data, "run", "vm"), 0); err == nil {
		unlock()
		t.Error("a second daemon could claim the VM too")
	}
	release()
	if hostos.OwnsVM() {
		t.Error("still the VM's owner once stopped")
	}
}

func TestInstallationOf(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(home, ".local", "share", "agentbox")
	elsewhere := filepath.Join(home, "elsewhere")
	for _, dir := range []string{want, elsewhere} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(home, "link")
	if err := os.Symlink(want, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		data string
		uid  int
		disk int
		ours bool
	}{
		{"the default directory", want, 1000, 1000, true},
		{"before the agents' disk is mounted", want, 1000, -1, true},
		{"mounted, not given to the user yet", want, 1000, 0, true},
		{"the same directory by a link", link, 1000, 1000, true},
		{"a test's directory", filepath.Join(t.TempDir(), "agentbox"), 1000, 1000, false},
		{"another directory in the home", elsewhere, 1000, 1000, false},
		{"root's own default", want, 0, 1000, false},
		{"another user's own default", want, 1001, 1000, false},
	} {
		if err := installationOf(c.data, c.uid, home, c.disk); (err == nil) != c.ours {
			t.Errorf("%s: %v, want its own: %t", c.name, err, c.ours)
		}
	}
	// Not made yet, the first time a VM's daemon runs.
	if err := os.RemoveAll(want); err != nil {
		t.Fatal(err)
	}
	if err := installationOf(want, 1000, home, -1); err != nil {
		t.Errorf("before the directory is made: %v", err)
	}
}

// A data directory an earlier release linked to the installation's data is
// refused, with the links and what they lead to left as they were.
func TestAGuestWithLinksToTheVMsDataIsRefused(t *testing.T) {
	vm := newFakeVM(t)
	data := t.TempDir()
	link := filepath.Join(data, "tools")
	if err := os.Symlink(filepath.Join(vm.mount, "tools"), link); err != nil {
		t.Fatal(err)
	}
	_, err := New(Config{Paths: paths.Paths{Config: t.TempDir(), Data: data}, Incus: incus.Client{Absent: "a test"}})
	if err == nil || !strings.Contains(err.Error(), "(tools)") {
		t.Fatalf("New() = %v, want a refusal naming tools", err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("the link is gone: %v", err)
	}
	vm.checkDataUntouched(t)
}

// What is at the new place and isn't this move's is kept, whatever is moved
// there; what an interrupted start of this same move made is replaced.
func TestMoveDataToPoolNeverDeletesWhatItDidntMake(t *testing.T) {
	p := newPoolData(t)
	var logged []string
	p.logf = func(format string, _ ...any) { logged = append(logged, format) }
	write(t, filepath.Join(p.mount, "tools", "claude"), "theirs")
	write(t, filepath.Join(p.data, "tools", "claude"), "ours")
	// Copied by an earlier start, which stopped before the data directory's
	// own was renamed aside.
	write(t, filepath.Join(p.mount, "projects", "old"), "stale")
	write(t, madeFile(filepath.Join(p.mount, "projects")), filepath.Join(p.data, "projects"))
	write(t, filepath.Join(p.data, "projects", "notes.md"), "notes")

	if _, err := p.move(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(p.data, "tools", "claude")); err != nil || string(b) != "ours" {
		t.Errorf("tools: %q, %v", b, err)
	}
	kept, _ := filepath.Glob(filepath.Join(p.mount, "tools.kept-*", "claude"))
	if len(kept) != 1 {
		t.Fatalf("what was there wasn't kept: %v", kept)
	}
	if b, _ := os.ReadFile(kept[0]); string(b) != "theirs" {
		t.Errorf("kept %q", b)
	}
	if !strings.Contains(strings.Join(logged, "\n"), "nothing deleted") {
		t.Errorf("not logged: %q", logged)
	}
	if left, _ := filepath.Glob(filepath.Join(p.mount, "projects.kept-*")); len(left) > 0 {
		t.Errorf("an interrupted copy of its own was kept: %v", left)
	}
	if _, err := os.Stat(filepath.Join(p.data, "projects", "old")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the interrupted copy is used: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(p.mount, ".*.made-from")); len(left) > 0 {
		t.Errorf("still marked as replaceable once in use: %v", left)
	}
}

// Every fixed path the daemon's packages reach the machine by is one that
// isn't there, with no test asking for it.
func TestTestsCantReachTheMachine(t *testing.T) {
	if !testguard.On() {
		t.Skip("built to run against the real machine")
	}
	away := testguard.Missing("")
	for name, path := range map[string]string{
		"the agents' disk": poolDevice, "its mount": poolDataMount, "Incus's socket": incus.SocketPath(),
		"the agents' cgroup": agent.AgentsDir, "the leads' cgroup": agent.LeadsDir, "the cgroups": hostos.Cgroups,
	} {
		if !within(away, path) {
			t.Errorf("%s is %s", name, path)
		}
	}
	if err := ownsInstallation(paths.Paths{}.Data); !errors.Is(err, testguard.Err) {
		t.Errorf("a test's daemon could be the VM's own: %v", err)
	}
}
