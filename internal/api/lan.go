package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Chatting from a phone on the local network (internal/daemon/lan.go): the
// daemon serves the app's web version on a port of the network, to phones
// paired with a QR code, and to nothing else.

// EventLAN is published, with no data, when anything in LANStatus changes:
// turned on or off, a phone paired or revoked, the host's forward coming up.
// And when the routes other apps reach AgentBox by without a hub do
// (MCPPairings' Local and Tunnel): the local port, or the tunnel for apps.
const EventLAN = "lan"

// LANStatus is GET /v1/lan.
type LANStatus struct {
	Enabled bool `json:"enabled"`
	Port    int  `json:"port"`
	// Listening says the port is open on the network: the daemon's own when
	// it runs on this machine, the host's when it runs in AgentBox's VM.
	Listening bool `json:"listening"`
	// Error is why it isn't, when it should be.
	Error string `json:"error,omitempty"`
	// Warning is what may still turn phones away while it is: this
	// computer's firewall, and what to allow in it.
	Warning string `json:"warning,omitempty"`
	// URLs are the addresses a phone can open, the likeliest first: the
	// tunnel's, when it's running, then those on the local network.
	URLs []string `json:"urls"`
	// Tunnel is reaching the page from anywhere, through a Cloudflare Tunnel.
	Tunnel LANTunnel `json:"tunnel"`
	// WebVersion is the version of the app the phone is served, which the
	// desktop app installs (PUT /v1/lan/web/...); "" until it has.
	WebVersion string     `json:"webVersion,omitempty"`
	Phones     []LANPhone `json:"phones"`
}

// LANTunnel is where the phone tunnel has got to: a Cloudflare Tunnel the
// daemon runs, which brings the phone page to an https address on the
// internet, so a phone can chat from anywhere. Off by default.
type LANTunnel struct {
	Enabled bool `json:"enabled"`
	// Mode is the tunnel it is: "quick", "named" or "hub", the address the
	// hub this machine connects to gives it, which stays the same. Unless the
	// user chose, it's "named" when they set their own tunnel up, "hub" when
	// the daemon connects to a hub that gives out addresses, and "quick"
	// otherwise.
	Mode string `json:"mode"`
	// Hub is the hub this machine connects to, when it does: the "hub" mode
	// can be chosen. HubHasNoAddresses says it answered it gives out none.
	Hub               string `json:"hub,omitempty"`
	HubHasNoAddresses bool   `json:"hubHasNoAddresses,omitempty"`
	// Named says it's the user's own named tunnel, from a token they made in
	// Cloudflare's dashboard, on Hostname; otherwise it's a quick tunnel, on
	// a trycloudflare.com address that changes each time it starts, or the
	// hub's, on Hostname too.
	Named    bool   `json:"named"`
	Hostname string `json:"hostname,omitempty"`
	// NamedHostname is the user's own tunnel's, when they set one up, in any
	// mode: "named" can be chosen again without its token.
	NamedHostname string `json:"namedHostname,omitempty"`
	// Transport is "tailscale" when the hub's address is in the hub's
	// tailnet, Tailnet, rather than a Cloudflare Tunnel: only devices on
	// that tailnet reach URL, and Hostname is the machine's node's name.
	Transport string `json:"transport,omitempty"`
	Tailnet   string `json:"tailnet,omitempty"`
	// State is "off", "starting" (downloading cloudflared, or connecting),
	// "running" or "failed" (it's tried again after a while).
	State string `json:"state"`
	// URL is the https address phones open, once it's running.
	URL   string `json:"url,omitempty"`
	Error string `json:"error,omitempty"`
	// Origin is where the tunnel reaches the daemon, in AgentBox's own
	// machine or VM: what a named tunnel's public hostname has to point at in
	// Cloudflare's dashboard.
	Origin string `json:"origin"`
}

