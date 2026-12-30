package connect

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client is a machine talking to the service.
type Client struct {
	Service string       // its URL, DefaultService unless set
	HTTP    *http.Client // nil: a client with a timeout
	// Key and Machine sign the machine's own requests once it is linked.
	Key     ed25519.PrivateKey
	Machine string
}

// Errors the service answers with that a caller acts on.
var (
	// ErrPending: nobody has approved the link's code yet.
	ErrPending = errors.New("waiting for the code to be approved")
	// ErrUnlinked: the service no longer knows this machine; it was
	// unlinked from the account page or another device.
	ErrUnlinked = errors.New("this computer is no longer linked to an AgentBox Connect account")
)

// Error is the service refusing something.
type Error struct {
	Status  int
	Code    string `json:"error"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("AgentBox Connect answered %d %s", e.Status, e.Code)
}

func (c *Client) service() string {
	if c.Service == "" {
		return DefaultService
	}
	return strings.TrimSuffix(c.Service, "/")
}

func (c *Client) do(ctx context.Context, method, path string, signed bool, body, out any) error {
	return c.doWith(ctx, method, path, signed, nil, body, out)
}

func (c *Client) doWith(ctx context.Context, method, path string, signed bool, headers map[string]string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.service()+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if signed {
		auth, err := Sign(c.Key, TypMachineAuth, map[string]any{
			"iss": c.Machine, "aud": c.service(), "htm": method, "htu": c.service() + path,
			"iat": time.Now().Unix(), "jti": Random(16),
		})
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "AgentBox-Machine "+auth)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("AgentBox Connect can't be reached: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		e := &Error{Status: res.StatusCode}
		_ = json.Unmarshal(data, e)
		switch e.Code {
		case "authorization_pending":
			return ErrPending
		case "unlinked":
			return ErrUnlinked
		}
		return e
	}
	if out == nil || res.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.Unmarshal(data, out)
}

// LinkStarted is the service's answer to a machine asking to link: a code
// for someone signed in to approve at VerificationURI.
type LinkStarted struct {
	LinkID          string `json:"linkId"`
	UserCode        string `json:"userCode"`
	VerificationURI string `json:"verificationUri"`
	Interval        int    `json:"interval"`
	ExpiresIn       int    `json:"expiresIn"`
}

// StartLink asks to link the machine with key k, named name, and returns
// the code to approve and the PKCE verifier that collects the answer.
func (c *Client) StartLink(ctx context.Context, k ed25519.PrivateKey, name, version string) (LinkStarted, string, error) {
	verifier := Random(32)
	var out LinkStarted
	err := c.do(ctx, http.MethodPost, "/v1/link", false, map[string]string{
		"name": name, "publicKey": PublicKey(k), "codeChallenge": Challenge(verifier), "version": version,
	}, &out)
	return out, verifier, err
}

// Machine is a linked machine as the service describes it.
type Machine struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
	URL      string `json:"url"`
}

// Account is who a machine is linked to.
type Account struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// Linked is what a machine gets once its code is approved.
type Linked struct {
	Machine     Machine `json:"machine"`
	Account     Account `json:"account"`
	TunnelToken string  `json:"tunnelToken"`
	ServiceKey  string  `json:"serviceKey"`
	Service     string  `json:"service"`
	// Transport is hubapi.ConnectTransportHub from a self-hosted hub: the
	// tunnel token is an environment token for Hub's tunnel endpoint, and
	// Machine.URL, under the hub, is where devices reach this machine.
	// Empty from Connect itself: a Cloudflare Tunnel to Machine.Hostname.
	Transport string `json:"transport,omitempty"`
	Hub       string `json:"hub,omitempty"`
}

// Discover finds the Connect service at raw, the address someone typed: a
// service answers its endpoints at /.well-known/agentbox-connect, and a hub
// does at its root too, naming its service (the hub's URL followed by
// /connect). An address that doesn't answer is taken as the service itself.
func Discover(ctx context.Context, hc *http.Client, raw string) string {
	raw = strings.TrimSuffix(strings.TrimSpace(raw), "/")
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw+"/.well-known/agentbox-connect", nil)
	if err != nil {
		return raw
	}
	res, err := hc.Do(req)
	if err != nil {
		return raw
	}
	defer func() { _ = res.Body.Close() }()
	var wk struct {
		Service string `json:"service"`
		Issuer  string `json:"issuer"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&wk) != nil {
		return raw
	}
	if svc := strings.TrimSuffix(cmpOr(wk.Service, wk.Issuer), "/"); svc != "" && strings.HasPrefix(svc, raw) {
		// Only one under what was typed: an answer can't send the machine
		// to another site.
		return svc
	}
	return raw
}

// DeletionPage is the page of the service where someone deletes the account
// this machine is linked to, account; "" from a service without one, as an
// older one or a hub.
func (c *Client) DeletionPage(ctx context.Context, account string) (string, error) {
	var wk struct {
		Endpoint string `json:"account_deletion_endpoint"`
	}
	if err := c.do(ctx, http.MethodGet, "/.well-known/agentbox-connect", false, nil, &wk); err != nil {
		return "", err
	}
	if wk.Endpoint == "" {
		return "", nil
	}
	if !strings.HasPrefix(wk.Endpoint, c.service()+"/") {
		return "", fmt.Errorf("AgentBox Connect named a page of another site: %q", wk.Endpoint)
	}
	return wk.Endpoint + "?" + url.Values{"account": {account}}.Encode(), nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// FinishLink collects the answer to a link: ErrPending until the code is
// approved, then, once, the link.
func (c *Client) FinishLink(ctx context.Context, linkID, verifier string) (Linked, error) {
	var out Linked
	err := c.do(ctx, http.MethodPost, "/v1/link/token", false, map[string]string{"linkId": linkID, "codeVerifier": verifier}, &out)
	return out, err
}

// Self is a linked machine's own view of its link.
type Self struct {
	Machine Machine  `json:"machine"`
	Account *Account `json:"account"`
}

// Heartbeat tells the service the machine is up, under name and version,
// and returns the link as the service sees it; ErrUnlinked when it's gone.
func (c *Client) Heartbeat(ctx context.Context, name, version string) (Self, error) {
	var out Self
	err := c.do(ctx, http.MethodPost, "/v1/machine/heartbeat", true, map[string]string{"name": name, "version": version}, &out)
	return out, err
}

// TunnelToken fetches the machine's tunnel token again.
func (c *Client) TunnelToken(ctx context.Context) (string, error) {
	var out struct {
		TunnelToken string `json:"tunnelToken"`
	}
	err := c.do(ctx, http.MethodGet, "/v1/machine/tunnel-token", true, nil, &out)
	return out.TunnelToken, err
}

// Unlink removes the machine from its account, with its tunnel and address.
func (c *Client) Unlink(ctx context.Context) error {
	err := c.do(ctx, http.MethodDelete, "/v1/machine", true, nil, nil)
	if errors.Is(err, ErrUnlinked) {
		return nil
	}
	return err
}
