package skills

// Skills a Claude organization provisions (Team and Enterprise "org skills"),
// read the way Claude Code reads them, so that agents and leads signed in to
// that organization's Claude account get them too.
//
// Claude Code finds them with its skills sync (internal names
// tengu_claudeai_skills_sync_*, in the CLI's bundle, 2.1.x): with the
// account's claude.ai OAuth token as a bearer, it asks
//
//	GET {api}/api/oauth/organizations/{orgUUID}/skills/list-skills?include_wiggle_skills=true
//
// for every skill the account can see, and downloads each it keeps as a zip
// of `<name>/SKILL.md` and its files from
//
//	GET {api}/api/oauth/organizations/{orgUUID}/skills/{id}/download
//
// A listed skill is the organization's when it wasn't made by Anthropic, isn't
// shared with the user one by one, and is partitioned by organization
// (creator_type, is_shared, partition_by: Claude Code's own test); Claude Code
// drops the ones whose enabled is false, and so does this.
//
// Claude Code inside an agent never gets there: it runs on a token from
// `claude setup-token` (CLAUDE_CODE_OAUTH_TOKEN), which may not read
// /api/oauth/profile, so it never learns the organization's UUID and doesn't
// sync. The token is allowed to list and download skills, though, so AgentBox
// does it for them. The UUID comes from the profile when the token may read
// it, and otherwise from the anthropic-organization-id header Anthropic puts
// on every API answer, here a free count_tokens call.
//
// Nothing here is an error to the user: an account whose organization has no
// skills, a personal account, an API-key login or a network failure all come
// out as no org skills.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"agentbox/internal/state"
)

// OrgSkill is one skill a Claude organization provisions, with its files.
type OrgSkill struct {
	// ID is Anthropic's, which its download is asked by.
	ID string
	// Name is its folder's name in an agent: its SKILL.md's, else the
	// listing's, made valid.
	Name          string
	Description   string
	UserInvocable bool
	UpdatedAt     time.Time
	Files         []state.SkillFile
}

// OrgClient fetches a Claude account's org skills.
type OrgClient struct {
	// Base is Anthropic's API, https://api.anthropic.com unless
	// ANTHROPIC_BASE_URL says otherwise (AnthropicAPI).
	Base string
	HTTP *http.Client
}

// AnthropicAPI is where Claude Code sends its requests: ANTHROPIC_BASE_URL, or
// Anthropic's API.
func AnthropicAPI() string {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("ANTHROPIC_BASE_URL")), "/")
	if base == "" {
		return "https://api.anthropic.com"
	}
	return base
}

// orgSkillsTimeout bounds one whole fetch, listing and downloads.
const orgSkillsTimeout = 30 * time.Second

// uuidish is what goes in the path as the organization: one plain segment,
// as Claude Code insists.
var uuidish = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// OrgStatusError is Anthropic refusing to list an organization's skills.
type OrgStatusError struct {
	Code int
	msg  string
}

func (e *OrgStatusError) Error() string { return e.msg }

// OrgSkills lists the organization's skills for an OAuth token, with their
// files. A skill that can't be downloaded or read is left out; an error means
// none could be listed.
func (c OrgClient) OrgSkills(ctx context.Context, token string) ([]OrgSkill, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("no token")
	}
	ctx, cancel := context.WithTimeout(ctx, orgSkillsTimeout)
	defer cancel()
	org, err := c.orgUUID(ctx, token)
	if err != nil {
		return nil, err
	}
	listed, err := c.list(ctx, token, org)
	if err != nil {
		return nil, err
	}
	var out []OrgSkill
	seen := map[string]bool{}
	for _, l := range listed {
		if !l.isOrgs() {
			continue
		}
		sk, err := c.download(ctx, token, org, l)
		if err != nil || seen[sk.Name] {
			continue
		}
		seen[sk.Name] = true
		out = append(out, sk)
	}
	return out, nil
}

// listedSkill is one entry of list-skills, the fields used here.
type listedSkill struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	CreatorType   string `json:"creator_type"`
	PartitionBy   string `json:"partition_by"`
	IsShared      bool   `json:"is_shared"`
	Enabled       *bool  `json:"enabled"`
	UserInvocable *bool  `json:"user_invocable"`
	UpdatedAt     string `json:"updated_at"`
}

// isOrgs is Claude Code's test for an organization's skill, and its test for
// one the user has on.
func (l listedSkill) isOrgs() bool {
	if l.Enabled != nil && !*l.Enabled {
		return false
	}
	return l.ID != "" && l.CreatorType != "" && l.CreatorType != "anthropic" && !l.IsShared && l.PartitionBy == "organization"
}

func (c OrgClient) base() string {
	if c.Base != "" {
		return strings.TrimRight(c.Base, "/")
	}
	return AnthropicAPI()
}

func (c OrgClient) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// do sends a request the way Claude Code's org-scoped calls do.
func (c OrgClient) do(ctx context.Context, method, p, token, org string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base()+p, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	if org != "" {
		req.Header.Set("x-organization-uuid", org)
	}
	return c.client().Do(req)
}

