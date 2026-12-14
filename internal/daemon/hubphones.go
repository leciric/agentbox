package daemon

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A phone signed in to this machine's hub account reaches it through the hub
// (hubapi/phone.go), not over the local network: the hub passes its requests
// down the tunnel below hubapi.EnvironmentPhonePath, saying which of its
// sessions asks (hubapi.HeaderPhone), and strips that header from every other
// request, so only the hub can say a request is a phone's.
//
// From there it is a phone like one paired with a QR code: the first request
// of a session adds it to the phones (state.HubPhone) with the scopes a new
// pairing gets, and every request after is held to the same allowlist,
// refusals and audit (lanAPI), under the same paths (/api/…, /lan/session,
// /lan/unpair, /lan/push), so the app speaks to it as it would on the local
// network. The hub decides who reaches the machine, as it already does for the
// account's desktop app with the whole API; the machine decides what a phone
// may do. Removing it on the computer remembers its session as revoked, so it
// can't come back until the phone signs in again.
//
// It doesn't depend on "Chat from your phone" being on: that opens a port on
// the local network (lan.go), and this opens nothing.

// hubPhoneKey carries the phone a hub request was resolved to, for
// lanPhoneOf.
type hubPhoneKey struct{}

// serveHubPhone serves a phone's request the hub passed through.
func (s *Server) serveHubPhone(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	session := r.Header.Get(hubapi.HeaderPhone)
	if session == "" {
		writeLANError(w, http.StatusForbidden, "only a phone signed in to the hub reaches "+hubapi.EnvironmentPhonePath)
		return
	}
	addr := cmp.Or(r.Header.Get(hubapi.HeaderPhoneAddr), "the hub")
	p, err := s.store.HubPhone(r.Context(), session, r.Header.Get(hubapi.HeaderPhoneName), r.Header.Get(hubapi.HeaderPhoneAccount))
	switch {
	case errors.Is(err, state.ErrPhoneRevoked):
		// 401: the app forgets this machine, as it does a revoked pairing.
		writeLANError(w, http.StatusUnauthorized, "this phone was removed from AgentBox on the computer: sign in again in the phone app to reach it")
		return
	case err != nil:
		writeLANError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if p.LastSeen.IsZero() {
		s.logf("phones: %s (%s) signed in through the hub as %s, from %s", p.Name, p.ID, p.HubAccount, addr)
		if err := s.store.SawPhone(r.Context(), p.ID, addr, time.Now()); err == nil {
			p.LastSeen, p.LastAddr = time.Now(), addr
			s.lan.mu.Lock()
			s.lan.seen[p.ID] = p.LastSeen
			s.lan.mu.Unlock()
		}
		s.publishLAN(r.Context())
	}
	r = r.WithContext(context.WithValue(r.Context(), hubPhoneKey{}, p))
	r.URL.Path = strings.TrimPrefix(r.URL.Path, hubapi.EnvironmentPhonePath)
	r.URL.RawPath = ""
	switch {
	case r.URL.Path == "/lan/session" && r.Method == http.MethodGet:
		_ = writeJSON(w, http.StatusOK, api.LANSession{Phone: lanPhone(p)})
	case r.URL.Path == "/lan/unpair" && r.Method == http.MethodPost:
		if err := s.dropPhone(r.Context(), p.ID); err != nil {
			writeLANError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/lan/push" || r.URL.Path == "/lan/push/test":
		s.lanPush(w, r, addr)
	case strings.HasPrefix(r.URL.Path, "/api/"):
		s.lanAPI(w, r, addr)
	default:
		writeLANError(w, http.StatusNotFound, "a phone reaches this machine's API under /api")
	}
}

// dropPhone removes a phone and ends whatever it has open.
func (s *Server) dropPhone(ctx context.Context, id string) error {
	if err := s.store.RemovePhone(ctx, id); err != nil {
		return err
	}
	s.lan.mu.Lock()
	for cancel := range s.lan.open[id] {
		(*cancel)()
	}
	delete(s.lan.seen, id)
	s.lan.mu.Unlock()
	s.publishLAN(ctx)
	return nil
}
