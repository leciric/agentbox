// Package gitlab is the GitLab forge: merge requests, their pipelines as
// checks, merging one, issues and notes, over GitLab's REST API v4, on
// gitlab.com or a self-hosted GitLab.
//
// It maps GitLab onto internal/forge's vocabulary, which began as GitHub's:
//
//   - a merge request is a pull request, numbered by its iid (the !12 people
//     write), not its global id;
//   - its head pipeline is its checks: the pipeline's status is the one word
//     (passing, failing, pending), and the pipeline's jobs are its check runs;
//   - "merge" merges with the project's own merge method (merge commit,
//     merge commit with semi-linear history, or fast-forward, which GitLab
//     decides and a merge can't choose); "squash" squashes when the project
//     allows it; "rebase" is GitHub's and isn't offered;
//   - notes are comments, without GitLab's system notes ("added 1 commit");
//   - a merge request's labels are the project's labels, by name.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/forge"
)

// The GitLab refusals, matching forge's with errors.Is.
var (
	ErrBadToken = forge.Sentinel("GitLab refused the token", forge.ErrBadToken)
	ErrNoAccess = forge.Sentinel("this GitLab token can't see it", forge.ErrNoAccess)
)

// DefaultHost is GitLab's own.
const DefaultHost = "gitlab.com"

// Client is one GitLab host's API, with one token.
type Client struct {
	// Host is the GitLab host, like gitlab.com or gitlab.example.com.
	Host  string
	Token string
	HTTP  *http.Client
	// BaseURL is the API root; "" is https://<Host>/api/v4. Tests point it at
	// a stub, and AGENTBOX_GITLAB_API does for every host, as
	// AGENTBOX_GITHUB_API does for GitHub.
	BaseURL string
}

var _ forge.Forge = Client{}

// Kind is GitLab.
func (Client) Kind() forge.Kind { return forge.GitLab }

func (c Client) apiRoot() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	if base := strings.TrimRight(os.Getenv("AGENTBOX_GITLAB_API"), "/"); base != "" {
		return base
	}
	host := c.Host
	if host == "" {
		host = DefaultHost
	}
	return "https://" + host + "/api/v4"
}

// project is a repository as GitLab's API names it: its whole path, with the
// slashes escaped, which every /projects/:id route accepts in place of the id.
func project(repo forge.Repo) string {
	return "/projects/" + url.PathEscape(repo.String())
}

// do sends a request and decodes its JSON response. A nil body sends none; a
// nil out discards the response. The response's headers come back for the
// watch's rate limit.
func (c Client) do(ctx context.Context, method, path string, body, out any) (http.Header, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.apiRoot()+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		// GitLab takes personal, project and group access tokens, and OAuth
		// tokens, as a bearer token.
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		return res.Header, apiError(path, res)
	}
	if out == nil {
		_, err := io.Copy(io.Discard, res.Body)
		return res.Header, err
	}
	return res.Header, json.NewDecoder(res.Body).Decode(out)
}

func (c Client) get(ctx context.Context, path string, out any) error {
	_, err := c.do(ctx, http.MethodGet, path, nil, out)
	return err
}

// apiError turns a non-2xx response into an error with GitLab's own words.
// GitLab's message is a string ("404 Project Not Found"), an object of field
// errors ({"base": ["..."]}) or a list, and some routes answer "error"
// instead.
func apiError(path string, res *http.Response) error {
	data, _ := io.ReadAll(res.Body)
	message := messageOf(data)
	switch res.StatusCode {
	case http.StatusUnauthorized:
		return fmt.Errorf("%w (%s): %s", ErrBadToken, res.Status, message)
	case http.StatusTooManyRequests:
		until := time.Now().Add(time.Minute)
		if secs, err := strconv.ParseInt(res.Header.Get("RateLimit-Reset"), 10, 64); err == nil && secs > 0 {
			until = time.Unix(secs, 0)
		} else if secs, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil {
			until = time.Now().Add(time.Duration(secs) * time.Second)
		}
		return &forge.RateLimitError{Until: until, Message: res.Status, Forge: "GitLab"}
	case http.StatusForbidden, http.StatusNotFound:
		return &refusal{fmt.Errorf("%w: %s (%s): %s", ErrNoAccess, path, res.Status, message), message}
	}
	if message != "" {
		return fmt.Errorf("GitLab %s for %s: %s", res.Status, path, message)
	}
	return fmt.Errorf("GitLab %s for %s", res.Status, path)
}

type refusal struct {
	err    error
	reason string
}

func (r *refusal) Error() string { return r.err.Error() }
func (r *refusal) Unwrap() error { return r.err }

// Refused is GitLab's own reason for a 403 or 404, or "" for any other error.
func Refused(err error) string {
	var r *refusal
	if errors.As(err, &r) {
		return r.reason
	}
	return ""
}

func messageOf(data []byte) string {
	var body struct {
		Message json.RawMessage `json:"message"`
		Error   string          `json:"error"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return strings.TrimSpace(string(data))
	}
	if len(body.Message) == 0 {
		return body.Error
	}
	var s string
	if json.Unmarshal(body.Message, &s) == nil {
		return s
	}
	var list []string
	if json.Unmarshal(body.Message, &list) == nil {
		return strings.Join(list, "; ")
	}
	var fields map[string]any
	if json.Unmarshal(body.Message, &fields) == nil {
		var parts []string
		for k, v := range fields {
			parts = append(parts, fmt.Sprintf("%s %v", k, v))
		}
		return strings.Join(parts, "; ")
	}
	return string(body.Message)
}

// Login is the username the token belongs to.
func (c Client) Login(ctx context.Context) (string, error) {
	var user struct {
		Username string `json:"username"`
	}
	if err := c.get(ctx, "/user", &user); err != nil {
		return "", err
	}
	return user.Username, nil
}

// Image is not offered: GitLab's uploads are behind a browser session, not
// an API token, until a release that serves them to tokens.
func (Client) Image(context.Context, forge.Repo, string) (*http.Response, error) {
	return nil, fmt.Errorf("GitLab images: %w", forge.ErrUnsupported)
}
