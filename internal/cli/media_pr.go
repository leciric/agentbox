package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// GitHub's upload limits, as gh applies them to --attach: images 10 MiB; for
// video the real cap depends on the account's plan, so 100 MiB is the generous
// bound and the server refuses the rest.
const (
	maxPRImageBytes int64 = 10 << 20
	maxPRVideoBytes int64 = 100 << 20
)

// artifactNameRE is GitHub's rule for a pull request artifact's name.
var artifactNameRE = regexp.MustCompile(`^[\p{L}\p{N}]([\p{L}\p{N}\p{M} ._-]{0,229}[\p{L}\p{N}\p{M}])?$`)

// prTarget is the pull request an artifact goes on, and how to reach GitHub.
type prTarget struct {
	Owner, Repo string
	Number      int
	RepoID      int64
	Head        string // the PR head's commit
	Token       string
	API         string // https://api.github.com
	Uploads     string // https://uploads.github.com
	HTTP        *http.Client
}

// prAsset is one piece of media to show in the artifact.
type prAsset struct {
	Name, Kind, Mime, Text string
	Open                   func() (io.ReadCloser, error)
	Size                   int64
}

var assetTypes = map[string]string{
	"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp",
	"video/mp4": "mp4", "video/quicktime": "mov", "video/webm": "webm",
}

// renderArtifact uploads each asset the way gh pr create --attach does
// (POST uploads.github.com/user-attachments/assets) and returns the Markdown
// that shows them. An asset that can't be uploaded is named with the reason
// rather than failing the whole artifact; warn hears each one.
func (t prTarget) renderArtifact(ctx context.Context, title string, assets []prAsset, warn func(string)) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", title)
	uploaded := 0
	for _, a := range assets {
		fmt.Fprintf(&b, "\n## %s\n\n", a.Name)
		if a.Kind == "note" {
			b.WriteString(a.Text + "\n")
			continue
		}
		ext, ok := assetTypes[a.Mime]
		if !ok {
			ext = ""
		}
		isVideo := strings.HasPrefix(a.Mime, "video/")
		limit := maxPRImageBytes
		if isVideo {
			limit = maxPRVideoBytes
		}
		var link string
		var err error
		switch {
		case !ok:
			err = fmt.Errorf("%s can't be uploaded to GitHub, only png, jpg, gif, webp, mp4, mov and webm", orDefault(a.Mime, "this file type"))
		case a.Size > limit:
			err = fmt.Errorf("it is %d MiB, over GitHub's %d MiB limit for this kind of file", a.Size>>20, limit>>20)
		default:
			link, err = t.upload(ctx, a, a.Name+"."+ext)
		}
		if err != nil {
			warn(fmt.Sprintf("%s: %v", a.Name, err))
			fmt.Fprintf(&b, "_Not uploaded (%v); it is in the agent's Media tab._\n", err)
			continue
		}
		uploaded++
		if isVideo {
			b.WriteString(link + "\n") // a bare asset URL renders as a player
		} else {
			fmt.Fprintf(&b, "![%s](%s)\n", a.Name, link)
		}
	}
	if len(assets) > 0 && uploaded == 0 {
		return "", errors.New("nothing could be uploaded")
	}
	return b.String(), nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (t prTarget) upload(ctx context.Context, a prAsset, file string) (string, error) {
	f, err := a.Open()
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	q := url.Values{"name": {path.Base(file)}, "content_type": {a.Mime}, "repository_id": {strconv.FormatInt(t.RepoID, 10)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.Uploads+"/user-attachments/assets?"+q.Encode(), f)
	if err != nil {
		return "", err
	}
	req.ContentLength = a.Size
	req.Header.Set("Content-Type", "application/octet-stream")
	t.headers(req)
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

func (t prTarget) headers(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+t.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
}

func (t prTarget) do(req *http.Request, out any) (int, error) {
	resp, err := t.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		msg := strings.TrimSpace(string(body))
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &e) == nil && e.Message != "" {
			msg = e.Message
		}
		switch resp.StatusCode {
		case http.StatusNotFound, http.StatusForbidden:
			return resp.StatusCode, fmt.Errorf("GitHub answered %d (%s): this needs write access to the repository, and pull request artifacts turned on in Feature preview", resp.StatusCode, msg)
		case http.StatusTooManyRequests:
			return resp.StatusCode, fmt.Errorf("GitHub is rate limiting (retry after %s)", resp.Header.Get("Retry-After"))
		}
		return resp.StatusCode, fmt.Errorf("GitHub answered %d: %s", resp.StatusCode, msg)
	}
	if out != nil {
		return resp.StatusCode, json.Unmarshal(body, out)
	}
	return resp.StatusCode, nil
}

// put creates or replaces the artifact: PUT .../pulls/{n}/artifacts/{name},
// body {body, type, commit_oid}. It reports whether it was created.
func (t prTarget) put(ctx context.Context, name, markdown, commit string) (created bool, err error) {
	payload := map[string]string{"body": markdown, "type": "generic"}
	if commit != "" {
		payload["commit_oid"] = commit
	}
	buf, _ := json.Marshal(payload)
	u := fmt.Sprintf("%s/repos/%s/%s/pulls/%d/artifacts/%s", t.API, t.Owner, t.Repo, t.Number, url.PathEscape(name))
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(buf))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	t.headers(req)
	status, err := t.do(req, nil)
	return status == http.StatusCreated, err
}

