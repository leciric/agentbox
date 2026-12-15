package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/hubtest"
)

// A hub as the daemon's Connect service: given the hub's own address, the
// daemon finds its service, links, and instead of cloudflared dials the
// hub's tunnel endpoint, over which the hub relays to it and devices reach
// it, as they do through Connect's tunnel.
func TestConnectThroughAHub(t *testing.T) {
	t.Parallel()
	hub := hubtest.New(t)
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	d.srv.connect.mu.Lock()
	d.srv.connect.cloudflared = func(context.Context, func(string)) (string, error) {
		t.Error("cloudflared was started for a hub")
		return "", fmt.Errorf("no cloudflared")
	}
	d.srv.connect.mu.Unlock()
	ctx := context.Background()

	st, err := d.client.LinkConnect(ctx, api.ConnectLinkRequest{Service: hub.URL, Name: "Desk"})
	if err != nil {
		t.Fatal(err)
	}
	if st.Link == nil || !strings.HasPrefix(st.Link.VerificationURI, hub.ConnectService()+"/link") {
		t.Fatalf("a sign-in in progress: %+v", st)
	}
	if !slices.Contains(st.Services, hub.ConnectService()) || st.Services[0] != connect.DefaultService {
		t.Fatalf("the hub wasn't added to the services: %v", st.Services)
	}
	id := hub.ApproveConnectLink(st.Link.UserCode)
	deadline := time.Now().Add(15 * time.Second)
	for !(st.Linked && st.Tunnel == "running") {
		if time.Now().After(deadline) {
			t.Fatalf("never linked with its tunnel up: %+v", st)
		}
		time.Sleep(50 * time.Millisecond)
		if st, err = d.client.Connect(ctx); err != nil {
			t.Fatal(err)
		}
	}
	machineURL := hub.URL + hubapi.ConnectMachinePath(id)
	if st.Service != hub.ConnectService() || st.Hub != hub.URL || st.URL != machineURL || st.MachineID != id || st.Account.Email != "owner@example.com" {
		t.Fatalf("linked: %+v", st)
	}

	// The hub relays a mint over the tunnel; the device redeems through the
	// hub, with a proof for the address the hub gave.
	dev := connect.NewTestDevice()
	status, body := hub.ConnectRelay(id, "mint", &connect.Device{ID: "dev_1", Name: "Pixel", JKT: dev.JKT()})
	if status != 200 {
		t.Fatalf("mint: %d %s", status, body)
	}
	key, err := d.srv.connectKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var reply connect.Reply
	if err := connect.Verify(body, connect.TypReply, connect.PublicKey(key), &reply); err != nil || reply.Aud != hub.ConnectService() || reply.Credential == "" {
		t.Fatalf("the reply: %+v %v", reply, err)
	}
	redeemURL := machineURL + "/connect/redeem"
	post := func(proofURL string) (*http.Response, api.LANSession) {
		req, _ := http.NewRequest(http.MethodPost, redeemURL, strings.NewReader(fmt.Sprintf(`{"credential":%q,"bearer":true}`, reply.Credential)))
		req.Header.Set("DPoP", dev.Proof("POST", proofURL, time.Now()))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var sess api.LANSession
		_ = json.NewDecoder(resp.Body).Decode(&sess)
		return resp, sess
	}
	// A proof for Connect's kind of address isn't for this one.
	if resp, _ := post("https://ab-x.useagentbox.dev/connect/redeem"); resp.StatusCode != 401 {
		t.Fatalf("a proof for another address: %d", resp.StatusCode)
	}
	resp, sess := post(redeemURL)
	if resp.StatusCode != 200 || sess.Token == "" || !sess.Phone.Connect {
		t.Fatalf("redeem: %d %+v", resp.StatusCode, sess)
	}
	// The session reaches the phone API through the hub.
	req, _ := http.NewRequest(http.MethodGet, machineURL+"/lan/session", nil)
	req.Header.Set("Authorization", "Bearer "+sess.Token)
	got, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = got.Body.Close()
	if got.StatusCode != 200 {
		t.Fatalf("the session through the hub: %d", got.StatusCode)
	}
	// Only the phone API: not the daemon's own.
	if got, err := http.Get(machineURL + "/v1/agents"); err != nil || got.StatusCode == 200 {
		t.Fatalf("the daemon's API through the hub: %v %v", got, err)
	}

	// Signing out stops the connection to the hub.
	if _, err := d.client.UnlinkConnect(ctx); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if resp, err := http.Get(machineURL + "/connect/health"); err == nil && resp.StatusCode == http.StatusServiceUnavailable {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the machine still answers through the hub after signing out")
		}
	}
	st, _ = d.client.Connect(ctx)
	if st.Linked || !slices.Contains(st.Services, hub.ConnectService()) {
		t.Fatalf("after signing out: %+v", st)
	}
}

func TestConnectServicesAreConfigurable(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	list := []string{"https://hub.example.com/connect/", "https://hub.example.com/connect", connect.DefaultService, "https://other.example"}
	st, err := d.client.UpdateConnect(ctx, api.UpdateConnectRequest{Services: &list})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{connect.DefaultService, "https://hub.example.com/connect", "https://other.example"}; !slices.Equal(st.Services, want) {
		t.Fatalf("services = %v, want %v", st.Services, want)
	}
	bad := []string{"http://hub.example.com"}
	if _, err := d.client.UpdateConnect(ctx, api.UpdateConnectRequest{Services: &bad}); err == nil {
		t.Fatal("a plain-http service was kept")
	}
	none := []string{}
	if st, err = d.client.UpdateConnect(ctx, api.UpdateConnectRequest{Services: &none}); err != nil || !slices.Equal(st.Services, []string{connect.DefaultService}) {
		t.Fatalf("emptied: %v %v", st.Services, err)
	}
}
