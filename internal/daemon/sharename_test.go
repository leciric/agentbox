package daemon

import (
	"context"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/hostos"
	"agentbox/internal/state"
)

func TestDefaultShareName(t *testing.T) {
	t.Setenv(hostos.NameEnv, "Leandro's  Gaming PC")
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	want := "ab-leandro-s-gaming-pc"
	for _, set := range []string{"", "AgentBox", "AGENTBOX", " agentbox "} {
		if set != "" {
			if err := d.srv.store.SetSetting(ctx, state.SettingShareName, set); err != nil {
				t.Fatal(err)
			}
		}
		if got := d.srv.shareName(ctx); got != want {
			t.Errorf("shareName() with %q stored = %q, want %q", set, got, want)
		}
	}
	if err := d.srv.store.SetSetting(ctx, state.SettingShareName, "Alice's AgentBox"); err != nil {
		t.Fatal(err)
	}
	if got := d.srv.shareName(ctx); got != "Alice's AgentBox" {
		t.Errorf("a name the user set = %q", got)
	}
	t.Setenv(hostos.NameEnv, "")
	if err := d.srv.store.SetSetting(ctx, state.SettingShareName, ""); err != nil {
		t.Fatal(err)
	}
	if got := d.srv.shareName(ctx); got == "" || got[:3] != "ab-" {
		t.Errorf("shareName() with no computer name = %q", got)
	}
}

// Two AgentBoxes paired: a rename on either reaches the other at once while
// they are connected, and on the next connection when it wasn't heard.
func TestShareRenameReachesPeers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	owner := startTestDaemon(t, t.TempDir(), fakeIncus)
	peer := startTestDaemon(t, t.TempDir(), fakeIncus)
	owner.srv.lan.mu.Lock()
	owner.srv.lan.own = true
	owner.srv.lan.addresses = func() []string { return []string{"127.0.0.1"} }
	owner.srv.lan.mu.Unlock()
	if err := owner.srv.store.AddProject(ctx, state.Project{Name: "shared", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	port, on, ownerName, peerName := freePort(t), true, "ab-owner", "ab-peer"
	if _, err := owner.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on, Port: &port}); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.client.UpdateShare(ctx, api.UpdateShareRequest{Name: &ownerName}); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.client.UpdateShare(ctx, api.UpdateShareRequest{Name: &peerName}); err != nil {
		t.Fatal(err)
	}
	pairing, err := owner.client.PairShare(ctx)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := peer.client.AddShareRemote(ctx, pairing.Link)
	if err != nil || remote.Name != ownerName {
		t.Fatalf("AddShareRemote() = %+v, %v", remote, err)
	}
	st, _ := owner.client.Share(ctx)
	peerID := st.Peers[0].ID
	if _, err := owner.client.UpdateSharePeer(ctx, peerID, api.UpdateSharePeerRequest{Projects: &[]string{"shared"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the peer connected", func() bool { return owner.srv.peering.online(peerID) })

	ownerSeen := func() string {
		st, _ := peer.client.Share(ctx)
		if len(st.Remotes) == 0 {
			return ""
		}
		return st.Remotes[0].Name
	}
	peerSeen := func() string {
		st, _ := owner.client.Share(ctx)
		if len(st.Peers) == 0 {
			return ""
		}
		return st.Peers[0].Name
	}
	if got := peerSeen(); got != peerName {
		t.Fatalf("the owner calls the peer %q, want %q", got, peerName)
	}

	// Online: both renames arrive at once.
	newOwner, newPeer := "ab-owner-renamed", "ab-peer-renamed"
	if _, err := owner.client.UpdateShare(ctx, api.UpdateShareRequest{Name: &newOwner}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the peer to see the owner's new name", func() bool { return ownerSeen() == newOwner })
	waitFor(t, "the peer connected again", func() bool { return owner.srv.peering.online(peerID) })
	if _, err := peer.client.UpdateShare(ctx, api.UpdateShareRequest{Name: &newPeer}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner to see the peer's new name", func() bool { return peerSeen() == newPeer })
	projects, _ := peer.client.Projects(ctx)
	for _, p := range projects {
		if p.Remote != nil && p.Remote.Owner != newOwner {
			t.Errorf("the shared project names its owner %q, want %q", p.Remote.Owner, newOwner)
		}
	}

	// Not heard (each renamed while the other wasn't listening): the next
	// connection brings it.
	offOwner, offPeer := "ab-owner-offline", "ab-peer-offline"
	if err := owner.srv.store.SetSetting(ctx, state.SettingShareName, offOwner); err != nil {
		t.Fatal(err)
	}
	if err := peer.srv.store.SetSetting(ctx, state.SettingShareName, offPeer); err != nil {
		t.Fatal(err)
	}
	rs, _ := peer.srv.store.ShareRemotes(ctx)
	peer.srv.runRemoteFrom(peer.srv.runCtx, rs[0], peer.srv.remoteConn(rs[0].ID))
	waitFor(t, "the owner's name on reconnect", func() bool { return ownerSeen() == offOwner })
	waitFor(t, "the peer's name on reconnect", func() bool { return peerSeen() == offPeer })
}
