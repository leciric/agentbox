package daemon

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// What a client needs to reach this computer on its own (the desktop's and
// the phone's shared connection runtime, desktop/src/shared/computers): an ID
// that stays the same whatever address it is reached at, and the addresses it
// is reached at right now. A client keeps the addresses as learned routes and
// tries them in order (LAN, tunnel, Connect, hub); before it sends its token
// to one, it asks GET /lan/hello there, which answers this computer's ID and
// proves this computer paired that client, so an address now someone else's
// never gets the token.

// computerID is this computer's ID for its clients, made the first time.
func (s *Server) computerID(ctx context.Context) (string, error) {
	id, err := s.store.Setting(ctx, state.SettingComputerID)
	if err != nil || id != "" {
		return id, err
	}
	s.computerIDMu.Lock()
	defer s.computerIDMu.Unlock()
	if id, err = s.store.Setting(ctx, state.SettingComputerID); err != nil || id != "" {
		return id, err
	}
	id = uuid.NewString()
	return id, s.store.SetSetting(ctx, state.SettingComputerID, id)
}

// lanComputer is this computer and the routes it is reached at now.
func (s *Server) lanComputer(ctx context.Context) (*api.LANComputer, error) {
	id, err := s.computerID(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.lanStatus(ctx)
	if err != nil {
		return nil, err
	}
	out := &api.LANComputer{ID: id, Name: s.shareName(ctx), Routes: []api.ComputerRoute{}}
	seen := map[string]bool{}
	add := func(kind, raw string) {
		origin := originOf(raw)
		if origin == "" || seen[origin] {
			return
		}
		seen[origin] = true
		out.Routes = append(out.Routes, api.ComputerRoute{Kind: kind, URL: origin})
	}
	if st.Enabled {
		for _, u := range st.URLs {
			switch {
			case u == st.Tunnel.URL:
				add(api.RouteTunnel, u)
			case s.cfg.PhoneURL != "" && u == s.cfg.PhoneURL:
				add(api.RouteHub, u)
			case st.Listening:
				add(api.RouteLAN, u)
			}
		}
	}
	if s.connectLinked(ctx) {
		if host, _ := s.store.Setting(ctx, state.SettingConnectHostname); host != "" {
			add(api.RouteConnect, "https://"+host)
		}
	}
	return out, nil
}

// originOf is raw's scheme and host, or "" when it isn't an http(s) address.
func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// lanHello answers GET /lan/hello: which computer this is, and, for a phone
// paired with it, the proof that it is the computer that paired it. It takes
// no secret, so the limiter on wrong tokens doesn't hold it back: a phone
// whose address another of its requests got held back (lanPhoneOf) still
// finds the route that works rather than taking every route for silent.
func (s *Server) lanHello(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	id, err := s.computerID(ctx)
	if err != nil {
		writeLANError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := api.ComputerHello{ID: id, Name: s.shareName(ctx)}
	q := r.URL.Query()
	if phone, nonce := q.Get("phone"), q.Get("nonce"); phone != "" {
		if len(nonce) < 16 || len(nonce) > 128 {
			writeLANError(w, http.StatusBadRequest, "a hello needs a nonce")
			return
		}
		hash, err := s.store.PhoneTokenHash(ctx, phone)
		switch {
		case errors.Is(err, state.ErrNotFound):
			// No proof: the client sends nothing here, and pairs again.
		case err != nil:
			writeLANError(w, http.StatusInternalServerError, err.Error())
			return
		default:
			out.Proof = api.HelloProof(hash, id, nonce)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	_ = writeJSON(w, http.StatusOK, out)
}
