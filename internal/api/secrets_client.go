package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// The secrets client. One target says which scope is meant, the way the
// command line takes it: "<project>" for a project's secrets,
// "<project>/<agent>" for one agent's own, or GlobalSecrets for the ones every
// agent of every project gets.

// GlobalSecrets is the target of the global secrets. No project can be named
// it.
const GlobalSecrets = "*"

// SecretsPath is the API path of a scope's secrets.
func SecretsPath(target string) (string, error) {
	if target == GlobalSecrets {
		return "/v1/secrets", nil
	}
	project, agent, hasAgent := strings.Cut(target, "/")
	switch {
	case project == "":
		return "", fmt.Errorf("invalid target %q: use <project> or <project>/<agent>, like pawly or pawly/agent-01", target)
	case !hasAgent:
		return "/v1/projects/" + url.PathEscape(project) + "/secrets", nil
	case agent == "" || strings.Contains(agent, "/"):
		return "", fmt.Errorf("invalid agent %q: use <project>/<agent>, like pawly/agent-01", target)
	}
	return "/v1/agents/" + url.PathEscape(project) + "/" + url.PathEscape(agent) + "/secrets", nil
}

// Secrets lists what a scope has, without values. A project lists its own
// secrets; an agent lists the ones it holds, its project's included, each
// saying which scope it comes from.
func (c *Client) Secrets(ctx context.Context, target string) ([]Secret, error) {
	path, err := SecretsPath(target)
	if err != nil {
		return nil, err
	}
	var out []Secret
	return out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// SetSecret stores a value under a name, replacing whatever was there, and
// writes it into the agents that get it. The answer carries no value.
func (c *Client) SetSecret(ctx context.Context, target, name, value string) (Secret, error) {
	return c.SetSecretWith(ctx, target, name, SetSecretRequest{Value: value})
}

// SetSecretWith is SetSecret with the rest of the request: whether a project
// secret is the lead's to keep fresh.
func (c *Client) SetSecretWith(ctx context.Context, target, name string, req SetSecretRequest) (Secret, error) {
	path, err := SecretsPath(target)
	if err != nil {
		return Secret{}, err
	}
	var out Secret
	return out, c.do(ctx, http.MethodPut, path+"/"+url.PathEscape(name), req, &out)
}

// SetSecretLeadManaged lets a project's lead fulfil agents' requests for one
// of the project's secrets, or stops it, without giving the value again.
func (c *Client) SetSecretLeadManaged(ctx context.Context, project, name string, managed bool) (Secret, error) {
	var out Secret
	return out, c.do(ctx, http.MethodPatch, "/v1/projects/"+url.PathEscape(project)+"/secrets/"+url.PathEscape(name),
		SecretSettingsRequest{LeadManaged: managed}, &out)
}

// SetSecretDelivery changes how a stored secret reaches its agents, and
// writes their files again.
func (c *Client) SetSecretDelivery(ctx context.Context, target, name string, d SecretDelivery) (Secret, error) {
	path, err := SecretsPath(target)
	if err != nil {
		return Secret{}, err
	}
	var out Secret
	return out, c.do(ctx, http.MethodPut, path+"/"+url.PathEscape(name)+"/delivery", d, &out)
}

// RemoveSecret forgets a secret and takes it out of the agents that have it.
func (c *Client) RemoveSecret(ctx context.Context, target, name string) error {
	path, err := SecretsPath(target)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodDelete, path+"/"+url.PathEscape(name), nil, nil)
}

// ProjectSecretNames lists the names of every secret of the project behind the
// lead socket, in both scopes. Names only, and no route to a value: a project's
// chat can tell an agent "the key is in $FOO" and nothing more
// (D52).
func (c *Client) ProjectSecretNames(ctx context.Context) ([]Secret, error) {
	var out []Secret
	return out, c.do(ctx, http.MethodGet, c.leadPath("/secrets"), nil, &out)
}

// ShareSecret shares a project's own secret with another project, as the user.
func (c *Client) ShareSecret(ctx context.Context, project, name, with string) (Secret, error) {
	var out Secret
	return out, c.do(ctx, http.MethodPut, secretSharePath(project, name, with), nil, &out)
}

// UnshareSecret stops that.
func (c *Client) UnshareSecret(ctx context.Context, project, name, with string) error {
	return c.do(ctx, http.MethodDelete, secretSharePath(project, name, with), nil, nil)
}

func secretSharePath(project, name, with string) string {
	return "/v1/projects/" + url.PathEscape(project) + "/secrets/" + url.PathEscape(name) + "/shares/" + url.PathEscape(with)
}

// LeadShareSecret shares one of the lead's project's secrets with another
// project, once the user has approved it on a card in the chat.
func (c *Client) LeadShareSecret(ctx context.Context, name, with string) (Secret, error) {
	var out Secret
	return out, c.do(ctx, http.MethodPost, c.leadPath("/secrets/"+url.PathEscape(name)+"/share"), LeadSecretShareRequest{Project: with}, &out)
}

// LeadAskSecret asks for a secret of another project, by name, the same way.
func (c *Client) LeadAskSecret(ctx context.Context, name, from string) (Secret, error) {
	var out Secret
	return out, c.do(ctx, http.MethodPost, c.leadPath("/secrets/"+url.PathEscape(name)+"/ask"), LeadSecretShareRequest{Project: from}, &out)
}

// LeadUnshareSecret stops a share between the lead's project and another.
func (c *Client) LeadUnshareSecret(ctx context.Context, name, other string) error {
	return c.do(ctx, http.MethodPost, c.leadPath("/secrets/"+url.PathEscape(name)+"/unshare"), LeadSecretShareRequest{Project: other}, nil)
}

// LeadChangeSecret changes the settings of one of the lead's project's own
// secrets, once the user has approved what sends its value anywhere new.
func (c *Client) LeadChangeSecret(ctx context.Context, name string, req LeadSecretSettingsRequest) (Secret, error) {
	var out Secret
	return out, c.do(ctx, http.MethodPatch, c.leadPath("/secrets/"+url.PathEscape(name)), req, &out)
}
