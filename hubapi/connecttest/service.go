// Package connecttest is a stand-in for the hosted AgentBox Connect service
// (connect/ at the top of this repository), for the tests of both sides that
// speak to it: the hub and the daemon. It checks every signature and proof as
// the service does, so a message the service would refuse is refused here.
//
// It has what a computer needs to link (approved at once, onto the account
// AccountFor says), and the hubs on an account. There are no phones, no pages
// and no tunnels.
package connecttest

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/hubapi/connectproto"
)

// Service is the stand-in, at URL.
type Service struct {
	URL string
	// AccountFor is the account, an email, a computer named name links to.
	AccountFor func(name string) string

	http *httptest.Server
	key  ed25519.PrivateKey

	mu       sync.Mutex
	nonces   connectproto.Nonces
	n        int
	down     bool
	noHubs   bool
	machines []*machine
	hubs     []*hub
	links    map[string]*machine // a computer linking, by the link's ID
	codes    map[string]*hub     // a hub waiting to be claimed, by its code
	asked    []string
}

type machine struct {
	ID, Name, Key, Account, verifier string
}

type hub struct {
	ID, Name, URL, Key, Account, Computer string
	Added                                 int
}

// New is a service that is up until Close.
func New() *Service {
	k, err := connectproto.NewKey()
	if err != nil {
		panic(err)
	}
	s := &Service{key: k, links: map[string]*machine{}, codes: map[string]*hub{}, AccountFor: func(string) string { return "ana@example.com" }}
	s.http = httptest.NewServer(http.HandlerFunc(s.serve))
	s.URL = s.http.URL
	return s
}

func (s *Service) Close() { s.http.Close() }

// SetDown makes it answer nothing but 503.
func (s *Service) SetDown(down bool) { s.locked(func() { s.down = down }) }

// SetNoHubs makes it a service from before hubs could be on an account.
func (s *Service) SetNoHubs(old bool) { s.locked(func() { s.noHubs = old }) }

// Asked are the calls it got, "METHOD path", and forgets them.
func (s *Service) Asked() (out []string) {
	s.locked(func() { out, s.asked = s.asked, nil })
	return out
}

// Hubs are the IDs of the hubs on an account.
func (s *Service) Hubs(account string) (out []string) {
	s.locked(func() {
		for _, h := range s.hubs {
			if h.Account == account {
				out = append(out, h.ID)
			}
		}
	})
	return out
}

// Unlink takes the computer called name off its account, as the account page
// does, and tells the account's hubs, answering what each said ("" for done).
func (s *Service) Unlink(name string) []string {
	var gone *machine
	s.locked(func() {
		if i := slices.IndexFunc(s.machines, func(m *machine) bool { return m.Name == name }); i >= 0 {
			gone = s.machines[i]
			s.machines = slices.Delete(s.machines, i, i+1)
		}
	})
	if gone == nil {
		return []string{"no computer " + name}
	}
	return s.tell(gone)
}

func (s *Service) tell(gone *machine) (out []string) {
	for _, h := range s.hubsOf(gone.Account) {
		_, _, err := s.relay(h, "revoke", &connectproto.Device{ID: "machine_" + gone.ID})
		out = append(out, errText(err))
	}
	return out
}

// RemoveHub takes a hub off its account, as the account page does, and tells
// it, answering what it said.
func (s *Service) RemoveHub(id string) string {
	var gone *hub
	s.locked(func() {
		if i := slices.IndexFunc(s.hubs, func(h *hub) bool { return h.ID == id }); i >= 0 {
			gone = s.hubs[i]
			s.hubs = slices.Delete(s.hubs, i, i+1)
		}
	})
	if gone == nil {
		return "no such hub"
	}
	_, _, err := s.relay(gone, "unlink", nil)
	return errText(err)
}

