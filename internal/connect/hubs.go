package connect

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agentbox/hubapi"
)

// Hubs on the account (connect/src/index.ts, hub/internal/hub/accounts.go):
// this machine asks the service for a one-time credential for one, bound to its
// client key, and spends it with the hub itself for a pool token of its own.

// ErrNoHubs is a service from before hubs could be on an account.
var ErrNoHubs = errors.New("this AgentBox Connect service is too old for hubs on an account: whoever runs it has to update it")

// Hub is a hub on the account.
type Hub struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	CreatedAt int64  `json:"createdAt"`
}

// HubAsked is a hub waiting for its admin to allow the account at ApproveURL.
type HubAsked struct {
	ApproveURL string `json:"approveUrl"`
	URL        string `json:"url"`
	Name       string `json:"name"`
	ExpiresIn  int    `json:"expiresIn"`
}

func noHubs(err error) error {
	var e *Error
	if errors.As(err, &e) && e.Status == http.StatusNotFound && (e.Code == "not_found" || e.Code == "") {
		return ErrNoHubs
	}
	return err
}

// Hubs lists the account's hubs; ErrNoHubs from a service without them.
func (c *Client) Hubs(ctx context.Context) ([]Hub, error) {
	var out struct {
		Hubs *[]Hub `json:"hubs"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/machine/hubs", true, nil, &out); err != nil {
		return nil, noHubs(err)
	}
	if out.Hubs == nil {
		return nil, errors.New("AgentBox Connect didn't say which hubs are on the account")
	}
	return *out.Hubs, nil
}

// AddHub asks to put the hub at rawURL on the account.
func (c *Client) AddHub(ctx context.Context, rawURL, name string) (HubAsked, error) {
	var out HubAsked
	err := c.do(ctx, http.MethodPost, "/v1/machine/hubs", true, map[string]string{"url": rawURL, "name": name}, &out)
	return out, noHubs(err)
}

// RemoveHub takes a hub off the account.
func (c *Client) RemoveHub(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/machine/hubs/"+url.PathEscape(id), true, nil, nil)
}

// HubToken gets this machine's pool token of hub h, which this machine knows at
// h.URL: the service has the hub make a credential bound to k, and the hub
// itself, at that address and no other, gives the token for it.
func (c *Client) HubToken(ctx context.Context, h Hub, k *ecdsa.PrivateKey) (string, error) {
	path := "/v1/machine/hubs/" + url.PathEscape(h.ID) + "/bootstrap"
	proof, err := DPoPProof(k, http.MethodPost, c.service()+path, "", time.Now())
	if err != nil {
		return "", err
	}
	var b Bootstrap
	if err := c.doWith(ctx, http.MethodPost, path, true, map[string]string{"DPoP": proof}, nil, &b); err != nil {
		return "", err
	}
	redeem := strings.TrimRight(h.URL, "/") + hubapi.PathAccountRedeem
	if b.RedeemURL != redeem {
		return "", fmt.Errorf("AgentBox Connect sent this computer to %s, not to the hub at %s", b.RedeemURL, h.URL)
	}
	if proof, err = DPoPProof(k, http.MethodPost, redeem, "", time.Now()); err != nil {
		return "", err
	}
	body, _ := json.Marshal(hubapi.AccountRedeemRequest{Credential: b.Credential})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, redeem, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("DPoP", proof)
	hc := http.Client{Timeout: 30 * time.Second}
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	// The credential goes to the hub and nowhere it points at.
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("%s can't be reached: %w", h.URL, err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode != http.StatusOK {
		var refusal struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &refusal)
		return "", &Error{Status: res.StatusCode, Code: "hub_refused", Message: cmpOr(refusal.Error, fmt.Sprintf("%s answered %d", h.URL, res.StatusCode))}
	}
	var out hubapi.AccountRedeemed
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	if !strings.HasPrefix(out.Token, hubapi.PoolTokenPrefix) {
		return "", fmt.Errorf("%s gave no pool token", h.URL)
	}
	return out.Token, nil
}
