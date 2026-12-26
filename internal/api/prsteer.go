package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// PRSteerPrefix is what a comment on an agent's pull request must begin with
// to steer the agent. It has no @, so writing it notifies no GitHub account.
const PRSteerPrefix = "/agentbox"

// PRSteering is whether comments on a project's agents' pull requests may
// steer them, and whose.
type PRSteering struct {
	On bool `json:"on"`
	// Prefix is what a comment must begin with (PRSteerPrefix).
	Prefix string `json:"prefix"`
	// Watching is whether the project's pull requests are watched, which is
	// how AgentBox hears of a comment: off, nothing steers.
	Watching bool `json:"watching"`
	// Problem is why it can't work in this project ("" when it can): its
	// repository isn't on GitHub, or no account can read it.
	Problem string `json:"problem,omitempty"`
	// Users are who may steer.
	Users []PRSteerUser `json:"users"`
	// Own are the GitHub accounts AgentBox is signed in to. Its agents comment
	// as them, so a comment of theirs never steers and none can be listed.
	Own []string `json:"own"`
}

// PRSteerUser is somebody who may steer: a GitHub account, matched by ID, its
// number, which outlives a renamed login. Login is only what it is called.
type PRSteerUser struct {
	ID      int64     `json:"id"`
	Login   string    `json:"login"`
	AddedAt time.Time `json:"addedAt"`
}

// UpdatePRSteeringRequest turns steering from comments on or off.
type UpdatePRSteeringRequest struct {
	On bool `json:"on"`
}

// AddPRSteerUserRequest lists a GitHub user by login.
type AddPRSteerUserRequest struct {
	Login string `json:"login"`
}

func prSteeringPath(project string) string {
	return "/v1/projects/" + url.PathEscape(project) + "/pr-steering"
}

// PRSteering reads who may steer a project's agents from pull request comments.
func (c *Client) PRSteering(ctx context.Context, project string) (PRSteering, error) {
	var out PRSteering
	return out, c.do(ctx, http.MethodGet, prSteeringPath(project), nil, &out)
}

// SetPRSteering turns steering from pull request comments on or off.
func (c *Client) SetPRSteering(ctx context.Context, project string, on bool) (PRSteering, error) {
	var out PRSteering
	return out, c.do(ctx, http.MethodPut, prSteeringPath(project), UpdatePRSteeringRequest{On: on}, &out)
}

// AddPRSteerUser lets a GitHub user steer.
func (c *Client) AddPRSteerUser(ctx context.Context, project, login string) (PRSteering, error) {
	var out PRSteering
	return out, c.do(ctx, http.MethodPost, prSteeringPath(project)+"/users", AddPRSteerUserRequest{Login: login}, &out)
}

// RemovePRSteerUser takes a GitHub user off the list.
func (c *Client) RemovePRSteerUser(ctx context.Context, project string, id int64) (PRSteering, error) {
	var out PRSteering
	return out, c.do(ctx, http.MethodDelete, prSteeringPath(project)+"/users/"+strconv.FormatInt(id, 10), nil, &out)
}