var prURLRE = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/pull/(\d+)`)

// ghTarget finds the pull request of the branch checked out in dir, with gh's
// own login, so no credential is handled beyond reading its token.
func ghTarget(ctx context.Context, dir string) (prTarget, error) {
	gh := func(args ...string) ([]byte, error) {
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
	out, err := gh("pr", "view", "--json", "number,url,headRefOid")
	if err != nil {
		return prTarget{}, fmt.Errorf("%w (open the pull request first: gh pr create)", err)
	}
	var pr struct {
		Number     int    `json:"number"`
		URL        string `json:"url"`
		HeadRefOid string `json:"headRefOid"`
	}
	if err := json.Unmarshal(out, &pr); err != nil {
		return prTarget{}, err
	}
	m := prURLRE.FindStringSubmatch(pr.URL)
	if m == nil {
		return prTarget{}, fmt.Errorf("%s isn't a github.com pull request: artifacts are only on github.com", pr.URL)
	}
	idOut, err := gh("api", "repos/"+m[1]+"/"+m[2], "--jq", ".id")
	if err != nil {
		return prTarget{}, err
	}
	id, err := strconv.ParseInt(strings.TrimSpace(string(idOut)), 10, 64)
	if err != nil {
		return prTarget{}, fmt.Errorf("repository id: %w", err)
	}
	tok, err := gh("auth", "token")
	if err != nil {
		return prTarget{}, err
	}
	return prTarget{
		Owner: m[1], Repo: m[2], Number: pr.Number, RepoID: id, Head: pr.HeadRefOid,
		Token: strings.TrimSpace(string(tok)), API: "https://api.github.com",
		Uploads: "https://uploads.github.com", HTTP: http.DefaultClient,
	}, nil
}

// newMediaPRCmd puts media on the agent's pull request as an artifact: GitHub's
// Artifacts tab, in public preview since 15 December 2026.
func newMediaPRCmd(a *app) *cobra.Command {
	var artifact, title string
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "pr [agent] <media>...",
		Short: "Show screenshots and recordings in the pull request's Artifacts tab",
		Long: `Uploads the named media (by name or id; newest of a name) to GitHub and writes them, as a
Markdown artifact, on the pull request of the branch checked out here (PUT
/repos/{owner}/{repo}/pulls/{n}/artifacts/{name}), tied to the branch's head commit. Run it
again to replace the artifact. Inside an agent, leave out the agent; on the host, name it.

Uploads use gh's login and the same endpoint as gh --attach, so it needs write access to the
repository and the "Pull Request Artifacts" feature preview turned on. Limits: images up to
10 MiB (png, jpg, gif, webp), videos up to 100 MiB (mp4, mov, webm; GitHub's plan may cap lower).
GitHub documents no limit on an artifact's size or its retention. Something that can't be uploaded is
named in the artifact with the reason, and in a warning. Notes are written as text.

Keep one screenshot in the pull request's description too, with gh pr create --attach (see
media save): the artifact is a preview and not every reviewer has it on.`,
		Example: `  agentbox media pr empty-state flow-recording
  agentbox media pr --artifact verification --title "Verification" before after`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !artifactNameRE.MatchString(artifact) || strings.Trim(artifact, "0123456789") == "" {
				return fmt.Errorf("artifact name %q isn't allowed: letters, numbers, spaces, . - _, starting with a letter or number, not only digits, at most 231 characters", artifact)
			}
			ref, names := splitRef(args, 1)
			c, err := a.scopedClient(cmd, ref)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			all, err := c.Media(ctx, ref)
			if err != nil {
				return err
			}
			var assets []prAsset
			for _, name := range names {
				i := -1
				for n, it := range all { // newest first
					if it.ID == name || it.Name == name {
						i = n
						break
					}
				}
				if i < 0 {
					return fmt.Errorf("no media with id or name %q: see agentbox media list", name)
				}
				it := all[i]
				switch {
				case it.Kind != "note" && it.Meta.Entry != "":
					return fmt.Errorf("%q is a directory: zip it, or use one screenshot of it", name)
				case it.Kind == "note":
					assets = append(assets, prAsset{Name: it.Name, Kind: "note", Text: it.Text})
				default:
					id := it.ID
					assets = append(assets, prAsset{Name: it.Name, Kind: it.Kind, Mime: it.Mime, Size: it.Size,
						Open: func() (io.ReadCloser, error) { return c.MediaFile(ctx, ref, id) }})
				}
			}
			dir := "."
			if ref != "" {
				ag, err := c.Agent(ctx, ref)
				if err != nil {
					return err
				}
				dir = ag.Worktree
			}
			t, err := ghTarget(ctx, dir)
			if err != nil {
				return err
			}
			if title == "" {
				title = "Proof"
			}
			md, err := t.renderArtifact(ctx, title, assets, func(m string) { _, _ = fmt.Fprintln(cmd.ErrOrStderr(), "warning: "+m) })
			if err != nil {
				return err
			}
			if dryRun {
				_, _ = fmt.Fprint(cmd.OutOrStdout(), md)
				return nil
			}
			created, err := t.put(ctx, artifact, md, t.Head)
			if err != nil {
				return fmt.Errorf("the files uploaded, but the artifact wasn't written: %w; fall back to gh pr edit --attach (see media save)", err)
			}
			verb := "Updated"
			if created {
				verb = "Created"
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s artifact %q on %s/%s#%d\n", verb, artifact, t.Owner, t.Repo, t.Number)
			return nil
		},
	}
	cmd.Flags().StringVar(&artifact, "artifact", "agentbox-proof", "the artifact's name on the pull request")
	cmd.Flags().StringVar(&title, "title", "", "the artifact's heading (default \"Proof\")")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "upload, and print the Markdown without writing the artifact")
	return cmd
}
