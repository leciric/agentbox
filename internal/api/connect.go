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
	// Services are the Connect services this machine offers to sign in to:
	// AgentBox's own, connect.useagentbox.dev, first, then the hubs added
	// (a hub serves Connect's API at its URL followed by /connect).
	Services []string `json:"services"`
	// Hub is the hub's URL when Service is a hub's: the machine reaches it
	// through the hub's tunnel endpoint rather than a Cloudflare Tunnel.
	Hub string `json:"hub,omitempty"`
	// Account is who it is linked to, once it is.
	Account *ConnectAccount `json:"account,omitempty"`
	// MachineID and Hostname are this machine's on the service; URL is
	// where devices reach it: https://Hostname, or under the hub's URL.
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
	// A hub's own address works too: its service is found from it. One not
	// in Services yet is added.
	Service string `json:"service,omitempty"`
	// Name is what the account's devices list this computer as; "" is its
	// hostname.
	Name string `json:"name,omitempty"`
}

// ConnectDeletion is GET /v1/connect/deletion: the page of the service, for
// the browser, where the account this machine is linked to is deleted.
type ConnectDeletion struct {
	URL string `json:"url,omitempty"`
	// Unsupported is why there is none: ConnectDeletionHub or
	// ConnectDeletionOld.
	Unsupported string `json:"unsupported,omitempty"`
}

const (
	// ConnectDeletionHub: the account is a hub's, whose admin manages it.
	ConnectDeletionHub = "hub"
	// ConnectDeletionOld: the service can't delete accounts yet.
	ConnectDeletionOld = "old"
)

// UpdateConnectRequest is PATCH /v1/connect.
type UpdateConnectRequest struct {
	RequireApproval *bool `json:"requireApproval,omitempty"`
	// Services replaces the services offered (ConnectStatus.Services);
	// AgentBox's own and the one linked to stay whatever it says.
	Services *[]string `json:"services,omitempty"`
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

// ConnectDeletion is where the linked account is deleted.
func (c *Client) ConnectDeletion(ctx context.Context) (ConnectDeletion, error) {
	var out ConnectDeletion
	return out, c.do(ctx, http.MethodGet, "/v1/connect/deletion", nil, &out)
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

// ConnectMachines is GET /v1/connect/machines: the other computers of the
// account this machine is linked to, which the app can open as the phone
// app does (POST /v1/connect/machines/{id}/open).
type ConnectMachines struct {
	Machines []ConnectMachine `json:"machines"`
	// FetchedAt is when the service last listed them, and Stale that it was a
	// while ago or it can't be reached now; EventConnect says when a list
	// read behind the answer has come.
	FetchedAt *time.Time `json:"fetchedAt,omitempty"`
	Stale     bool       `json:"stale,omitempty"`
}

// ConnectMachine is one of the account's other computers.
type ConnectMachine struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
	URL      string `json:"url"`
	Version  string `json:"version,omitempty"`
	// LastSeen is when the service last heard from it; zero when never.
	LastSeen time.Time `json:"lastSeen,omitzero"`
	// Connected is whether this machine has a session there already.
	Connected bool `json:"connected"`
	// ApprovalCode, while that computer waits for someone there to approve
	// this one, is the code to approve.
	ApprovalCode string `json:"approvalCode,omitempty"`
}

// ConnectOpen is POST /v1/connect/machines/{id}/open: a session with that
// computer's phone API, as a phone signed in to Connect gets (URL, and Token
// for "Authorization: Bearer"), or the code someone there must approve first,
// after which the app asks again.
type ConnectOpen struct {
	URL          string `json:"url,omitempty"`
	Token        string `json:"token,omitempty"`
	ApprovalCode string `json:"approvalCode,omitempty"`
}

// ConnectMachines lists the account's other computers.
func (c *Client) ConnectMachines(ctx context.Context) (ConnectMachines, error) {
	var out ConnectMachines
	err := c.do(ctx, http.MethodGet, "/v1/connect/machines", nil, &out)
	return out, err
}

// OpenConnectMachine gets a session with one of them.
func (c *Client) OpenConnectMachine(ctx context.Context, id string) (ConnectOpen, error) {
	var out ConnectOpen
	err := c.do(ctx, http.MethodPost, "/v1/connect/machines/"+url.PathEscape(id)+"/open", nil, &out)
	return out, err
}

// ConnectHubs is GET /v1/connect/hubs: the hubs on the AgentBox Connect account
// this machine is signed in to, whose pools are places of every computer on it.
type ConnectHubs struct {
	Hubs []ConnectHub `json:"hubs"`
	// Adding is one waiting for its admin to allow the account.
	Adding *ConnectHubAdding `json:"adding,omitempty"`
	// Unsupported is why no hub can be on the account from here: not signed in
	// to AgentBox Connect, or its service is too old.
	Unsupported string `json:"unsupported,omitempty"`
	// Error is why the account's hubs couldn't be listed just now.
	Error string `json:"error,omitempty"`
}

// ConnectHub is one hub on the account.
type ConnectHub struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	// Online is whether it answered this machine last time.
	Online bool   `json:"online"`
	Error  string `json:"error,omitempty"`
	// Pools are the names of its pools that came with the account here.
	Pools []string  `json:"pools"`
	Added time.Time `json:"added,omitzero"`
}

// ConnectHubAdding is a hub on its way onto the account: one of its admins
// allows it at ApproveURL, a page of the hub.
type ConnectHubAdding struct {
	URL        string    `json:"url"`
	Name       string    `json:"name"`
	ApproveURL string    `json:"approveUrl"`
	Expires    time.Time `json:"expires"`
	// Error is why it stopped: nobody allowed it in time.
	Error string `json:"error,omitempty"`
}

// AddConnectHubRequest is POST /v1/connect/hubs: the hub's address, and what
// the account calls it, by default its host.
type AddConnectHubRequest struct {
	URL  string `json:"url"`
	Name string `json:"name,omitempty"`
}

// ConnectHubs lists the hubs on the account.
func (c *Client) ConnectHubs(ctx context.Context) (ConnectHubs, error) {
	var out ConnectHubs
	return out, c.do(ctx, http.MethodGet, "/v1/connect/hubs", nil, &out)
}

// AddConnectHub starts putting a hub on the account.
func (c *Client) AddConnectHub(ctx context.Context, req AddConnectHubRequest) (ConnectHubs, error) {
	var out ConnectHubs
	return out, c.do(ctx, http.MethodPost, "/v1/connect/hubs", req, &out)
}

// CancelConnectHub stops waiting for the hub being added.
func (c *Client) CancelConnectHub(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/v1/connect/hubs", nil, nil)
}

// RemoveConnectHub takes a hub off the account, for every computer on it.
func (c *Client) RemoveConnectHub(ctx context.Context, id string) (ConnectHubs, error) {
	var out ConnectHubs
	return out, c.do(ctx, http.MethodDelete, "/v1/connect/hubs/"+url.PathEscape(id), nil, &out)
}