// LANPhone is a paired phone.
type LANPhone struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Paired   time.Time `json:"paired"`
	LastSeen time.Time `json:"lastSeen,omitzero,omitempty"`
	LastAddr string    `json:"lastAddr,omitempty"`
	// Scopes are what it may do: "read", "chat" (send messages, cancel,
	// answer a chat's permission requests), "answer" (agents' questions),
	// "todos" (keep the projects' todo lists), "merge" (pull requests, each
	// merge confirmed on the phone, and their labels) and "agents" (create
	// agents, and change and run schedules). Pairing gives the first four;
	// merge and agents are only ever turned on in the app.
	Scopes []string `json:"scopes"`
	// Connect says it signed in through AgentBox Connect rather than with
	// a QR code: signing this machine out of Connect ends its session.
	Connect bool `json:"connect,omitempty"`
}

// UpdateLANPhoneRequest is PATCH /v1/lan/phones/{id}: what the phone may do
// from now on, every scope it keeps.
type UpdateLANPhoneRequest struct {
	Scopes []string `json:"scopes"`
}

// LANAuditEntry is one write a phone made, or tried to: GET
// /v1/lan/phones/{id}/audit, newest first.
type LANAuditEntry struct {
	ID int64 `json:"id"`
	// Scope is what the route needs; empty for one no phone may use.
	Scope string `json:"scope,omitempty"`
	Route string `json:"route"` // method and path
	// Status is the HTTP status it got; Result is "ok", "refused" (the phone
	// may not) or "failed".
	Status int       `json:"status"`
	Result string    `json:"result"`
	Addr   string    `json:"addr"`
	At     time.Time `json:"at"`
}

// LANAudit is a page of a phone's audit. More says there are older entries:
// ask again with ?before= the last one's ID.
type LANAudit struct {
	Entries []LANAuditEntry `json:"entries"`
	More    bool            `json:"more,omitempty"`
}

// UpdateLANRequest is PATCH /v1/lan.
type UpdateLANRequest struct {
	Enabled *bool `json:"enabled,omitempty"`
	Port    *int  `json:"port,omitempty"`
	// Tunnel turns reaching the page from anywhere on or off.
	Tunnel *bool `json:"tunnel,omitempty"`
	// TunnelToken and TunnelHostname make it a named tunnel: both, or ""
	// for both to go back to a quick one. The token is stored sealed and is
	// never sent back.
	TunnelToken    *string `json:"tunnelToken,omitempty"`
	TunnelHostname *string `json:"tunnelHostname,omitempty"`
	// TunnelMode chooses the tunnel: "quick", "named" (the one set up with
	// TunnelToken and TunnelHostname) or "hub".
	TunnelMode *string `json:"tunnelMode,omitempty"`
}

// LANPairing is POST /v1/lan/pairings: a one-time secret, valid until
// Expires, in a URL for each of LANStatus.URLs. QR is the first URL as a QR
// code, one string of '1' (dark) and '0' a row, without its quiet zone.
type LANPairing struct {
	URLs    []string  `json:"urls"`
	QR      []string  `json:"qr"`
	Expires time.Time `json:"expires"`
}

// LANHostReport is PUT /v1/lan/host: what the process that opens phones' port
// on the computer AgentBox's VM runs on (lan.Forward) says about it. It sends
// one every few seconds, and a report older than a few of those is taken as
// that process gone.
type LANHostReport struct {
	Port      int    `json:"port"`
	Listening bool   `json:"listening"`
	Error     string `json:"error,omitempty"`
	// Warning is what of the computer's firewall may turn phones away, and
	// what to allow.
	Warning   string   `json:"warning,omitempty"`
	Addresses []string `json:"addresses"`
}

// LANPairRequest is what the phone sends to pair: POST /lan/pair on the
// network port, with the secret from the QR code.
type LANPairRequest struct {
	Secret string `json:"secret"`
	Name   string `json:"name"`
	// Bearer asks for the phone's token in the answer (LANSession.Token), for
	// an app that sends it as "Authorization: Bearer" rather than keeping the
	// cookie: the native phone app (mobile/), which keeps it in the phone's
	// secure storage. The web page never asks, so its token stays HttpOnly.
	Bearer bool `json:"bearer,omitempty"`
}

