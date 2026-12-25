package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/forge"
	"agentbox/internal/forges"
	"agentbox/internal/github"
	"agentbox/internal/state"
)

// `agentbox pr`: an agent's pull requests through the daemon's forge layer,
// on its own socket, so an agent needs neither gh nor glab and the same
// command works on GitHub and GitLab. It reads with the token the agent
// already has in its environment (its GitHub account, or its project's GitLab
// host's), so it can do nothing the agent couldn't do with gh; and it opens
// and comments only where the project lets its agents open pull requests
// (Project.AgentPRs), as the brief already says.

// selfForge is the calling agent, its project, and the forge it is on.
type selfForge struct {
	agent   state.Agent
	project state.Project
	remote  forge.Remote
	client  forge.Forge
}

func (f selfForge) describe() api.SelfForge {
	return api.SelfForge{
		Forge: string(f.remote.Kind), Host: f.remote.Host, Repo: f.remote.Repo.String(),
		Noun: f.remote.Kind.Noun(), Branch: f.agent.Branch,
	}
}

func (s *Server) selfForgeOf(ctx context.Context, instance string) (selfForge, error) {
	a, err := s.store.AgentByInstance(ctx, instance)
	if err != nil {
		return selfForge{}, err
	}
	p, err := s.store.Project(ctx, a.Project)
	if err != nil {
		return selfForge{}, err
	}
	r, err := s.remoteOf(ctx, p)
	if err != nil {
		if errors.Is(err, github.ErrNoRepo) {
			on, _ := s.store.Flag(ctx, state.SettingForgeGitLab)
			if !on {
				return selfForge{}, fmt.Errorf("%w; agentbox pr knows GitHub, and GitLab once it is turned on in AgentBox's Settings", err)
			}
			return selfForge{}, fmt.Errorf("%w; agentbox pr knows GitHub, gitlab.com and the GitLab hosts AgentBox has a token for", err)
		}
		return selfForge{}, err
	}
	token, err := s.forgeToken(p, r, a.GitHubAccount)
	if err != nil {
		if r.Kind == forge.GitLab {
			return selfForge{}, fmt.Errorf("AgentBox has no GitLab token for %s: ask for one with the memory server's request_credential tool (kind secret, GITLAB_TOKEN)", r.Host)
		}
		return selfForge{}, errors.New("AgentBox has no GitHub account for this agent: ask for one with the memory server's request_credential tool (kind github)")
	}
	return selfForge{agent: a, project: p, remote: r, client: forges.New(r, token, s.forgeOptions(ctx))}, nil
}

// numberOf is the ?number= asked for, or the agent's own pull request's,
// found by its commits as the finish notice finds it (prFor). 0 when it has
// none.
func (s *Server) numberOf(ctx context.Context, r *http.Request, f selfForge, asked int) (int, error) {
	if asked == 0 {
		if q := r.URL.Query().Get("number"); q != "" {
			n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimPrefix(q, "#"), "!"))
			if err != nil || n <= 0 {
				return 0, fmt.Errorf("invalid number %q", q)
			}
			asked = n
		}
	}
	if u := f.agent.Untrusted; u != nil {
		if asked != 0 && asked != u.Number {
			return 0, fmt.Errorf("%s works on #%d, from a fork the user hasn't allowed, and reads only that one", f.agent.Ref(), u.Number)
		}
		return u.Number, nil
	}
	if asked > 0 {
		return asked, nil
	}
	if pr := s.prFor(ctx, f.agent); pr != nil {
		return pr.Number, nil
	}
	return 0, nil
}

func (s *Server) selfPRDetail(ctx context.Context, f selfForge, number int) (*api.PullRequestDetail, error) {
	pr, err := f.client.PullRequestDetail(ctx, f.remote.Repo, number)
	if err != nil {
		return nil, err
	}
	out := &api.PullRequestDetail{
		PullRequest:  toAPIPullRequests([]forge.PullRequest{pr.PullRequest})[0],
		Body:         pr.Body,
		ChangedFiles: pr.ChangedFiles,
		CheckRuns:    []api.PullCheck{},
	}
	for _, c := range pr.CheckRuns {
		out.CheckRuns = append(out.CheckRuns, api.PullCheck{Name: c.Name, Status: c.Status, Conclusion: c.Conclusion, URL: c.URL})
	}
	s.prWatch.overlay(f.project.Name, &out.PullRequest)
	return out, nil
}

// selfPullRequest is GET /v1/self/pr: one pull request, or the agent's own.
func (s *Server) selfPullRequest(instance string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		f, err := s.selfForgeOf(ctx, instance)
		if err != nil {
			return err
		}
		out := api.SelfPullRequest{SelfForge: f.describe()}
		number, err := s.numberOf(ctx, r, f, 0)
		if err != nil || number == 0 {
			if err == nil {
				err = writeJSON(w, http.StatusOK, out)
			}
			return err
		}
		if out.PullRequest, err = s.selfPRDetail(ctx, f, number); err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, out)
	}
}

