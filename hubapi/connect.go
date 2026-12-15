package hubapi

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
