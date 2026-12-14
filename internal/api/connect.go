package api

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// EventConnect is published, with no data, when anything in ConnectStatus
// changes.
const EventConnect = "connect"

// ConnectStatus is GET /v1/connect: this machine's link to AgentBox Connect,
// the hosted sign-in that lets the account's phones and computers reach it.
type ConnectStatus struct {
	Linked  bool   `json:"linked"`
	Service string `json:"service"`
	// Account is who it is linked to, once it is.
	Account *ConnectAccount `json:"account,omitempty"`
	// MachineID and Hostname are this machine's on the service; URL is
	// https://Hostname.
	MachineID string `json:"machineId,omitempty"`
	Hostname  string `json:"hostname,omitempty"`
	URL       string `json:"url,omitempty"`
	// Tunnel is where the tunnel to Hostname has got to: "off", "starting",
	// "running" or "failed", with TunnelError saying why it failed.
	Tunnel      string `json:"tunnel"`
	TunnelError string `json:"tunnelError,omitempty"`
	// Error is the last thing that went wrong talking to the service.
	Error string `json:"error,omitempty"`
	// Link is a sign-in in progress.
	Link *ConnectLink `json:"link,omitempty"`
	// RequireApproval makes a new device wait for an approval here before
	// its first session; Pending are those waiting, Approved those let in.
	RequireApproval bool             `json:"requireApproval"`
	Pending         []ConnectPending `json:"pending"`
	Approved        []ConnectDevice  `json:"approved"`
}

// ConnectAccount is an AgentBox Connect account.
type ConnectAccount struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// ConnectLink is a sign-in waiting for someone to approve UserCode at
// VerificationURI, in a browser signed in to their account.
type ConnectLink struct {
	UserCode        string    `json:"userCode"`
	VerificationURI string    `json:"verificationUri"`
	Expires         time.Time `json:"expires"`
	// Error is why it stopped: denied, expired, or the service refused.
	Error string `json:"error,omitempty"`
}

// ConnectPending is a device waiting for approval.
type ConnectPending struct {
	Code    string    `json:"code"`
	Name    string    `json:"name"`
	Key     string    `json:"key"`
	Expires time.Time `json:"expires"`
}

// ConnectDevice is a device approved on this machine, by its key.
type ConnectDevice struct {
	Key      string    `json:"key"`
	Name     string    `json:"name"`
	Approved time.Time `json:"approved"`
}

// ConnectLinkRequest is POST /v1/connect/link.
type ConnectLinkRequest struct {
	// Service is the service to link to; "" is AgentBox's own,
	// connect.useagentbox.dev, unless AGENTBOX_CONNECT_URL says otherwise.
	Service string `json:"service,omitempty"`
	// Name is what the account's devices list this computer as; "" is its
	// hostname.
	Name string `json:"name,omitempty"`
}

// UpdateConnectRequest is PATCH /v1/connect.
type UpdateConnectRequest struct {
	RequireApproval *bool `json:"requireApproval,omitempty"`
}

// ConnectApproveRequest is POST /v1/connect/approve.
type ConnectApproveRequest struct {
	Code string `json:"code"`
}

// ConnectRedeemRequest is what a device posts to
// https://<hostname>/connect/redeem, with a DPoP proof of the key the
// credential is bound to.
type ConnectRedeemRequest struct {
	Credential string `json:"credential"`
	// Bearer asks for the session's token in the answer, as the native app
	// does; a browser gets it in a cookie only.
	Bearer bool `json:"bearer,omitempty"`
}

// ConnectRedeemRefusal is the 403 a device gets while it waits for approval.
type ConnectRedeemRefusal struct {
	Error            string `json:"error"`
	ApprovalRequired bool   `json:"approvalRequired,omitempty"`
	ApprovalCode     string `json:"approvalCode,omitempty"`
}

// Connect is this machine's link to AgentBox Connect.
func (c *Client) Connect(ctx context.Context) (ConnectStatus, error) {
	var out ConnectStatus
	return out, c.do(ctx, http.MethodGet, "/v1/connect", nil, &out)
}

// LinkConnect starts signing this machine in to AgentBox Connect.
func (c *Client) LinkConnect(ctx context.Context, req ConnectLinkRequest) (ConnectStatus, error) {
	var out ConnectStatus
	return out, c.do(ctx, http.MethodPost, "/v1/connect/link", req, &out)
}

// CancelConnectLink stops a sign-in in progress.
func (c *Client) CancelConnectLink(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/v1/connect/link", nil, nil)
}

// UnlinkConnect signs this machine out of AgentBox Connect.
func (c *Client) UnlinkConnect(ctx context.Context) (ConnectStatus, error) {
	var out ConnectStatus
	return out, c.do(ctx, http.MethodDelete, "/v1/connect", nil, &out)
}

// UpdateConnect changes Connect's settings.
func (c *Client) UpdateConnect(ctx context.Context, req UpdateConnectRequest) (ConnectStatus, error) {
	var out ConnectStatus
	return out, c.do(ctx, http.MethodPatch, "/v1/connect", req, &out)
}

// ApproveConnect lets in the device waiting with code.
func (c *Client) ApproveConnect(ctx context.Context, code string) (ConnectStatus, error) {
	var out ConnectStatus
	return out, c.do(ctx, http.MethodPost, "/v1/connect/approve", ConnectApproveRequest{Code: code}, &out)
}

// RemoveConnectDevice forgets a device's approval and ends its sessions.
func (c *Client) RemoveConnectDevice(ctx context.Context, key string) error {
	return c.do(ctx, http.MethodDelete, "/v1/connect/devices/"+url.PathEscape(key), nil, nil)
}