// orgUUID is the organization behind a token: the profile's, or, for a token
// that may only run models, the one Anthropic names on a count_tokens answer.
func (c OrgClient) orgUUID(ctx context.Context, token string) (string, error) {
	if resp, err := c.do(ctx, http.MethodGet, "/api/oauth/profile", token, "", nil); err == nil {
		var profile struct {
			Organization struct {
				UUID string `json:"uuid"`
			} `json:"organization"`
		}
		ok := resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&profile) == nil
		_ = resp.Body.Close()
		if ok && uuidish.MatchString(profile.Organization.UUID) {
			return profile.Organization.UUID, nil
		}
	}
	body := `{"model":"claude-haiku-4-5","messages":[{"role":"user","content":"."}]}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+"/v1/messages/count_tokens", strings.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	resp, err := c.client().Do(req)
	if err != nil {
		return "", err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if org := resp.Header.Get("anthropic-organization-id"); uuidish.MatchString(org) {
		return org, nil
	}
	return "", &OrgStatusError{resp.StatusCode, fmt.Sprintf("no organization named for the token (Anthropic answered %s)", resp.Status)}
}

func (c OrgClient) list(ctx context.Context, token, org string) ([]listedSkill, error) {
	resp, err := c.do(ctx, http.MethodGet, "/api/oauth/organizations/"+url.PathEscape(org)+"/skills/list-skills?include_wiggle_skills=true", token, org, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, &OrgStatusError{resp.StatusCode, "listing the organization's skills: " + resp.Status}
	}
	var out struct {
		Skills []listedSkill `json:"skills"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("listing the organization's skills: %w", err)
	}
	return out.Skills, nil
}

// download fetches one skill's zip and reads it into files.
func (c OrgClient) download(ctx context.Context, token, org string, l listedSkill) (OrgSkill, error) {
	resp, err := c.do(ctx, http.MethodGet, "/api/oauth/organizations/"+url.PathEscape(org)+"/skills/"+url.PathEscape(l.ID)+"/download", token, org, nil)
	if err != nil {
		return OrgSkill{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return OrgSkill{}, fmt.Errorf("downloading %s: %s", l.Name, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
	if err != nil {
		return OrgSkill{}, err
	}
	if len(data) > MaxBytes {
		return OrgSkill{}, fmt.Errorf("%s is larger than %d MB", l.Name, MaxBytes>>20)
	}
	files, err := Unzip(data)
	if err != nil {
		return OrgSkill{}, fmt.Errorf("%s: %w", l.Name, err)
	}
	sk := OrgSkill{ID: l.ID, Description: l.Description, UserInvocable: l.UserInvocable == nil || *l.UserInvocable, Files: files}
	if t, err := time.Parse(time.RFC3339Nano, l.UpdatedAt); err == nil {
		sk.UpdatedAt = t
	}
	n := Slug(l.Name)
	for _, f := range files {
		if f.Path == File {
			if meta, _, err := Parse(string(f.Content)); err == nil {
				if s := Slug(meta.Name); s != "" {
					n = s
				}
				if meta.Description != "" {
					sk.Description = meta.Description
				}
				if !meta.UserInvocable {
					sk.UserInvocable = false
				}
			}
		}
	}
	sk.Name = n
	if _, err := Check(n, files); err != nil {
		return OrgSkill{}, err
	}
	return sk, nil
}

// Unzip reads a skill's zip into its files: SKILL.md and the rest, relative to
// the folder holding SKILL.md (the zip has them under `<name>/`). Folders,
// links and anything outside that folder are left out.
func Unzip(data []byte) ([]state.SkillFile, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("not a zip: %w", err)
	}
	// The skill's folder is the shallowest one with a SKILL.md.
	root := ""
	found := false
	for _, f := range zr.File {
		p := path.Clean(strings.TrimPrefix(f.Name, "/"))
		if path.Base(p) != File {
			continue
		}
		dir := path.Dir(p)
		if dir == "." {
			dir = ""
		}
		if !found || depth(dir) < depth(root) {
			root, found = dir, true
		}
	}
	if !found {
		return nil, errors.New("the zip has no SKILL.md")
	}
	var out []state.SkillFile
	total := 0
	for _, f := range zr.File {
		if !f.Mode().IsRegular() {
			continue
		}
		p := path.Clean(strings.TrimPrefix(f.Name, "/"))
		if root != "" {
			if !strings.HasPrefix(p, root+"/") {
				continue
			}
			p = strings.TrimPrefix(p, root+"/")
		}
		if checkPath(p) != nil {
			continue
		}
		if len(out) >= MaxFiles {
			return nil, fmt.Errorf("it has more than %d files", MaxFiles)
		}
		if f.UncompressedSize64 > MaxFileBytes {
			return nil, fmt.Errorf("%s is larger than %d MB", p, MaxFileBytes>>20)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		content, err := io.ReadAll(io.LimitReader(rc, MaxFileBytes+1))
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		if len(content) > MaxFileBytes {
			return nil, fmt.Errorf("%s is larger than %d MB", p, MaxFileBytes>>20)
		}
		total += len(content)
		if total > MaxBytes {
			return nil, fmt.Errorf("it holds more than %d MB", MaxBytes>>20)
		}
		out = append(out, state.SkillFile{Path: p, Mode: fileMode(f.Mode().Perm(), content), Content: content})
	}
	return out, nil
}

// depth is how many folders deep a zip's folder is, "" being the top.
func depth(dir string) int {
	if dir == "" {
		return 0
	}
	return strings.Count(dir, "/") + 1
}
