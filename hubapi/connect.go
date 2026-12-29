package hubapi

import "time"

// A hub is an AgentBox Connect service too (hub/internal/hub/connectapi.go):
// it serves Connect's client and machine API (connect/README.md) under
// ConnectPath, so the desktop app, the phone and the daemon treat
// https://hub.example.com/connect exactly like https://connect.useagentbox.dev,
// signing in with the hub's own sign-ins (Microsoft, GitHub).
//
// What differs is how computers are reached. Connect gives each a Cloudflare
// Tunnel of its own; a hub answers a link with ConnectTransportHub, and the
// computer dials the hub's tunnel endpoint (PathConnect) with the
// environment token it got as its tunnel token, serving there only what
// Connect's tunnel serves: the phone API and Connect's /connect/ endpoints.
// Devices reach it through the hub, at ConnectPath + "/m/<id>".
const (
	// ConnectPath is where a hub serves the Connect API: its Connect
	// service's URL is the hub's followed by it.
	ConnectPath = "/connect"
	// ConnectWellKnown answers, at a hub's root as at ConnectPath's, the
	// service's endpoints: a client given the hub's address finds the
	// service there.
	ConnectWellKnown = "/.well-known/agentbox-connect"
	// ConnectTokenPrefix starts the DPoP-bound token of a device signed in
	// through a hub's Connect API.
	ConnectTokenPrefix = "abx_c_"
	// ConnectTransportHub is a link's transport when the computer reaches
	// the service through the hub's tunnel endpoint rather than Cloudflare's.
	ConnectTransportHub = "hub"
)

// ConnectMachinePath is where a hub passes devices' requests on to the
// computer id, linked through its Connect API.
func ConnectMachinePath(id string) string { return ConnectPath + "/m/" + id }

// A hub on an AgentBox Connect account (hub/internal/hub/accounts.go): its
// admin allowed the account at PathAccountPage, and the account's computers
// get a pool token each, with no token given out by hand. It has nothing to do
// with the hub being a Connect service itself (ConnectPath): the computers stay
// signed in to the service the account is on.
//
// A computer asks that service for the hub, the service sends the hub a relay
// request (connectproto.RelayRequest) at PathAccountRelay, signed with its key
// and naming the account and the computer's key, and the hub answers a
// one-time credential bound to that key, signed with its own. The computer
// spends it at PathAccountRedeem, with a DPoP proof of the key.
const (
	// PathAccountPage is where the hub's admin allows an account:
	// ?service=<the Connect service>&code=<the request's code>.
	PathAccountPage   = "/hub/account"
	PathAccountRelay  = "/connect/account/relay"
	PathAccountRedeem = "/connect/account/redeem"
	// PathAccounts lists the accounts the hub is on (GET, []HubAccount), for
	// its admins; DELETE PathAccounts/<id> takes it off one, which ends the
	// pool tokens of its computers.
	PathAccounts = "/v1/accounts"
)

// AccountRedeemRequest spends a credential, at PathAccountRedeem.
type AccountRedeemRequest struct {
	Credential string `json:"credential"`
}

// AccountRedeemed is the computer's own pool token (PoolTokenPrefix). A
// computer that redeems again gets another, and the one before stops working:
// what it placed stays its own.
type AccountRedeemed struct {
	Token string `json:"token"`
}

// HubAccount is an account the hub is on, as its admin sees it.
type HubAccount struct {
	ID        string    `json:"id"`
	Service   string    `json:"service"`
	Email     string    `json:"email"`
	Name      string    `json:"name,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Computers is how many of its computers have a pool token.
	Computers int `json:"computers"`
}
