package api

import (
	"context"
	"net/http"
	"net/url"
)

// AgentFiles is what a project's new agents would be given of its gitignored
// files now: its .env files, and what its .worktreeinclude adds.
type AgentFiles struct {
	// HasFile reports a .worktreeinclude at the repository's root.
	HasFile bool          `json:"hasFile"`
	Files   []AgentFile   `json:"files"`
	Skipped []SkippedFile `json:"skipped"`
	// Send gives them to agents that leave this computer too: on a hub's
	// pool, or moved to another computer.
	Send bool `json:"send"`
}

// AgentFile is one of them.
type AgentFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	// Listed is a file only the .worktreeinclude asks for: not a .env file.
	Listed bool `json:"listed"`
}

// SkippedFile is a file or folder the .worktreeinclude matches that isn't
// copied, a folder ending in "/".
type SkippedFile struct {
	Path string `json:"path"`
	// Reason is symlink, node-modules, build-output, too-large, over-limit,
	// unreadable, repository, too-many or ignore-rules.
	Reason string `json:"reason"`
}

// AgentFilesRequest turns sending them off this computer on or off.
type AgentFilesRequest struct {
	Send bool `json:"send"`
}

// AgentFiles is what project's new agents would be given now.
func (c *Client) AgentFiles(ctx context.Context, project string) (AgentFiles, error) {
	var out AgentFiles
	return out, c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/agent-files", nil, &out)
}

// SetSendAgentFiles turns sending them off this computer on or off.
func (c *Client) SetSendAgentFiles(ctx context.Context, project string, send bool) (AgentFiles, error) {
	var out AgentFiles
	return out, c.do(ctx, http.MethodPut, "/v1/projects/"+url.PathEscape(project)+"/agent-files", AgentFilesRequest{Send: send}, &out)
}
