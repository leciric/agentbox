package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// prTarget is the pull request the proof goes on, and how to reach GitHub.
type prTarget struct {
	Owner, Repo string
	Number      int
	RepoID      int64
	Head        string // the PR head's commit
	Title, Body string // the PR's, for the main artifact's heading and summary
	Token       string
	API         string // https://api.github.com
	Uploads     string // https://uploads.github.com
	Web         string // https://github.com, for links between artifacts
	HTTP        *http.Client
}

// prArtifact is an artifact as GitHub lists it.
type prArtifact struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
	Type   string `json:"type"`
}

// link is the artifact's page in the pull request's Artifacts tab:
// /pull/{n}/artifacts/{number}. GitHub documents no web URL; this is the route
// github.com serves (an artifact is addressed by number, a name 404s).
func (t prTarget) link(number int) string {
	return fmt.Sprintf("%s/%s/%s/pull/%d/artifacts/%d", t.Web, t.Owner, t.Repo, t.Number, number)
}

func (t prTarget) commitLink(sha string) string {
	return fmt.Sprintf("%s/%s/%s/commit/%s", t.Web, t.Owner, t.Repo, sha)
}

func (t prTarget) headers(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+t.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
}

// ghError is GitHub's answer to a request that failed.
type ghError struct {
	Status  int
	Message string
	Retry   string
}

func (e *ghError) Error() string {
	switch e.Status {
	case http.StatusNotFound, http.StatusForbidden:
		return fmt.Sprintf("GitHub answered %d (%s): this needs write access to the repository, and pull request artifacts turned on in Feature preview", e.Status, e.Message)
	case http.StatusTooManyRequests:
		return fmt.Sprintf("GitHub is throttling artifact writes (retry after %s)", e.Retry)
	}
	return fmt.Sprintf("GitHub answered %d: %s", e.Status, e.Message)
}

func statusOf(err error) int {
	var e *ghError
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

func (t prTarget) do(req *http.Request, out any) (int, error) {
	t.headers(req)
	resp, err := t.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		msg := strings.TrimSpace(string(body))
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &e) == nil && e.Message != "" {
			msg = e.Message
		}
		return resp.StatusCode, &ghError{Status: resp.StatusCode, Message: msg, Retry: resp.Header.Get("Retry-After")}
	}
	if out != nil && len(body) > 0 {
		return resp.StatusCode, json.Unmarshal(body, out)
	}
	return resp.StatusCode, nil
}

func (t prTarget) artifactsURL(name string) string {
	u := fmt.Sprintf("%s/repos/%s/%s/pulls/%d/artifacts", t.API, t.Owner, t.Repo, t.Number)
	if name != "" {
		u += "/" + url.PathEscape(name)
	}
	return u
}

// list is every artifact on the pull request, of every commit. It is also
// the probe for the preview: GitHub answers 404 or 403 to a login without it
// (the docs say nothing of it; a pull request that exists, as gh just found
// it, can only 404 for that or for a lack of access).
func (t prTarget) list(ctx context.Context) ([]prArtifact, error) {
	var all []prArtifact
	for page := 1; page <= 20; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.artifactsURL("")+"?commit_oid=all&per_page=100&page="+strconv.Itoa(page), nil)
		if err != nil {
			return nil, err
		}
		var got []prArtifact
		if _, err := t.do(req, &got); err != nil {
			return nil, err
		}
		all = append(all, got...)
		if len(got) < 100 {
			break
		}
	}
	return all, nil
}

// put creates or replaces the caller's artifact of this name: PUT
// .../artifacts/{name}, body {body, type, commit_oid}. It returns the
// artifact's number (0 if GitHub gave none) and whether it was created. An
// artifact's type can't change: one of the other type is deleted and made
// again.
func (t prTarget) put(ctx context.Context, name, typ, body, commit string) (number int, created bool, err error) {
	payload := map[string]string{"body": body, "type": typ}
	if commit != "" {
		payload["commit_oid"] = commit
	}
	buf, _ := json.Marshal(payload)
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, t.artifactsURL(name), bytes.NewReader(buf))
		if err != nil {
			return 0, false, err
		}
		req.Header.Set("Content-Type", "application/json")
		var out struct {
			Number   int `json:"number"`
			Artifact struct {
				Number int `json:"number"`
			} `json:"artifact"`
		}
		status, err := t.do(req, &out)
		if status == http.StatusConflict && try == 0 {
			if derr := t.del(ctx, name); derr == nil {
				continue
			}
		}
		if err != nil {
			return 0, false, err
		}
		return max(out.Number, out.Artifact.Number), status == http.StatusCreated, nil
	}
}

// del deletes the caller's own artifact of this name (by name, GitHub only
// matches the caller's, so another's artifact of the same name is safe).
func (t prTarget) del(ctx context.Context, name string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, t.artifactsURL(name), nil)
	if err != nil {
		return err
	}
	_, err = t.do(req, nil)
	return err
}

