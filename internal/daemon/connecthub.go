package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"agentbox/internal/connect"
	"agentbox/internal/remote"
	"agentbox/internal/state"
	"agentbox/internal/tunnel"
)

// A hub as this machine's Connect service (connect.go): the hub answers a
// link with its tunnel endpoint as the transport, and this machine dials it
// with the environment token the hub gave as its tunnel token (the same
// remote.Connector a hub environment uses, remote.go). Over that tunnel it
// serves only what Connect's Cloudflare Tunnel reaches, lanHandler with
// lanViaConnectHub: the phone API and /connect/relay and /connect/redeem,
// none of the daemon's own API. Devices reach it at the URL the hub gave,
// which the hub passes on through the tunnel.

// hubLink checks a hub's link answer: the machine's URL and the hub's are
// http(s) addresses, the machine's under the hub's, as is the service.
func hubLink(service string, l connect.Linked) (host, hub, machineURL string, err error) {
	hub = strings.TrimSuffix(l.Hub, "/")
	machineURL = strings.TrimSuffix(l.Machine.URL, "/")
	if err := validService(hub); err != nil {
		return "", "", "", err
	}
	if !strings.HasPrefix(machineURL, hub+"/") || !strings.HasPrefix(service, hub) {
		return "", "", "", fmt.Errorf("the address %q isn't the hub's (%s)", machineURL, hub)
	}
	u, err := url.Parse(machineURL)
	if err != nil || u.Host == "" {
		return "", "", "", fmt.Errorf("%q isn't an address", machineURL)
	}
	return u.Host, hub, machineURL, nil
}

// hubTunnel is the connection to the hub, as the tunnel the status shows.
type hubTunnel struct {
	c      *remote.Connector
	cancel context.CancelFunc
	url    string
}

func (h *hubTunnel) Status() tunnel.Status {
	st := h.c.Status()
	switch {
	case st.Connected:
		return tunnel.Status{State: tunnel.StateRunning, URL: h.url}
	case st.LastError != "":
		return tunnel.Status{State: tunnel.StateFailed, Error: st.LastError}
	}
	return tunnel.Status{State: tunnel.StateStarting}
}

func (h *hubTunnel) Stop() { h.cancel() }

func (s *Server) startConnectHubTunnel(ctx context.Context, c connectInfo, key string) *lanTunnel {
	hostname, _ := os.Hostname()
	cctx, cancel := context.WithCancel(ctx)
	conn := &remote.Connector{Hub: c.hub, Token: c.tunnelToken, Handler: s.lanHandler(lanViaConnectHub), Version: Version,
		Hostname: hostname, Log: s.cfg.Log}
	ht := &hubTunnel{c: conn, cancel: cancel, url: c.url}
	go conn.Run(cctx)
	// The connector says nothing when it connects or drops: the app hears
	// of it from here.
	go func() {
		var last string
		for {
			if st := ht.Status(); st.State != last {
				if last = st.State; last == tunnel.StateRunning {
					s.logf("connect: this computer is at %s, through the hub", c.url)
				}
				s.publishConnect()
			}
			select {
			case <-cctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}()
	s.logf("connect: connecting to the hub %s", c.hub)
	return &lanTunnel{key: key, origin: c.hub, t: ht}
}

// connectServices are the services this machine offers to sign in to:
// AgentBox's own, the one AGENTBOX_CONNECT_URL names, those added, and the
// one it is linked to, each once.
func (s *Server) connectServices(ctx context.Context) []string {
	out := []string{connect.DefaultService}
	add := func(v string) {
		if v = strings.TrimSuffix(strings.TrimSpace(v), "/"); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	add(os.Getenv("AGENTBOX_CONNECT_URL"))
	if raw, err := s.store.Setting(ctx, state.SettingConnectServices); err == nil && raw != "" {
		var saved []string
		if json.Unmarshal([]byte(raw), &saved) == nil {
			for _, v := range saved {
				add(v)
			}
		}
	}
	if v, err := s.store.Setting(ctx, state.SettingConnectService); err == nil {
		add(v)
	}
	return out
}

// setConnectServices keeps list as the services added; AgentBox's own and
// the one linked to are offered whatever it says.
func (s *Server) setConnectServices(ctx context.Context, list []string) error {
	keep := []string{}
	for _, v := range list {
		v = strings.TrimSuffix(strings.TrimSpace(v), "/")
		if v == "" || v == connect.DefaultService || slices.Contains(keep, v) {
			continue
		}
		if err := validService(v); err != nil {
			return err
		}
		keep = append(keep, v)
	}
	if len(keep) > 20 {
		return errors.New("that's more Connect services than anyone needs: 20 at most")
	}
	b, err := json.Marshal(keep)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, state.SettingConnectServices, string(b))
}

// addConnectService adds service to those offered.
func (s *Server) addConnectService(ctx context.Context, service string) error {
	list := s.connectServices(ctx)
	if slices.Contains(list, service) {
		return nil
	}
	return s.setConnectServices(ctx, append(list, service))
}
