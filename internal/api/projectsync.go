package api

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// ProjectSync is a project's "Sync with my computers": whether this computer
// keeps it in step with the user's other AgentBox Connect computers, and how
// each of them last answered (GET /v1/projects/{project}/sync).
type ProjectSync struct {
	Enabled bool `json:"enabled"`
	// Linked says this computer is signed in to AgentBox Connect, without
	// which nothing syncs.
	Linked bool `json:"linked"`
	// Owner is the computer whose settings, notes and secrets of the project
	// count; the others hold copies, and change them there. Empty until sync
	// is first turned on. OwnerHere says it is this computer.
	Owner     *ProjectSyncComputer `json:"owner,omitempty"`
	OwnerHere bool                 `json:"ownerHere,omitempty"`
	// Computers are the others the project was synced with, or tried.
	Computers []ProjectSyncComputer `json:"computers"`
}

// ProjectSyncComputer is another computer of a synced project.
type ProjectSyncComputer struct {
	ID   string `json:"id"` // its Connect machine id
	Name string `json:"name"`
	// LastSynced is when this computer last had everything it had of the
	// project; LastTry when it last tried.
	LastSynced *time.Time `json:"lastSynced,omitempty"`
	LastTry    *time.Time `json:"lastTry,omitempty"`
	// Error is what went wrong the last time, "" when it went well.
	Error string `json:"error,omitempty"`
	// ApprovalCode is set while that computer asks for this one to be
	// approved there (Settings → Connect) before it answers.
	ApprovalCode string `json:"approvalCode,omitempty"`
}

// ProjectSyncRequest turns a project's sync on or off on this computer
// (PUT /v1/projects/{project}/sync).
type ProjectSyncRequest struct {
	Enabled bool `json:"enabled"`
}

func (c *Client) ProjectSync(ctx context.Context, project string) (ProjectSync, error) {
	var out ProjectSync
	err := c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/sync", nil, &out)
	return out, err
}

func (c *Client) SetProjectSync(ctx context.Context, project string, req ProjectSyncRequest) (ProjectSync, error) {
	var out ProjectSync
	err := c.do(ctx, http.MethodPut, "/v1/projects/"+url.PathEscape(project)+"/sync", req, &out)
	return out, err
}
