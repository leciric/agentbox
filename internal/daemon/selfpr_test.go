package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/forge"
	"agentbox/internal/gitlab/gitlabtest"
	"agentbox/internal/state"
)

// `agentbox pr` on a GitLab project, against a fake GitLab: refused while
// GitLab is off, then a merge request opened from the agent's branch with its
// screenshot uploaded, read back, and commented on, only where the project
// lets its agents open them.
func TestSelfPullRequestOnGitLab(t *testing.T) {
	t.Parallel()
	d, _, _ := skillsDaemon(t)
	ctx := context.Background()
	gl := gitlabtest.New("acme/platform/app")
	t.Cleanup(gl.Close)
	gl.Add(&gitlabtest.MR{Title: "Someone else's", Source: "other", Pipeline: &gitlabtest.Pipeline{ID: 3, Status: "failed",
		Jobs: []gitlabtest.Job{{Name: "unit", Status: "failed"}, {Name: "build", Status: "success"}}}})
	d.srv.cfg.GitLabAPI = gl.API()

	p, err := d.srv.store.Project(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	_ = exec.Command("git", "-C", p.Root, "remote", "remove", "origin").Run()
	if out, err := exec.Command("git", "-C", p.Root, "remote", "add", "origin", "git@gitlab.com:acme/platform/app.git").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	h := d.srv.inAgentRoutes("ab-hello-stack-agent-01")
	call := func(method, path string, body any) (int, string) {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		} else {
			reader = bytes.NewReader(nil)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, reader))
		return rec.Code, rec.Body.String()
	}

	// GitLab off: the remote is not one AgentBox reads, and it says how to
	// turn it on.
	if code, body := call("GET", "/v1/self/pr", nil); code == http.StatusOK || !strings.Contains(body, "turned on in AgentBox's Settings") {
		t.Fatalf("GitLab off: %d %s", code, body)
	}
	if err := d.srv.store.SetFlag(ctx, state.SettingForgeGitLab, true); err != nil {
		t.Fatal(err)
	}
	// On, but no token for gitlab.com.
	if code, body := call("GET", "/v1/self/pr", nil); code == http.StatusOK || !strings.Contains(body, "no GitLab token for gitlab.com") {
		t.Fatalf("no token: %d %s", code, body)
	}
	if err := d.srv.manager(nil).Creds.SaveGitLabToken("gitlab.com", gl.Token, "agent"); err != nil {
		t.Fatal(err)
	}
	code, body := call("GET", "/v1/self/pr", nil)
	var self api.SelfPullRequest
	if err := json.Unmarshal([]byte(body), &self); code != http.StatusOK || err != nil {
		t.Fatalf("%d %s", code, body)
	}
	if self.Forge != "gitlab" || self.Repo != "acme/platform/app" || self.Noun != "merge request" || self.Branch != "agentbox/agent-01" || self.PullRequest != nil {
		t.Fatalf("%+v", self)
	}
	// Someone else's by number, with its pipeline's jobs as checks.
	code, body = call("GET", "/v1/self/pr?number=!1", nil)
	self = api.SelfPullRequest{}
	if err := json.Unmarshal([]byte(body), &self); code != http.StatusOK || err != nil || self.PullRequest == nil {
		t.Fatalf("%d %s", code, body)
	}
	if pr := self.PullRequest; pr.Checks != "failing" || len(pr.CheckRuns) != 2 || pr.CheckRuns[0].Conclusion != "failure" {
		t.Fatalf("%+v", pr)
	}

	create := api.CreatePullRequestRequest{
		Title: "feat: export to CSV", Body: "Done.\n\n![The export](/tmp/export.png)",
		Attachments: []api.PullRequestAttachment{{Path: "/tmp/export.png", Alt: "The export", Data: []byte("png")}},
	}
	// The project doesn't let its agents open them yet.
	if code, body := call("POST", "/v1/self/pr", create); code == http.StatusCreated || !strings.Contains(body, "doesn't let its agents") {
		t.Fatalf("AgentPRs off: %d %s", code, body)
	}
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{AgentPRs: new(true)}); err != nil {
		t.Fatal(err)
	}
	code, body = call("POST", "/v1/self/pr", create)
	self = api.SelfPullRequest{}
	if err := json.Unmarshal([]byte(body), &self); code != http.StatusCreated || err != nil || self.PullRequest == nil {
		t.Fatalf("create: %d %s", code, body)
	}
	mr := gl.MR(self.PullRequest.Number)
	if mr.Source != "agentbox/agent-01" || mr.Target != "main" || mr.Title != "feat: export to CSV" {
		t.Fatalf("%+v", mr)
	}
	if len(gl.Uploads) != 1 || !strings.Contains(mr.Description, "![The export](/uploads/") || strings.Contains(mr.Description, "/tmp/export.png") {
		t.Fatalf("the screenshot wasn't uploaded and pointed at: %q %v", mr.Description, gl.Uploads)
	}

	number := self.PullRequest.Number
	if code, body := call("POST", "/v1/self/pr/comments", api.AddPullRequestCommentRequest{Number: number, Body: "Ready for review"}); code != http.StatusCreated {
		t.Fatalf("comment: %d %s", code, body)
	}
	code, body = call("GET", "/v1/self/pr/comments?number="+strconv.Itoa(number), nil)
	var comments api.PullRequestComments
	if err := json.Unmarshal([]byte(body), &comments); code != http.StatusOK || err != nil || len(comments.Comments) != 1 || comments.Comments[0].Body != "Ready for review" {
		t.Fatalf("comments: %d %s", code, body)
	}
	// With no number and no merge request of its own found by its commits,
	// there is nothing to comment on.
	if code, body := call("POST", "/v1/self/pr/comments", api.AddPullRequestCommentRequest{Body: "hi"}); code == http.StatusCreated || !strings.Contains(body, "has no merge request yet") {
		t.Fatalf("no number: %d %s", code, body)
	}
}


// On GitHub, attachments are refused with a reason the CLI recognises, so it
// hands the request to gh, which alone can upload them.
func TestSelfPullRequestAttachmentsOnGitHub(t *testing.T) {
	t.Parallel()
	d, _, _ := skillsDaemon(t)
	ctx := context.Background()
	p, err := d.srv.store.Project(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	_ = exec.Command("git", "-C", p.Root, "remote", "remove", "origin").Run()
	if out, err := exec.Command("git", "-C", p.Root, "remote", "add", "origin", "https://github.com/acme/app.git").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := d.srv.manager(nil).Creds.SaveGitHubToken("", "ghp_test"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{AgentPRs: new(true)}); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(api.CreatePullRequestRequest{Title: "t", Attachments: []api.PullRequestAttachment{{Path: "/tmp/a.png", Data: []byte("x")}}})
	rec := httptest.NewRecorder()
	d.srv.inAgentRoutes("ab-hello-stack-agent-01").ServeHTTP(rec, httptest.NewRequest("POST", "/v1/self/pr", bytes.NewReader(b)))
	var e api.Error
	if err := json.Unmarshal(rec.Body.Bytes(), &e); rec.Code != http.StatusNotImplemented || err != nil || e.Code != api.ErrorAttachmentsUnsupported {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if forge.GitHub.Noun() != "pull request" {
		t.Fatal("GitHub calls them pull requests")
	}
}