// LANSession is GET /lan/session on the network port: the phone this is, or
// 401 when it isn't paired.
type LANSession struct {
	Phone LANPhone `json:"phone"`
	// Token is the phone's token, only in the answer to a pairing that asked
	// for it (LANPairRequest.Bearer).
	Token string `json:"token,omitempty"`
	// Computer is the computer the phone is paired with: its stable ID and
	// the routes it can be reached on right now, which clients keep as
	// learned routes with the same token.
	Computer *LANComputer `json:"computer,omitempty"`
	// SendOnce says this AgentBox knows ChatMessageRequest.ID, so a phone may
	// send again a message it doesn't know arrived.
	SendOnce bool `json:"sendOnce,omitempty"`
}

// The kinds of route a client reaches a computer on, in the order it tries
// them: the local network (a tailnet address counts), a tunnel (quick,
// named, or the tailnet a hub gives), AgentBox Connect, a hub.
const (
	RouteLAN     = "lan"
	RouteTunnel  = "tunnel"
	RouteConnect = "connect"
	RouteHub     = "hub"
)

// LANComputer is the computer a phone talks to, and the routes it reports.
type LANComputer struct {
	// ID stays the same across restarts and address changes: a client that
	// finds another ID at a route sends it no credential.
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Routes []ComputerRoute `json:"routes"`
}

// ComputerRoute is one address the computer is reached at.
type ComputerRoute struct {
	Kind string `json:"kind"` // RouteLAN, RouteTunnel, RouteConnect or RouteHub
	URL  string `json:"url"`  // the origin, like http://192.168.1.20:7780
}

// ComputerHello is GET /lan/hello?nonce=…&phone=… on the network port, which
// needs no credential: which computer answers, and, when phone names one
// paired with it, Proof that it holds that phone's token: the hex HMAC-SHA256,
// keyed by the hex SHA-256 of the token, of "agentbox-hello\n<id>\n<nonce>"
// (HelloProof). A client checks both before it sends the token to a route.
type ComputerHello struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Proof string `json:"proof,omitempty"`
}

// HelloProof is ComputerHello.Proof, from the hex SHA-256 of a phone's token.
func HelloProof(tokenHash, id, nonce string) string {
	m := hmac.New(sha256.New, []byte(tokenHash))
	m.Write([]byte("agentbox-hello\n" + id + "\n" + nonce))
	return hex.EncodeToString(m.Sum(nil))
}

// What a phone may be sent a push notification about (PhonePush.Kinds).
const (
	// PushFinished is an agent that finished, or stopped on an error, with
	// no pull request to review.
	PushFinished = "finished"
	// PushNeedsYou is an agent or the lead needing the user: a question
	// passed on to them, a credential or connector asked for, or a
	// permission request waiting.
	PushNeedsYou = "needs_you"
	// PushPRReady is an agent that finished with its pull request open.
	PushPRReady = "pr_ready"
	// PushCIFailed is a pull request whose checks just turned red.
	PushCIFailed = "ci_failed"
)

// PushKinds is every kind, in the order the phone lists them: what a phone
// that registers gets until it chooses.
var PushKinds = []string{PushNeedsYou, PushPRReady, PushCIFailed, PushFinished}

// PhonePush is a phone's push notifications: GET and PUT /lan/push on the
// network port, which only the phone itself reaches, DELETE to stop them.
type PhonePush struct {
	// Token is the phone's Expo push token (ExponentPushToken[…]), sent on
	// PUT, or left as it was when empty: a phone may choose before it has
	// one. It is never read back: Registered says whether there is one.
	Token      string `json:"token,omitempty"`
	Registered bool   `json:"registered"`
	// Kinds are what it gets pushed, of PushKinds.
	Kinds []string `json:"kinds"`
	// QuietFrom and QuietTo are minutes after midnight in TimeZone between
	// which nothing is pushed: what happens then waits in the app, unpushed.
	// Equal, they are no quiet hours. QuietFrom after QuietTo spans midnight.
	QuietFrom int `json:"quietFrom"`
	QuietTo   int `json:"quietTo"`
	// TimeZone is the phone's, an IANA name such as "America/Sao_Paulo";
	// empty is the computer's.
	TimeZone string `json:"timeZone,omitempty"`
	// Platform is the phone's, "ios" or "android": where a notification
	// puts the line on where its project stands (a subtitle on an iPhone,
	// under the text on Android). Empty is unknown.
	Platform string `json:"platform,omitempty"`
	// Labels are the words of that line in the phone's language, by
	// PushStatusLabels key, as ICU messages with {count} (or {done} and
	// {total}): the app sends them from its own catalog, so what a
	// notification says reads like the app. Left out, the PUT keeps the
	// ones registered; an app that never sent any gets no line.
	Labels map[string]string `json:"labels,omitempty"`
}