func (f selfForge) mayWrite() error {
	if err := agent.RefuseUntrusted(f.agent, "write access to "+f.remote.Kind.Name()); err != nil {
		return err
	}
	if !f.project.AgentPRs {
		return fmt.Errorf("project %s doesn't let its agents open or comment on %ss: leave that to the user and the project's chat", f.project.Name, f.remote.Kind.Noun())
	}
	return nil
}

// createSelfPullRequest is POST /v1/self/pr: a pull request from the agent's
// branch, its attachments uploaded first where the forge takes uploads.
func (s *Server) createSelfPullRequest(instance string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		var req api.CreatePullRequestRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		f, err := s.selfForgeOf(ctx, instance)
		if err != nil {
			return err
		}
		if err := f.mayWrite(); err != nil {
			return err
		}
		if strings.TrimSpace(req.Title) == "" {
			return errors.New("a title is needed: --title")
		}
		head := req.Head
		if head == "" {
			head = f.agent.Branch
		}
		body := req.Body
		if len(req.Attachments) > 0 {
			up, ok := f.client.(uploader)
			if !ok {
				return writeJSON(w, http.StatusNotImplemented, api.Error{
					Error: fmt.Sprintf("AgentBox can't upload attachments to %s: gh pr create --attach does", f.remote.Kind.Name()),
					Code:  api.ErrorAttachmentsUnsupported,
				})
			}
			for _, a := range req.Attachments {
				ref, err := up.Upload(ctx, f.remote.Repo, path.Base(a.Path), a.Data)
				if err != nil {
					return fmt.Errorf("uploading %s: %w", a.Path, err)
				}
				body = strings.ReplaceAll(body, "("+a.Path+")", "("+ref+")")
			}
		}
		pr, err := f.client.CreatePullRequest(ctx, f.remote.Repo, forge.NewPullRequest{
			Title: req.Title, Body: body, Head: head, Base: req.Base, Draft: req.Draft,
		})
		if err != nil {
			return err
		}
		s.pulls.reset()
		out := api.SelfPullRequest{SelfForge: f.describe()}
		if out.PullRequest, err = s.selfPRDetail(ctx, f, pr.Number); err != nil {
			// It was opened; say so rather than fail over the re-read.
			out.PullRequest = &api.PullRequestDetail{PullRequest: toAPIPullRequests([]forge.PullRequest{pr})[0], Body: body, CheckRuns: []api.PullCheck{}}
		}
		return writeJSON(w, http.StatusCreated, out)
	}
}

// uploader is a forge that takes files for a description, answering the URL
// the description should point at. GitLab has an API for it; GitHub's
// attachments are only reachable the way gh uploads them.
type uploader interface {
	Upload(ctx context.Context, repo forge.Repo, name string, data []byte) (string, error)
}

// selfPullRequestComments is GET /v1/self/pr/comments.
func (s *Server) selfPullRequestComments(instance string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		f, err := s.selfForgeOf(ctx, instance)
		if err != nil {
			return err
		}
		number, err := s.numberOf(ctx, r, f, 0)
		if err != nil {
			return err
		}
		if number == 0 {
			return fmt.Errorf("%s has no %s yet: name one, or open one with agentbox pr create", f.agent.Branch, f.remote.Kind.Noun())
		}
		comments, err := f.client.Comments(ctx, f.remote.Repo, number)
		if err != nil {
			return err
		}
		out := api.PullRequestComments{SelfForge: f.describe(), Number: number, Comments: []api.PullRequestComment{}}
		for _, c := range comments {
			out.Comments = append(out.Comments, api.PullRequestComment(c))
		}
		return writeJSON(w, http.StatusOK, out)
	}
}

// addSelfPullRequestComment is POST /v1/self/pr/comments.
func (s *Server) addSelfPullRequestComment(instance string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		var req api.AddPullRequestCommentRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		if strings.TrimSpace(req.Body) == "" {
			return errors.New("the comment is empty")
		}
		if _, steers := steerText(strings.TrimSpace(req.Body)); steers {
			return fmt.Errorf("a comment that begins with %s is how a person steers an agent from a pull request: begin yours with something else", api.PRSteerPrefix)
		}
		f, err := s.selfForgeOf(ctx, instance)
		if err != nil {
			return err
		}
		if err := f.mayWrite(); err != nil {
			return err
		}
		number, err := s.numberOf(ctx, r, f, req.Number)
		if err != nil {
			return err
		}
		if number == 0 {
			return fmt.Errorf("%s has no %s yet: name one, or open one with agentbox pr create", f.agent.Branch, f.remote.Kind.Noun())
		}
		c, err := f.client.AddComment(ctx, f.remote.Repo, number, req.Body)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusCreated, api.PullRequestComment(c))
	}
}