// MoveHub changes where a hub is, which the service never does by itself: a
// service somebody took over.
func (s *Service) MoveHub(id, to string) {
	s.locked(func() {
		for _, h := range s.hubs {
			if h.ID == id {
				h.URL = to
			}
		}
	})
}

// Ask is what a computer signed in to account does to add the hub at url: it
// answers the page the hub's admin allows it on.
func (s *Service) Ask(account, hubURL, name string) string {
	code := connectproto.Random(24)
	s.locked(func() {
		s.codes[code] = &hub{Name: name, URL: strings.TrimRight(hubURL, "/"), Account: account, Computer: "Desk"}
	})
	return strings.TrimRight(hubURL, "/") + hubapi.PathAccountPage + "?" + url.Values{"service": {s.URL}, "code": {code}}.Encode()
}

// AddComputer links a computer without its own side of it, answering its ID.
func (s *Service) AddComputer(account, name string) string {
	m := &machine{Name: name, Account: account}
	s.locked(func() { s.addMachine(m) })
	return m.ID
}

// Relay sends hub id a request signed as the service's, answering the status
// and the reply.
func (s *Service) Relay(id, op string, d *connectproto.Device) (int, connectproto.Reply, error) {
	var h *hub
	s.locked(func() {
		if i := slices.IndexFunc(s.hubs, func(h *hub) bool { return h.ID == id }); i >= 0 {
			h = s.hubs[i]
		}
	})
	if h == nil {
		return 0, connectproto.Reply{}, fmt.Errorf("no hub %s", id)
	}
	return s.relay(h, op, d)
}

// SignRelay is the request Relay sends, signed by key, or the service's own
// for nil.
func (s *Service) SignRelay(r connectproto.RelayRequest, key ed25519.PrivateKey) string {
	if key == nil {
		key = s.key
	}
	out, err := connectproto.Sign(key, connectproto.TypRelay, r)
	if err != nil {
		panic(err)
	}
	return out
}

func (s *Service) locked(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
}

func (s *Service) hubsOf(account string) (out []*hub) {
	s.locked(func() {
		for _, h := range s.hubs {
			if h.Account == account {
				out = append(out, h)
			}
		}
	})
	return out
}

// addMachine adds m, or the one that linked before with its key. s.mu is held.
func (s *Service) addMachine(m *machine) {
	if i := slices.IndexFunc(s.machines, func(x *machine) bool { return m.Key != "" && x.Key == m.Key }); i >= 0 {
		m.ID = s.machines[i].ID
		s.machines[i] = m
		return
	}
	s.n++
	m.ID = fmt.Sprintf("m%09d", s.n)
	s.machines = append(s.machines, m)
}