// upload sends a file the way gh --attach does (POST
// uploads.github.com/user-attachments/assets) and returns its URL.
func (t prTarget) upload(ctx context.Context, data []byte, file, mime string) (string, error) {
	q := url.Values{"name": {path.Base(file)}, "content_type": {mime}, "repository_id": {strconv.FormatInt(t.RepoID, 10)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.Uploads+"/user-attachments/assets?"+q.Encode(), bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	var out struct {
		URL string `json:"url"`
	}
	if _, err := t.do(req, &out); err != nil {
		return "", err
	}
	if out.URL == "" {
		return "", errors.New("the server returned no asset URL")
	}
	return out.URL, nil
}

// previewState is whether the gh login has the Pull Request Artifacts
// preview, as last probed.
type previewState struct {
	On      bool      `json:"on"`
	Reason  string    `json:"reason,omitempty"` // GitHub's answer, when off
	At      time.Time `json:"at"`
	Fetched bool      `json:"-"` // probed now, rather than from the cache
}

// previewCacheTTL bounds the session's cache: /t, where it lives in an
// agent, is emptied as the machine starts, and elsewhere it is still
// asked again twice a day.
const previewCacheTTL = 12 * time.Hour

func previewCachePath() string {
	return filepath.Join(os.TempDir(), "agentbox-pr-artifacts.json")
}

// previewKey names a login and repository without keeping the token.
func (t prTarget) previewKey() string {
	h := sha256.Sum256([]byte(t.Token))
	return hex.EncodeToString(h[:8]) + " " + t.Owner + "/" + t.Repo
}

func loadPreviewCache() map[string]previewState {
	m := map[string]previewState{}
	if b, err := os.ReadFile(previewCachePath()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (t prTarget) cachedPreview(now time.Time) (previewState, bool) {
	s, ok := loadPreviewCache()[t.previewKey()]
	if !ok || now.Sub(s.At) > previewCacheTTL || now.Before(s.At) {
		return previewState{}, false
	}
	return s, true
}

func (t prTarget) savePreview(s previewState) {
	m := loadPreviewCache()
	m[t.previewKey()] = s
	if b, err := json.Marshal(m); err == nil {
		_ = os.WriteFile(previewCachePath(), b, 0o600)
	}
}

// probe lists the artifacts, which says whether the preview is on. A cached
// "off" is trusted (recheck asks again); "on" is always listed afresh, since
// the listing is needed to remove groups that are gone.
func (t prTarget) probe(ctx context.Context, recheck bool) (previewState, []prArtifact, error) {
	now := time.Now()
	if s, ok := t.cachedPreview(now); ok && !s.On && !recheck {
		return s, nil, nil
	}
	arts, err := t.list(ctx)
	switch st := statusOf(err); {
	case err == nil:
		s := previewState{On: true, At: now, Fetched: true}
		t.savePreview(s)
		return s, arts, nil
	case st == http.StatusNotFound || st == http.StatusForbidden:
		var ge *ghError
		errors.As(err, &ge)
		s := previewState{Reason: fmt.Sprintf("GitHub answered %d %s to listing the pull request's artifacts", st, ge.Message), At: now, Fetched: true}
		t.savePreview(s)
		return s, nil, nil
	default:
		return previewState{}, nil, err
	}
}

func (s previewState) String() string {
	when := "checked just now"
	if !s.Fetched {
		when = "cached from " + s.At.Local().Format("15:04") + "; --recheck asks again"
	}
	if s.On {
		return "on (" + when + ")"
	}
	return "off: " + s.Reason + " (" + when + ")"
}

var prURLRE = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/pull/(\d+)`)

// ghTarget finds the pull request of the branch checked out in dir, with gh's
// own login, so no credential is handled beyond reading its token.
func ghTarget(ctx context.Context, dir string) (prTarget, error) {
	out, err := ghOutput(ctx, dir, "pr", "view", "--json", "number,url,headRefOid,title,body")
	if err != nil {
		return prTarget{}, fmt.Errorf("%w (open the pull request first: gh pr create)", err)
	}
	var pr struct {
		Number     int    `json:"number"`
		URL        string `json:"url"`
		HeadRefOid string `json:"headRefOid"`
		Title      string `json:"title"`
		Body       string `json:"body"`
	}
	if err := json.Unmarshal(out, &pr); err != nil {
		return prTarget{}, err
	}
	m := prURLRE.FindStringSubmatch(pr.URL)
	if m == nil {
		return prTarget{}, fmt.Errorf("%s isn't a github.com pull request: artifacts are only on github.com", pr.URL)
	}
	idOut, err := ghOutput(ctx, dir, "api", "repos/"+m[1]+"/"+m[2], "--jq", ".id")
	if err != nil {
		return prTarget{}, err
	}
	id, err := strconv.ParseInt(strings.TrimSpace(string(idOut)), 10, 64)
	if err != nil {
		return prTarget{}, fmt.Errorf("repository id: %w", err)
	}
	tok, err := ghOutput(ctx, dir, "auth", "token")
	if err != nil {
		return prTarget{}, err
	}
	return prTarget{
		Owner: m[1], Repo: m[2], Number: pr.Number, RepoID: id, Head: pr.HeadRefOid,
		Title: pr.Title, Body: pr.Body,
		Token: strings.TrimSpace(string(tok)), API: "https://api.github.com",
		Uploads: "https://uploads.github.com", Web: "https://github.com", HTTP: http.DefaultClient,
	}, nil
}

func ghOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return nil, fmt.Errorf("gh %s: %s", args[0], strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("gh %s: %w", args[0], err)
	}
	return out, nil
}
