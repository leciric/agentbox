package secrets

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"

	"agentbox/internal/state"
)

// Delivery is how a secret reaches the agents that get it: mapped to an HTTPS
// host, whose requests the daemon's secret proxy adds it to as a header
// (internal/secretproxy), in the agent's environment, both, or neither. The
// zero value is neither: the secret is stored and no agent sees it.
type Delivery = state.SecretDelivery

// Placeholder is what a proxied secret's variable holds inside the machine.
// Clients that refuse to start without their key start, send it, and the proxy
// replaces the header it went in.
const Placeholder = "agentbox-proxied"

// SystemBundle is Debian's bundle of trusted CAs, which update-ca-certificates
// rebuilds with the proxy's CA in it.
const SystemBundle = "/etc/ssl/certs/ca-certificates.crt"

// hostName is a DNS name: what an HTTPS request's SNI carries.
var hostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// headerName is an HTTP field name (RFC 9110's token).
var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// forbiddenHeaders are fields the proxy owns or HTTP itself does: a secret
// in one of them would break the request rather than authenticate it.
var forbiddenHeaders = map[string]bool{
	"host": true, "connection": true, "content-length": true, "transfer-encoding": true,
	"upgrade": true, "te": true, "trailer": true, "keep-alive": true,
	"proxy-connection": true, "proxy-authorization": true,
}

// Normalize trims what the user typed: a host pasted as a URL loses its
// scheme and path, and is lowercased.
func Normalize(d Delivery) Delivery {
	h := strings.ToLower(strings.TrimSpace(d.Host))
	h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
	if i := strings.IndexAny(h, "/?#"); i >= 0 {
		h = h[:i]
	}
	d.Host = strings.TrimSuffix(h, ".")
	d.Header = strings.TrimSpace(d.Header)
	if d.Host == "" {
		d.Header, d.Prefix = "", ""
	}
	return d
}

// ValidateDelivery checks a mapping the user gave: a host name and a header
// name, both or neither.
func ValidateDelivery(d Delivery) error {
	switch {
	case d.Host == "" && d.Header != "":
		return errors.New("a header needs the host whose requests it is added to")
	case d.Host == "":
		return nil
	case strings.Contains(d.Host, ":"):
		return fmt.Errorf("%q: give the host name alone, without a port: the secret proxy takes HTTPS on 443", d.Host)
	case net.ParseIP(d.Host) != nil:
		return fmt.Errorf("%q is an address: the secret proxy needs the host's name, which it is reached by", d.Host)
	case !hostName.MatchString(d.Host) || len(d.Host) > 253:
		return fmt.Errorf("%q is not a host name, like api.openai.com", d.Host)
	case d.Header == "":
		return fmt.Errorf("which header carries the secret on requests to %s? Authorization, usually", d.Host)
	case !headerName.MatchString(d.Header):
		return fmt.Errorf("%q is not an HTTP header name", d.Header)
	case forbiddenHeaders[strings.ToLower(d.Header)]:
		return fmt.Errorf("%s is a header HTTP itself uses: a secret can't go in it", d.Header)
	case strings.ContainsAny(d.Prefix, "\r\n\x00"):
		return errors.New("the prefix can't hold a line break")
	}
	return nil
}

// Widens reports whether changing a delivery from one to another could send
// the value somewhere it didn't go before: to a new host, in a new header, or
// into the machines' environment. A prefix alone doesn't: the same value
// still goes to the same place.
func Widens(from, to Delivery) bool {
	mapped := to.Host != "" && (to.Host != from.Host || !strings.EqualFold(to.Header, from.Header))
	return mapped || (to.Env && !from.Env)
}

// checkHeaderValue refuses a value that can't go in a header, for a secret
// that is sent in one. It names the secret, never the value.
func checkHeaderValue(secretName, value string, d Delivery) error {
	if d.Host != "" && strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("the value of %s has a line break, so it can't be sent in a header: remove the mapping to %s, or fix the value", secretName, d.Host)
	}
	return nil
}

// Suggest is the mapping a new secret of a well-known name starts with: the
// service's API host and the header its clients send the key in. Every other
// name starts with none, delivered to no agent until the user says how.
func Suggest(name string) Delivery {
	if d, ok := known[name]; ok {
		return d
	}
	return Delivery{}
}

// known are the API keys whose host and header we are sure of. The migration
// that added delivery (internal/state) maps the stored secrets of these names
// the same way, so that they keep working.
var known = map[string]Delivery{
	"OPENAI_API_KEY":       {Host: "api.openai.com", Header: "Authorization", Prefix: "Bearer "},
	"ANTHROPIC_API_KEY":    {Host: "api.anthropic.com", Header: "x-api-key"},
	"GEMINI_API_KEY":       {Host: "generativelanguage.googleapis.com", Header: "x-goog-api-key"},
	"OPENROUTER_API_KEY":   {Host: "openrouter.ai", Header: "Authorization", Prefix: "Bearer "},
	"GROQ_API_KEY":         {Host: "api.groq.com", Header: "Authorization", Prefix: "Bearer "},
	"MISTRAL_API_KEY":      {Host: "api.mistral.ai", Header: "Authorization", Prefix: "Bearer "},
	"STRIPE_SECRET_KEY":    {Host: "api.stripe.com", Header: "Authorization", Prefix: "Bearer "},
	"STRIPE_API_KEY":       {Host: "api.stripe.com", Header: "Authorization", Prefix: "Bearer "},
	"ELEVENLABS_API_KEY":   {Host: "api.elevenlabs.io", Header: "xi-api-key"},
	"RESEND_API_KEY":       {Host: "api.resend.com", Header: "Authorization", Prefix: "Bearer "},
	"SENDGRID_API_KEY":     {Host: "api.sendgrid.com", Header: "Authorization", Prefix: "Bearer "},
	"CLOUDFLARE_API_TOKEN": {Host: "api.cloudflare.com", Header: "Authorization", Prefix: "Bearer "},
	"HF_TOKEN":             {Host: "huggingface.co", Header: "Authorization", Prefix: "Bearer "},
}
