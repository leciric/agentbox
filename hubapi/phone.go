package hubapi

// EnvironmentPhonePath is where, on the environment's side of the tunnel, a
// proxy in front of a daemon sends phones' requests (its phone page, pairing
// and the phones' part of its API), saying in X-Forwarded-For, -Host and
// -Proto who asked and where. The hub does so for its own AgentBox
// (agentbox-hub --agentbox), at its /phone/.
const EnvironmentPhonePath = "/v1/lan/net"