func (s *Service) relay(h *hub, op string, d *connectproto.Device) (int, connectproto.Reply, error) {
	now := time.Now()
	req := connectproto.RelayRequest{Iss: s.URL, Aud: h.ID, Sub: accountID(h.Account), Op: op, JTI: connectproto.Random(18), Iat: now.Unix(), Exp: now.Add(time.Minute).Unix(), Device: d}
	res, err := http.Post(h.URL+hubapi.PathAccountRelay, "application/jwt", strings.NewReader(s.SignRelay(req, nil)))
	if err != nil {
		return 0, connectproto.Reply{}, err
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		return res.StatusCode, connectproto.Reply{}, fmt.Errorf("%s refused: %s", h.Name, e.Error)
	}
	var reply connectproto.Reply
	if err := connectproto.Verify(string(body), connectproto.TypReply, h.Key, &reply); err != nil {
		return res.StatusCode, reply, fmt.Errorf("the answer isn't signed by %s: %w", h.Name, err)
	}
	if reply.InReplyTo != req.JTI || reply.Iss != h.ID || reply.Aud != s.URL {
		return res.StatusCode, reply, fmt.Errorf("the answer from %s isn't to this request", h.Name)
	}
	return res.StatusCode, reply, nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func accountID(email string) string { return "acct_" + strings.ReplaceAll(email, "@", "_") }

func accountJSON(email string) map[string]string {
	return map[string]string{"id": accountID(email), "email": email, "name": email}
}

func hubJSON(h *hub) map[string]any {
	return map[string]any{"id": h.ID, "name": h.Name, "url": h.URL, "createdAt": h.Added}
}

func (s *Service) machineJSON(m *machine) map[string]any {
	host := "ab-" + m.ID + ".example.dev"
	return map[string]any{"id": m.ID, "name": m.Name, "hostname": host, "url": "https://" + host}
}

func (s *Service) serve(w http.ResponseWriter, r *http.Request) {
	answer := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	fail := func(status int, code, msg string) {
		answer(status, map[string]string{"error": code, "message": msg})
	}
	var down, noHubs bool
	s.locked(func() {
		s.asked = append(s.asked, r.Method+" "+r.URL.Path)
		down, noHubs = s.down, s.noHubs
	})
	if down {
		fail(http.StatusServiceUnavailable, "server_error", "Down.")
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 16<<10))
	b := map[string]string{}
	if len(bytes.TrimSpace(raw)) > 0 {
		_ = json.Unmarshal(raw, &b)
	}
	route := r.Method + " " + r.URL.Path
	if noHubs && (strings.HasPrefix(r.URL.Path, "/v1/machine/hubs") || strings.HasPrefix(r.URL.Path, "/v1/hub")) {
		fail(http.StatusNotFound, "not_found", "There is nothing here.")
		return
	}
	switch route {
	case "POST /v1/link":
		id := connectproto.Random(12)
		s.locked(func() {
			s.links[id] = &machine{Name: b["name"], Key: b["publicKey"], Account: s.AccountFor(b["name"]), verifier: b["codeChallenge"]}
		})
		answer(http.StatusOK, map[string]any{"linkId": id, "userCode": "BCDF-GHJK", "verificationUri": s.URL + "/link", "interval": 1, "expiresIn": 900})
		return
	case "POST /v1/link/token":
		var m *machine
		s.locked(func() {
			if m = s.links[b["linkId"]]; m != nil && connectproto.Challenge(b["codeVerifier"]) == m.verifier {
				delete(s.links, b["linkId"])
				s.addMachine(m)
			} else {
				m = nil
			}
		})
		if m == nil {
			fail(http.StatusBadRequest, "expired_token", "That link request is gone.")
			return
		}
		answer(http.StatusOK, map[string]any{"machine": s.machineJSON(m), "account": accountJSON(m.Account), "tunnelToken": "tunnel-token",
			"serviceKey": connectproto.PublicKey(s.key), "service": s.URL})
		return
	case "POST /v1/hub/link":
		var h *hub
		s.locked(func() { h = s.codes[b["code"]] })
		if h == nil {
			fail(http.StatusNotFound, "expired_token", "That request to add the hub has expired or was used already.")
			return
		}
		answer(http.StatusOK, map[string]any{"url": h.URL, "name": h.Name, "computer": h.Computer, "account": accountJSON(h.Account)})
		return
	case "POST /v1/hub/link/claim":
		if _, why := s.signed(r, "AgentBox-Hub", connectproto.TypHubAuth, func(string) string { return b["publicKey"] }); why != "" {
			fail(http.StatusUnauthorized, "invalid_token", why)
			return
		}
		var h *hub
		s.locked(func() {
			if h = s.codes[b["code"]]; h == nil {
				return
			}
			delete(s.codes, b["code"])
			h.Key = b["publicKey"]
			s.n++
			h.ID, h.Added = fmt.Sprintf("hub_%d", s.n), s.n
			s.hubs = slices.DeleteFunc(s.hubs, func(x *hub) bool {
				if x.Account != h.Account || x.URL != h.URL {
					return false
				}
				if x.Key == h.Key {
					h.ID = x.ID
				}
				return true
			})
			s.hubs = append(s.hubs, h)
		})
		if h == nil {
			fail(http.StatusNotFound, "expired_token", "That request to add the hub has expired or was used already.")
			return
		}
		answer(http.StatusOK, map[string]any{"hub": hubJSON(h), "account": accountJSON(h.Account), "serviceKey": connectproto.PublicKey(s.key), "service": s.URL})
		return
	}

	if strings.HasPrefix(r.URL.Path, "/v1/hub") {
		s.serveHub(r, answer, fail)
		return
	}
	s.serveMachine(r, b, answer, fail)
}

