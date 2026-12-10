package hubapi

import "time"

// The phone app signs in to a hub account and reaches that account's machines
// through the hub, rather than pairing with each one on the local network.
//
// Signing in is an OAuth-style authorization code with PKCE (RFC 7636): the
// app opens PathPhonePage in an in-app browser with a code challenge and a
// redirect to its own scheme (PhoneRedirectScheme). The page signs the browser
// in the hub's usual ways, asks whether to let the phone in, and sends the
// browser to the redirect with a one-time code, which the app trades at
// PathPhoneToken, with the verifier, for a HubSession of its own. That session
// is a phone's: the hub lets it list the account's machines and reach them
// under PhoneAPI, and nothing else of the hub's.
//
// Under PhoneAPI the hub passes requests to the machine's daemon under
// EnvironmentPhonePath, saying which session asks (HeaderPhone and the rest),
// and strips those headers from every other request it passes through. The
// daemon treats such a request as a paired phone's: the same scopes, refused
// routes and audit as one paired on the local network, and the computer can
// revoke it. A daemon that predates this doesn't serve EnvironmentPhonePath,
// so a phone's session never reaches more of an older one than a 404.
const (
	// PathPhonePage is where the app opens the in-app browser:
	// PathPhonePage?redirect_uri=…&state=…&code_challenge=…&code_challenge_method=S256&label=….
	PathPhonePage = "/hub/phone"
	// PathPhoneAllow is the page's form: the signed-in browser allows the
	// phone (or not), and is sent to the redirect.
	PathPhoneAllow = "/hub/phone/allow"
	// PathPhoneToken trades the code the redirect carried for the phone's
	// session: POST a HubPhoneTokenRequest, answered with a HubSession.
	PathPhoneToken = "/v1/phone/token"
	// EnvironmentPhonePath is where, on the machine, a phone's requests
	// arrive: below it, the paths a phone on the local network uses
	// (/api/…, /lan/session, /lan/unpair, /lan/push).
	EnvironmentPhonePath = "/v1/hub-phone"
)

// PhoneRedirectScheme is the phone app's URL scheme: the only one a hub sends
// a phone's sign-in back to, besides the loopback addresses of a development
// build.
const PhoneRedirectScheme = "agentbox"

// PhoneCodeLifetime is how long the code a phone's sign-in sends back works.
const PhoneCodeLifetime = 5 * time.Minute

// PhoneAPI is the prefix under which a phone signed in to the hub reaches an
// environment: the app takes it as the address it would otherwise have paired
// with, and asks for PhoneAPI(id)+"/api/v1/projects" as it would for
// "http://<computer>:7780/api/v1/projects".
//
// The id is the environment's, and must already be escaped for a path.
func PhoneAPI(id string) string {
	return PathEnvironments + "/" + id + "/phone"
}

// What a hub tells an environment about the phone whose request it passes
// through (PhoneAPI): its session's ID, which stays the same while it is
// signed in, the device's name, the account it signed in to, and the address
// it asked from.
const (
	HeaderPhone        = "X-AgentBox-Phone"
	HeaderPhoneName    = "X-AgentBox-Phone-Name"
	HeaderPhoneAccount = "X-AgentBox-Phone-Account"
	HeaderPhoneAddr    = "X-AgentBox-Phone-Addr"
)

// HubPhoneTokenRequest trades a phone's sign-in code for its session.
type HubPhoneTokenRequest struct {
	Code     string `json:"code"`
	Verifier string `json:"verifier"`
	// RedirectURI is the one the sign-in started with, which the code is
	// bound to.
	RedirectURI string `json:"redirectURI"`
}
