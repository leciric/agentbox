// Package connect is the machine's side of AgentBox Connect: a client for a
// Connect service (the hosted one in connect/ at the top of this repository,
// or a self-hosted hub speaking the same API), and the proofs they exchange,
// whose formats are hubapi/connectproto's.
package connect

import (
	"encoding/base64"

	"agentbox/hubapi/connectproto"
)

// DefaultService is the hosted service.
const DefaultService = "https://connect.useagentbox.dev"

// The kinds of JWS.
const (
	TypRelay       = connectproto.TypRelay
	TypReply       = connectproto.TypReply
	TypMachineAuth = connectproto.TypMachineAuth
	TypDPoP        = connectproto.TypDPoP
)

// ClockSkew and RelayTTL: see connectproto.
const (
	ClockSkew = connectproto.ClockSkew
	RelayTTL  = connectproto.RelayTTL
)

type (
	Device       = connectproto.Device
	RelayRequest = connectproto.RelayRequest
	Link         = connectproto.Link
	Approval     = connectproto.Approval
	Reply        = connectproto.Reply
	Proof        = connectproto.Proof
	Nonces       = connectproto.Nonces
)

var (
	NewKey      = connectproto.NewKey
	EncodeKey   = connectproto.EncodeKey
	DecodeKey   = connectproto.DecodeKey
	PublicKey   = connectproto.PublicKey
	Sign        = connectproto.Sign
	Verify      = connectproto.Verify
	VerifyRelay = connectproto.VerifyRelay
	SignReply   = connectproto.SignReply
	Thumbprint  = connectproto.Thumbprint
	VerifyDPoP  = connectproto.VerifyDPoP
	Random      = connectproto.Random
	Challenge   = connectproto.Challenge
)

var b64 = base64.RawURLEncoding