// PushStatusLabels are the keys of PhonePush.Labels, in the order a
// project's line names them: what needs the user first.
var PushStatusLabels = []string{"needYou", "checksRed", "toReview", "working", "failed", "finished", "todos"}

// PushStatus is where a project stands, as a push notification about it
// carries it (its data's "status", as JSON) for the app's progress
// notification: the counts the phone's home shows for it.
type PushStatus struct {
	// Working, NeedYou, Failed and Finished count its agents by how the
	// home sums each up: busy, waiting on the user (with the questions
	// passed on to them), stopped on an error, done.
	Working  int `json:"working,omitempty"`
	NeedYou  int `json:"needYou,omitempty"`
	Failed   int `json:"failed,omitempty"`
	Finished int `json:"finished,omitempty"`
	// ToReview is its agents' work waiting for a review; ChecksRed its open
	// pull requests whose checks fail, as last read from GitHub.
	ToReview  int `json:"toReview,omitempty"`
	ChecksRed int `json:"checksRed,omitempty"`
	// TodosDone of TodosTotal, when it keeps todos.
	TodosDone  int `json:"todosDone,omitempty"`
	TodosTotal int `json:"todosTotal,omitempty"`
}

// PhonePushTest is POST /lan/push/test: the notification the phone was just
// sent, or would have been, and whether Expo took it.
type PhonePushTest struct {
	Sent  bool   `json:"sent"`
	Error string `json:"error,omitempty"`
	Title string `json:"title"`
	Body  string `json:"body"`
	// Data is what the notification carries for the app to open on a tap:
	// kind, ref ("project" or "project/agent") and, for a pull request, pr.
	Data map[string]string `json:"data"`
}

// LAN reports whether phones can chat from the local network, and which are
// paired.
func (c *Client) LAN(ctx context.Context) (LANStatus, error) {
	var out LANStatus
	return out, c.do(ctx, http.MethodGet, "/v1/lan", nil, &out)
}

// UpdateLAN turns chatting from a phone on or off, or moves its port.
func (c *Client) UpdateLAN(ctx context.Context, req UpdateLANRequest) (LANStatus, error) {
	var out LANStatus
	return out, c.do(ctx, http.MethodPatch, "/v1/lan", req, &out)
}

// PairLAN makes a one-time pairing for a phone.
func (c *Client) PairLAN(ctx context.Context) (LANPairing, error) {
	var out LANPairing
	return out, c.do(ctx, http.MethodPost, "/v1/lan/pairings", nil, &out)
}

// RemoveLANPhone unpairs a phone.
func (c *Client) RemoveLANPhone(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/lan/phones/"+url.PathEscape(id), nil, nil)
}

// UpdateLANPhone changes what a phone may do.
func (c *Client) UpdateLANPhone(ctx context.Context, id string, req UpdateLANPhoneRequest) (LANPhone, error) {
	var out LANPhone
	return out, c.do(ctx, http.MethodPatch, "/v1/lan/phones/"+url.PathEscape(id), req, &out)
}

// LANPhoneAudit is a phone's writes, newest first, from before the entry
// before (0: the newest).
func (c *Client) LANPhoneAudit(ctx context.Context, id string, before int64) (LANAudit, error) {
	var out LANAudit
	path := "/v1/lan/phones/" + url.PathEscape(id) + "/audit"
	if before > 0 {
		path += "?before=" + strconv.FormatInt(before, 10)
	}
	return out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// ReportLANHost is the VM supervisor's report on the port it opens on the
// host for phones.
func (c *Client) ReportLANHost(ctx context.Context, req LANHostReport) error {
	return c.do(ctx, http.MethodPut, "/v1/lan/host", req, nil)
}
