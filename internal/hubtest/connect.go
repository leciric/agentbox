package hubtest

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"agentbox/hubapi"
	"agentbox/hubapi/connectproto"
)

// The hub as an AgentBox Connect service, standing in for
// hub/internal/hub/connectapi.go as far as a linking daemon needs it: the
// machine API (link, heartbeat, unlink), relaying to a linked machine over
// its tunnel, and passing devices' requests on to it. A link is approved
// when the test says so (ApproveConnectLink), signatures on the machine's
// own calls aren't checked, and every link belongs to usr_test. The device
// sign-in isn't here: what a hub's sign-in decides is the hub's business,
// and its tests have it.

type connectState struct {
	key   ed25519.PrivateKey
	links map[string]*connectLink // by user code
}

type connectLink struct {
	id, code, challenge, name, publicKey string
	approved                             bool
	env                                  *environment
	token                                string
}

// ConnectService is the stand-in's Connect service URL.
func (h *Hub) ConnectService() string { return h.URL + hubapi.ConnectPath }

func (h *Hub) registerConnect(mux *http.ServeMux) {
	k, err := connectproto.NewKey()
	if err != nil {
		panic(err)
	}
	h.cx = connectState{key: k, links: map[string]*connectLink{}}
	p := hubapi.ConnectPath
	wk := func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"service": h.ConnectService(), "issuer": h.ConnectService(), "hub": true})
	}
	mux.HandleFunc("GET "+hubapi.ConnectWellKnown, wk)
	mux.HandleFunc("GET "+p+hubapi.ConnectWellKnown, wk)
	mux.HandleFunc("POST "+p+"/v1/link", h.connectLinkStart)
	mux.HandleFunc("POST "+p+"/v1/link/token", h.connectLinkToken)
	mux.HandleFunc("POST "+p+"/v1/machine/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"machine": map[string]string{}, "account": connectAccount()})
	})
	mux.HandleFunc("DELETE "+p+"/v1/machine", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc(p+"/m/{id}/{path...}", h.connectMachineProxy)
}

func connectAccount() map[string]string {
	return map[string]string{"id": "usr_test", "email": "owner@example.com", "name": "Owner"}
}

func connectErr(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code, "message": code})
}

func (h *Hub) connectLinkStart(w http.ResponseWriter, r *http.Request) {
	var b map[string]string
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&b)
	h.mu.Lock()
	h.nextID++
	l := &connectLink{id: fmt.Sprintf("link_%d", h.nextID), code: fmt.Sprintf("CODE-%04d", h.nextID), challenge: b["codeChallenge"],
		name: b["name"], publicKey: b["publicKey"]}
	h.cx.links[l.code] = l
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"linkId": l.id, "userCode": l.code, "verificationUri": h.ConnectService() + "/link?code=" + l.code,
		"interval": 1, "expiresIn": 600})
}

// ConnectLinks are the user codes of the machines waiting to be linked.
func (h *Hub) ConnectLinks() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for code, l := range h.cx.links {
		if !l.approved {
			out = append(out, code)
		}
	}
	return out
}

// ApproveConnectLink approves the machine waiting with code, making it an
// environment of usr_test, and answers its id.
func (h *Hub) ApproveConnectLink(code string) string {
	created := h.AddEnvironment("linked")
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.cx.links[code]
	if l == nil {
		h.t.Fatalf("no machine is waiting with %s", code)
	}
	l.approved, l.env, l.token = true, h.envs[created.Environment.ID], created.Token
	return created.Environment.ID
}

func (h *Hub) connectLinkToken(w http.ResponseWriter, r *http.Request) {
	var b map[string]string
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&b)
	h.mu.Lock()
	var l *connectLink
	for _, x := range h.cx.links {
		if x.id == b["linkId"] {
			l = x
		}
	}
	h.mu.Unlock()
	switch {
	case l == nil:
		connectErr(w, http.StatusBadRequest, "expired_token")
	case connectproto.Challenge(b["codeVerifier"]) != l.challenge:
		connectErr(w, http.StatusBadRequest, "invalid_grant")
	case !l.approved:
		connectErr(w, http.StatusBadRequest, "authorization_pending")
	default:
		id := l.env.info.ID
		writeJSON(w, http.StatusOK, map[string]any{
			"machine":     map[string]string{"id": id, "name": l.name, "hostname": strings.TrimPrefix(h.URL, "http://"), "url": h.URL + hubapi.ConnectMachinePath(id)},
			"account":     connectAccount(),
			"tunnelToken": l.token,
			"serviceKey":  connectproto.PublicKey(h.cx.key),
			"service":     h.ConnectService(),
			"transport":   hubapi.ConnectTransportHub,
			"hub":         h.URL,
		})
	}
}

// machineTransport reaches the machine id over its tunnel, or nil while it
// has none.
func (h *Hub) machineTransport(id string) http.RoundTripper {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.envs[id]
	if e == nil || e.session == nil {
		return nil
	}
	session := e.session
	return &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return session.Open() }}
}

// ConnectRelay sends the linked machine id a relay request, op for the
// device d, signed as the hub's service, and answers its reply as it came:
// its status and body.
func (h *Hub) ConnectRelay(id, op string, d *connectproto.Device) (int, string) {
	h.t.Helper()
	tr := h.machineTransport(id)
	if tr == nil {
		h.t.Fatalf("%s isn't connected", id)
	}
	now := time.Now()
	body, err := connectproto.Sign(h.cx.key, connectproto.TypRelay, connectproto.RelayRequest{Iss: h.ConnectService(), Aud: id, Sub: "usr_test",
		Op: op, JTI: connectproto.Random(12), Iat: now.Unix(), Exp: now.Add(time.Minute).Unix(), Device: d})
	if err != nil {
		h.t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, "http://environment/connect/relay", strings.NewReader(body))
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	req.Header.Set("X-Forwarded-Proto", "https")
	res, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// ConnectKey is the hub service's public key, which a relay reply is checked
// against by nobody here: tests check replies with the machine's key.
func (h *Hub) ConnectKey() string { return connectproto.PublicKey(h.cx.key) }

func (h *Hub) connectMachineProxy(w http.ResponseWriter, r *http.Request) {
	tr := h.machineTransport(r.PathValue("id"))
	if tr == nil {
		fail(w, http.StatusServiceUnavailable, "that computer can't be reached")
		return
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "http", "environment", "environment"
			pr.Out.URL.Path = "/" + pr.In.PathValue("path")
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Set("X-Forwarded-For", "127.0.0.1")
			pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
			pr.Out.Header.Set("X-Forwarded-Proto", "http")
		},
		Transport: tr,
		ErrorLog:  log.New(io.Discard, "", 0),
	}
	proxy.ServeHTTP(w, r)
}