func (s *Service) serveHub(r *http.Request, answer func(int, any), fail func(int, string, string)) {
	var h *hub
	_, why := s.signed(r, "AgentBox-Hub", connectproto.TypHubAuth, func(iss string) string {
		s.locked(func() {
			if i := slices.IndexFunc(s.hubs, func(x *hub) bool { return x.ID == iss }); i >= 0 {
				h = s.hubs[i]
			}
		})
		if h == nil {
			return ""
		}
		return h.Key
	})
	switch {
	case h == nil && why != errNoSignature:
		fail(http.StatusNotFound, "unlinked", "This hub is no longer on that AgentBox Connect account.")
	case why != "":
		fail(http.StatusUnauthorized, "invalid_token", why)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/hub/computers":
		computers := []map[string]string{}
		s.locked(func() {
			for _, m := range s.machines {
				if m.Account == h.Account {
					computers = append(computers, map[string]string{"id": "machine_" + m.ID, "name": m.Name})
				}
			}
		})
		answer(http.StatusOK, map[string]any{"computers": computers})
	case r.Method == http.MethodDelete && r.URL.Path == "/v1/hub":
		s.locked(func() { s.hubs = slices.DeleteFunc(s.hubs, func(x *hub) bool { return x == h }) })
		answer(http.StatusOK, map[string]any{})
	default:
		fail(http.StatusNotFound, "not_found", "There is nothing here.")
	}
}

