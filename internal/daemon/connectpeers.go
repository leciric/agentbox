package daemon

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/state"
)

// The account's other computers, which the app opens as the phone app does
// (internal/connect/peers.go): signed in to AgentBox Connect, this machine
// lists them (GET /v1/connect/machines) and, asked to open one, gets a
// one-time credential for it through the service and redeems it with that
// computer for the same phone API session a signed-in phone gets (POST
// /v1/connect/machines/{id}/open). Sessions are kept per computer, so opening
// one again asks nothing; a session the computer ended is asked for again.
// The app then reaches the computer through this daemon, over that session:
// its agents and sessions in this computer's projects, or the whole of it
// in a window switched to it (connectview.go).

// connectPeer is this machine's session with another computer.
type connectPeer struct {
	Origin string `json:"origin"`
	Token  string `json:"token"`
}

func (s *Server) connectPeers(ctx context.Context) map[string]connectPeer {
	out := map[string]connectPeer{}
	raw, _ := s.secrets().Setting(ctx, state.SettingConnectPeers)
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

func (s *Server) saveConnectPeers(ctx context.Context, peers map[string]connectPeer) error {
	b, err := json.Marshal(peers)
	if err != nil {
		return err
	}
	return s.secrets().SetSetting(ctx, state.SettingConnectPeers, string(b))
}

// connectClientKey is the P-256 key this machine reaches the others with,
// made the first time.
func (s *Server) connectClientKey(ctx context.Context) (*ecdsa.PrivateKey, error) {
	raw, err := s.secrets().Setting(ctx, state.SettingConnectClientKey)
	if err != nil {
		return nil, err
	}
	if raw != "" {
		return connect.DecodeClientKey(raw)
	}
	k, err := connect.NewClientKey()
	if err != nil {
		return nil, err
	}
	return k, s.secrets().SetSetting(ctx, state.SettingConnectClientKey, connect.EncodeClientKey(k))
}

var errConnectNotLinked = errors.New("this computer isn't signed in to AgentBox Connect: sign in under Settings → Connect")

// connectMachinesTTL is how long the account's list of computers stands.
const connectMachinesTTL = 10 * time.Second

// lastConnectMachines is the account's other computers for showing: the last
// list at once, dated, with the service asked again behind it (lastreads.go):
// with no network they are still the user's computers.
func (s *Server) lastConnectMachines(ctx context.Context, c connectInfo, since int) (lastRead[[]connect.Peer], error) {
	return readLast(ctx, s.last, lastAsk[[]connect.Peer]{
		kind: lastMachines, owner: state.LastReadConnect, key: c.link.Machine, since: since,
		ttl:     func([]connect.Peer) time.Duration { return connectMachinesTTL },
		read:    s.connectClient(c).Peers,
		changed: func() { s.publishConnect() },
	})
}

func (s *Server) listConnectMachines(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	since := s.last.since()
	c, linked, err := s.connectInfo(ctx)
	if !linked {
		return writeJSON(w, http.StatusOK, api.ConnectMachines{Machines: []api.ConnectMachine{}})
	}
	if err != nil {
		return err
	}
	got, err := s.lastConnectMachines(ctx, c, since)
	if err != nil {
		return err
	}
	peers := got.Value
	have := s.connectPeers(ctx)
	out := api.ConnectMachines{Machines: make([]api.ConnectMachine, 0, len(peers)), FetchedAt: &got.At, Stale: got.Stale}
	s.connect.mu.Lock()
	for _, p := range peers {
		m := api.ConnectMachine{ID: p.ID, Name: p.Name, Hostname: p.Hostname, URL: p.URL, Version: p.Version}
		if p.LastSeenAt > 0 {
			m.LastSeen = time.Unix(p.LastSeenAt, 0)
		}
		_, m.Connected = have[p.ID]
		if b, ok := s.connect.peerWaits[p.ID]; ok && time.Now().Unix() < b.ExpiresAt {
			m.ApprovalCode = b.ApprovalCode
		}
		out.Machines = append(out.Machines, m)
	}
	s.connect.mu.Unlock()
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) openConnectMachine(w http.ResponseWriter, r *http.Request) error {
	out, err := s.openConnectPeer(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// openConnectPeer is this computer's session with computer id, a new one if it
// has none that stands. One caller at a time for each computer: it keeps one
// credential for this one, the newest asked for, so of two opening it at once
// the first was refused. The second finds the first's session.
func (s *Server) openConnectPeer(ctx context.Context, id string) (api.ConnectOpen, error) {
	defer s.connect.opening.lock(id)()
	c, linked, err := s.connectInfo(ctx)
	if !linked {
		return api.ConnectOpen{}, errConnectNotLinked
	}
	if err != nil {
		return api.ConnectOpen{}, err
	}
	peers := s.connectPeers(ctx)
	if p, ok := peers[id]; ok {
		switch err := s.checkConnectPeer(ctx, p); {
		case err == nil:
			return api.ConnectOpen{URL: p.Origin, Token: p.Token}, nil
		case errors.Is(err, errPeerEnded):
			delete(peers, id)
			_ = s.saveConnectPeers(ctx, peers)
		default:
			return api.ConnectOpen{}, err
		}
	}
	key, err := s.connectClientKey(ctx)
	if err != nil {
		return api.ConnectOpen{}, err
	}
	// A credential still waiting for approval is tried again; otherwise a
	// new one.
	s.connect.mu.Lock()
	b, waiting := s.connect.peerWaits[id]
	s.connect.mu.Unlock()
	if !waiting || time.Now().Unix() >= b.ExpiresAt {
		if b, err = s.connectClient(c).BootstrapPeer(ctx, id, key); err != nil {
			return api.ConnectOpen{}, err
		}
	}
	sess, err := connect.Redeem(ctx, s.connect.http, key, b.RedeemURL, b.Credential)
	var approval *connect.ErrApproval
	if errors.As(err, &approval) {
		b.ApprovalCode = approval.Code
		s.connect.mu.Lock()
		s.connect.peerWaits[id] = b
		s.connect.mu.Unlock()
		return api.ConnectOpen{ApprovalCode: approval.Code}, nil
	}
	s.connect.mu.Lock()
	delete(s.connect.peerWaits, id)
	s.connect.mu.Unlock()
	if err != nil {
		return api.ConnectOpen{}, err
	}
	u, err := url.Parse(b.RedeemURL)
	if err != nil || u.Host == "" {
		return api.ConnectOpen{}, fmt.Errorf("the service gave no address for that computer: %q", b.RedeemURL)
	}
	// Its address is what the redeem URL is under: its own hostname on
	// Connect, a path under the hub on a hub.
	p := connectPeer{Origin: strings.TrimSuffix(u.Scheme+"://"+u.Host+u.Path, "/connect/redeem"), Token: sess.Token}
	peers = s.connectPeers(ctx)
	peers[id] = p
	if err := s.saveConnectPeers(ctx, peers); err != nil {
		return api.ConnectOpen{}, err
	}
	s.logf("connect: this computer has a session with %s", p.Origin)
	return api.ConnectOpen{URL: p.Origin, Token: p.Token}, nil
}

var errPeerEnded = errors.New("that computer ended this one's session")

// checkConnectPeer asks the computer whether the session still stands: a
// 401 is a session it ended (this machine was removed there, or unlinked).
func (s *Server) checkConnectPeer(ctx context.Context, p connectPeer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.Origin+"/lan/session", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.Token)
	hc := s.connect.http
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s can't be reached: is it on, with AgentBox running? (%w)", p.Origin, err)
	}
	_ = res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return errPeerEnded
	case res.StatusCode == http.StatusBadGateway || res.StatusCode == http.StatusServiceUnavailable || res.StatusCode == 530:
		return fmt.Errorf("%s can't be reached: is it on, with AgentBox running?", p.Origin)
	case res.StatusCode >= 300:
		return fmt.Errorf("%s answered %d", p.Origin, res.StatusCode)
	}
	return nil
}

// forgetConnectPeers drops every session with the others and their list, as
// signing out does: unlinking tells them to end those sessions (connect/).
func (s *Server) forgetConnectPeers(ctx context.Context) {
	_ = s.secrets().SetSetting(ctx, state.SettingConnectPeers, "")
	s.last.forget(state.LastReadConnect)
	s.connect.mu.Lock()
	clear(s.connect.peerWaits)
	s.connect.mu.Unlock()
}