func (s *Service) serveMachine(r *http.Request, b map[string]string, answer func(int, any), fail func(int, string, string)) {
	var m *machine
	_, why := s.signed(r, "AgentBox-Machine", connectproto.TypMachineAuth, func(iss string) string {
		s.locked(func() {
			if i := slices.IndexFunc(s.machines, func(x *machine) bool { return x.ID == iss }); i >= 0 {
				m = s.machines[i]
			}
		})
		if m == nil {
			return ""
		}
		return m.Key
	})
	switch {
	case m == nil && why != errNoSignature:
		fail(http.StatusNotFound, "unlinked", "This computer is no longer linked to an AgentBox Connect account.")
		return
	case why != "":
		fail(http.StatusUnauthorized, "invalid_token", why)
		return
	}
	ownHub := func(id string) *hub {
		for _, h := range s.hubsOf(m.Account) {
			if h.ID == id {
				return h
			}
		}
		return nil
	}
	path, isHub := strings.CutPrefix(r.URL.Path, "/v1/machine/hubs/")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/machine/heartbeat", r.Method == http.MethodGet && r.URL.Path == "/v1/machine":
		answer(http.StatusOK, map[string]any{"machine": s.machineJSON(m), "account": accountJSON(m.Account)})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/machine/machines":
		others := []map[string]any{}
		s.locked(func() {
			for _, x := range s.machines {
				if x.Account == m.Account && x != m {
					others = append(others, s.machineJSON(x))
				}
			}
		})
		answer(http.StatusOK, map[string]any{"machines": others})
	case r.Method == http.MethodDelete && r.URL.Path == "/v1/machine":
		s.locked(func() { s.machines = slices.DeleteFunc(s.machines, func(x *machine) bool { return x == m }) })
		s.tell(m)
		answer(http.StatusOK, map[string]any{})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/machine/hubs":
		hubs := []map[string]any{}
		for _, h := range s.hubsOf(m.Account) {
			hubs = append(hubs, hubJSON(h))
		}
		answer(http.StatusOK, map[string]any{"hubs": hubs})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/machine/hubs":
		var info hubapi.HubInfo
		res, err := http.Get(strings.TrimRight(b["url"], "/") + hubapi.PathInfo)
		if err == nil {
			_ = json.NewDecoder(res.Body).Decode(&info)
			_ = res.Body.Close()
		}
		switch {
		case err != nil:
			fail(http.StatusServiceUnavailable, "hub_offline", b["url"]+" can't be reached from the internet.")
		case !info.Accounts:
			fail(http.StatusConflict, "hub_too_old", "The hub at "+b["url"]+" is too old to be on an account: update it (agentbox-hub), then add it again.")
		default:
			u, _ := url.Parse(b["url"])
			name := b["name"]
			if name == "" {
				name = u.Host
			}
			answer(http.StatusOK, map[string]any{"approveUrl": s.Ask(m.Account, b["url"], name), "url": b["url"], "name": name, "expiresIn": 900})
		}
	case isHub && r.Method == http.MethodDelete && ownHub(path) != nil:
		s.RemoveHub(path)
		answer(http.StatusOK, map[string]any{})
	case isHub && r.Method == http.MethodPost && strings.HasSuffix(path, "/bootstrap") && ownHub(strings.TrimSuffix(path, "/bootstrap")) != nil:
		h := ownHub(strings.TrimSuffix(path, "/bootstrap"))
		proof, err := connectproto.VerifyDPoP(r.Header.Get("DPoP"), r.Method, s.URL+r.URL.Path, time.Now(), &s.nonces)
		if err != nil {
			fail(http.StatusUnauthorized, "invalid_dpop_proof", err.Error())
			return
		}
		status, reply, err := s.relay(h, "mint", &connectproto.Device{ID: "machine_" + m.ID, Name: m.Name, JKT: proof.JKT})
		switch {
		case status == 0:
			fail(http.StatusServiceUnavailable, "hub_offline", h.Name+" can't be reached from the internet.")
		case err != nil:
			fail(http.StatusForbidden, "hub_refused", err.Error())
		default:
			answer(http.StatusOK, map[string]any{"hub": hubJSON(h), "credential": reply.Credential, "expiresAt": reply.ExpiresAt, "redeemUrl": h.URL + hubapi.PathAccountRedeem})
		}
	default:
		fail(http.StatusNotFound, "not_found", "There is nothing here.")
	}
}

const errNoSignature = "no signature"

// signed checks a request's own signature, by the key keyOf says is iss's, and
// answers iss, or why not.
func (s *Service) signed(r *http.Request, scheme, typ string, keyOf func(iss string) string) (iss, why string) {
	have, compact, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if have != scheme {
		return "", errNoSignature
	}
	var claimed struct {
		Iss string `json:"iss"`
	}
	if parts := strings.Split(compact, "."); len(parts) == 3 {
		if p, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
			_ = json.Unmarshal(p, &claimed)
		}
	}
	var p struct {
		Aud string `json:"aud"`
		Htm string `json:"htm"`
		Htu string `json:"htu"`
		Iat int64  `json:"iat"`
		JTI string `json:"jti"`
	}
	if err := connectproto.Verify(compact, typ, keyOf(claimed.Iss), &p); err != nil {
		return claimed.Iss, err.Error()
	}
	skew := time.Since(time.Unix(p.Iat, 0)).Abs()
	switch {
	case p.Aud != s.URL || p.Htm != r.Method || p.Htu != s.URL+r.URL.Path:
		return claimed.Iss, "that signature is for another request"
	case skew > connectproto.ClockSkew:
		return claimed.Iss, "that signature is too old"
	case !s.nonces.Use(scheme+claimed.Iss+p.JTI, time.Unix(p.Iat, 0).Add(2*connectproto.ClockSkew)):
		return claimed.Iss, "that signature was used already"
	}
	return claimed.Iss, ""
}
