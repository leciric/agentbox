package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/android"
	"agentbox/internal/api"
	"agentbox/internal/brief"
	"agentbox/internal/credentials"
	"agentbox/internal/github"
	"agentbox/internal/gitrepo"
	"agentbox/internal/hooks"
	"agentbox/internal/hostos"
	"agentbox/internal/image"
	"agentbox/internal/iossim"
	"agentbox/internal/notes"
	"agentbox/internal/pool"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
	"agentbox/internal/trace"
)

func (s *Server) version(w http.ResponseWriter, _ *http.Request) error {
	groups, _ := os.Getgroups()
	info := api.VersionInfo{Version: Version, Groups: groups, Server: s.serverInfo()}
	if !s.onServer() {
		// A server has no Incus to restart for, which false would ask.
		reachable := s.cfg.Incus.Reachable()
		info.Incus = &reachable
	}
	return writeJSON(w, http.StatusOK, info)
}

func (s *Server) shutdown(w http.ResponseWriter, _ *http.Request) error {
	_ = writeJSON(w, http.StatusOK, map[string]string{"status": "stopping"})
	go s.stop()
	return nil
}

// Projects

func (s *Server) projectInfo(ctx context.Context, p state.Project) api.Project {
	return s.projectInfoWith(p, s.projectShared(ctx, p.Name), true)
}

// projectInfoWith is projectInfo, optionally without the .env scan, which
// walks the whole tree: the projects list leaves it to the single-project GET.
func (s *Server) projectInfoWith(p state.Project, shared projectShared, envFiles bool) api.Project {
	info := s.projectSettingsWith(p, shared)
	info.Android, info.IOS = android.IsProject(p.Root), iossim.IsProject(p.Root)
	facts := s.repoFacts.read(p.Root)
	info.Branch, info.NoRemote, info.GitHubRepo = facts.branch, facts.noRemote, facts.github
	if envFiles {
		if repo, err := gitrepo.Open(p.Root); err == nil {
			if files, err := repo.EnvFiles(); err == nil && files != nil {
				info.EnvFiles = files
			}
		}
	}
	return info
}

// projectList is the projects list: each project's repository reads run
// concurrently (a bounded pool), and none scans for .env files.
func (s *Server) projectList(ctx context.Context) ([]api.Project, error) {
	projects, err := s.store.Projects(ctx)
	if err != nil {
		return nil, err
	}
	shared := s.projectShared(ctx, "")
	out := make([]api.Project, len(projects))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, p := range projects {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			out[i] = s.projectInfoWith(p, shared, false)
		}()
	}
	wg.Wait()
	return out, nil
}

// projectSettings is projectInfo without what it reads from the repository,
// which can take seconds on a large one shared from a Mac.
func (s *Server) projectSettings(ctx context.Context, p state.Project) api.Project {
	return s.projectSettingsWith(p, s.projectShared(ctx, p.Name))
}

// projectShared is what projectSettings reads besides the project itself, for
// every project of a list at once.
type projectShared struct {
	listings   map[string]state.ProjectListing
	prWatch    bool // the installation's, for a project that follows it
	maxRunning int  // likewise
}

// projectShared reads it for the project named, or for all of them.
func (s *Server) projectShared(ctx context.Context, name string) projectShared {
	var sh projectShared
	sh.listings, _ = s.store.ProjectListings(ctx, name)
	sh.prWatch = s.prWatchOn(ctx, state.Project{})
	sh.maxRunning, _ = s.store.MaxRunning(ctx)
	return sh
}

func (s *Server) projectSettingsWith(p state.Project, shared projectShared) api.Project {
	own := shared.listings[p.Name]
	info := api.Project{PRWatch: p.PRWatch, PRWatching: p.PRWatch == state.PRWatchOn || (p.PRWatch != state.PRWatchOff && shared.prWatch), Name: p.Name, DisplayName: p.DisplayName, Root: p.Root, EnvFiles: []string{},
		ClaudeAccount: p.ClaudeAccount, ClaudeAccounts: nonNil(p.ClaudeAccounts), AllowedAccounts: allowedAccounts(p.Allowed),
		AccountProfile: p.AccountProfile, AccountProfileName: p.AccountProfileName, AccountOverrides: nonNil(p.AccountOverrides), GitHubAccount: p.GitHubAccount, Autonomy: p.Autonomy,
		CodexAccount: p.CodexAccount, OpenCodeAccounts: accountMap(p.OpenCodeAccounts), CursorAccount: p.CursorAccount, GeminiAccount: p.GeminiAccount, CopilotAccount: p.CopilotAccount,
		AgentModel: p.AgentModel, AgentTool: p.AgentTool, AgentEffort: p.AgentEffort, AgentContextWindow: p.AgentContextWindow, AgentMode: p.AgentMode, BranchPrefix: p.BranchPrefix, CommitName: p.CommitName, CommitEmail: p.CommitEmail, FinishCheck: finishCheckOf(p), FinishCheckSet: p.FinishCheckSet, FinishNotices: p.FinishNotices,
		RolloverThreshold: p.RolloverThreshold, ContextBudget: p.ContextBudget,
		Consolidation: p.Consolidation, ConsolidationModel: p.ConsolidationModel,
		Section: p.Section, Position: p.Position, Nesting: p.Nesting, IOSForwardPorts: nonNilPorts(p.IOSForwardPorts), AgentPRs: p.AgentPRs, SyncBase: !p.BaseSyncOff, SettleHours: int(p.SettleAfter() / time.Hour), FullTestSuite: p.FullTestSuite, PickUpIssues: p.PickUpIssues, PullRequests: !p.PullsOff, ReviewFinishes: !p.FinishReviewOff, ReviewModel: p.ReviewModel, ReviewRounds: p.RoundsOfReview(), Placement: p.Placement, Places: s.apiProjectPlaces(p), CreatedAt: p.CreatedAt}
	info.PRSteering, info.IconVersion = own.PRSteering, own.IconVersion
	info.MaxRunning, info.MaxRunningNow = own.MaxRunning, cmp.Or(own.MaxRunning, shared.maxRunning)
	return info
}

func nonNilPorts(ports []int) []int {
	if ports == nil {
		return []int{}
	}
	return ports
}

// nonNil keeps an empty list a list in JSON, which the app's types promise.
func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) error {
	out, err := s.projectList(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) addProject(w http.ResponseWriter, r *http.Request) error {
	if s.onServer() {
		// The folder would be the server's, not the asker's.
		return s.errNoLocalFolders()
	}
	var req api.AddProjectRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	return s.addProjectFrom(w, r, req)
}

// addProjectFrom is addProject for a request already read: the Home chat's
// add_project ends here too, once it has cloned a URL (homeAddProject).
func (s *Server) addProjectFrom(w http.ResponseWriter, r *http.Request, req api.AddProjectRequest) error {
	if req.Create {
		return s.createProject(w, r, req)
	}
	p, err := s.addProjectRepo(r.Context(), req)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, s.projectInfo(r.Context(), p))
}

// addProjectRepo adds an existing repository as a project: addProjectFrom's
// work, for a caller with no request to answer, such as another machine's
// lead (peers.go).
func (s *Server) addProjectRepo(ctx context.Context, req api.AddProjectRequest) (state.Project, error) {
	fail := func(err error) (state.Project, error) { return state.Project{}, err }
	// What can refuse the project without reading the folder goes first, so
	// that Init, which writes to it, runs only once nothing else can say no.
	claudeAccount, githubAccount := strings.TrimSpace(req.ClaudeAccount), strings.TrimSpace(req.GitHubAccount)
	if err := s.checkClaudeAccount(claudeAccount); err != nil {
		return fail(err)
	}
	if err := s.checkGitHubAccount(githubAccount); err != nil {
		return fail(err)
	}
	tools, err := s.newProjectToolAccounts(req)
	if err != nil {
		return fail(err)
	}
	repo, err := gitrepo.Open(req.Path)
	if errors.Is(err, gitrepo.ErrNotARepo) {
		repo, err = s.initFolder(ctx, req, err)
	}
	if err != nil {
		return fail(err)
	}
	diskErr := checkProjectDisk(repo.Root, hostos.WSL())
	if diskErr != nil && !req.CopyToLinux {
		return fail(diskErr)
	}
	if !repo.HasCommits() {
		return fail(fmt.Errorf("%s has no commits yet: agents branch from a commit", repo.Root))
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = filepath.Base(repo.Root)
	}
	if diskErr != nil {
		// Checked before copying, so a name that's taken doesn't leave a copy behind.
		if err := s.projectNameFree(ctx, name); err != nil {
			return fail(err)
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return fail(err)
		}
		slug, err := s.store.ProjectSlug(ctx, name)
		if err != nil {
			return fail(err)
		}
		copied, err := gitrepo.Clone(repo, filepath.Join(home, "src", slug))
		if err != nil {
			return fail(fmt.Errorf("copying %s into WSL: %w", repo.Root, err))
		}
		repo = copied
	}
	return s.registerProject(ctx, state.Project{DisplayName: name, Root: repo.Root, ClaudeAccount: claudeAccount, GitHubAccount: githubAccount, CreatedAt: time.Now(),
		CodexAccount: tools.CodexAccount, OpenCodeAccounts: tools.OpenCodeAccounts, CursorAccount: tools.CursorAccount, GeminiAccount: tools.GeminiAccount, CopilotAccount: tools.CopilotAccount,
		AccountProfile: req.AccountProfile, AgentPRs: newProjectAgentPRs(req, repo.Root)})
}

// initFolder is addProjectRepo for a folder that isn't a git repository
// (notARepo, Open's answer). Without req.Init it refuses with what making it
// one would do and leave out, which the clients show before asking. With it,
// every check that could still refuse the project runs before git init does:
// a folder far too broad to be one project, a Windows drive that can't be
// copied, a name that's taken, a folder too big to read in one request.
func (s *Server) initFolder(ctx context.Context, req api.AddProjectRequest, notARepo error) (gitrepo.Repo, error) {
	abs, err := filepath.Abs(req.Path)
	if err != nil {
		return gitrepo.Repo{}, err
	}
	home, _ := os.UserHomeDir()
	if err := gitrepo.TooBroad(abs, home); err != nil {
		return gitrepo.Repo{}, err
	}
	diskErr := checkProjectDisk(abs, hostos.WSL())
	if diskErr != nil && !req.CopyToLinux {
		return gitrepo.Repo{}, diskErr
	}
	if err := s.projectNameFree(ctx, cmp.Or(strings.TrimSpace(req.Name), filepath.Base(abs))); err != nil {
		return gitrepo.Repo{}, err
	}
	skipped, err := gitrepo.Heavy(abs)
	if err != nil {
		return gitrepo.Repo{}, err
	}
	if !req.Init {
		// A plain folder is made a repository only when asked, since its first
		// commit takes in everything there; the refusal says what it would
		// leave out, so the asking can too.
		return gitrepo.Repo{}, skippingError{fmt.Errorf("%w: adding it runs git init there and commits what's in it as the initial commit, on %s", notARepo, gitrepo.InitialBranch), skipped}
	}
	repo, _, err := gitrepo.Create(abs, true)
	return repo, err
}

// newProjectAgentPRs is whether a project being added has its agents push
// their own branch and open their own pull request: on when the request
// doesn't say and the repository has a remote to push to, off when it has
// none, and whatever the request says when it says (still off with no remote,
// where nothing can be pushed).
func newProjectAgentPRs(req api.AddProjectRequest, root string) bool {
	if gitrepo.NoRemote(root) {
		return false
	}
	return req.AgentPRs == nil || *req.AgentPRs
}

// createProject is addProject for AddProjectRequest.Create: everything that
// can refuse the project is checked before the folder is touched, so a
// refusal leaves nothing behind, and a folder made here is taken away again
// if registering it fails.
func (s *Server) createProject(w http.ResponseWriter, r *http.Request, req api.AddProjectRequest) error {
	path := strings.TrimSpace(req.Path)
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		path = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%q isn't a full path: choose the new repository's folder from /", req.Path)
	}
	path = filepath.Clean(path)
	if hostos.WSL() && windowsDrive.MatchString(path) {
		return fmt.Errorf("%s is on a Windows drive, where git is slow from WSL: make the repository on WSL's own disk instead, like ~/src/%s", path, filepath.Base(path))
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = filepath.Base(path)
	}
	if err := s.projectNameFree(r.Context(), name); err != nil {
		return err
	}
	claudeAccount, githubAccount := strings.TrimSpace(req.ClaudeAccount), strings.TrimSpace(req.GitHubAccount)
	if err := s.checkClaudeAccount(claudeAccount); err != nil {
		return err
	}
	if err := s.checkGitHubAccount(githubAccount); err != nil {
		return err
	}
	tools, err := s.newProjectToolAccounts(req)
	if err != nil {
		return err
	}
	if req.CommitFiles {
		home, _ := os.UserHomeDir()
		if err := gitrepo.TooBroad(path, home); err != nil {
			return err
		}
	}
	repo, created, err := gitrepo.Create(path, req.CommitFiles)
	if errors.Is(err, gitrepo.ErrNotEmpty) {
		skipped, _ := gitrepo.Heavy(path)
		return skippingError{err, skipped}
	}
	if err != nil {
		return err
	}
	p, err := s.registerProject(r.Context(), state.Project{DisplayName: name, Root: repo.Root, ClaudeAccount: claudeAccount, GitHubAccount: githubAccount, CreatedAt: time.Now(),
		CodexAccount: tools.CodexAccount, OpenCodeAccounts: tools.OpenCodeAccounts, CursorAccount: tools.CursorAccount, GeminiAccount: tools.GeminiAccount, CopilotAccount: tools.CopilotAccount,
		AccountProfile: req.AccountProfile, AgentPRs: newProjectAgentPRs(req, repo.Root)})
	if err != nil {
		if created {
			_ = os.RemoveAll(repo.Root)
		}
		return err
	}
	return writeJSON(w, http.StatusCreated, s.projectInfo(r.Context(), p))
}

// skippingError is a refusal to make a repository of a folder that says what
// its initial commit would leave out, for Error.Skipped.
type skippingError struct {
	error
	skipped []gitrepo.Skipped
}

func (e skippingError) Unwrap() error { return e.error }

func toAPISkipped(skipped []gitrepo.Skipped) []api.SkippedPath {
	var out []api.SkippedPath
	for _, s := range skipped {
		out = append(out, api.SkippedPath{Path: s.Path, Bytes: s.Bytes, Reason: s.Reason})
	}
	return out
}

// projectNameFree refuses a new project's name that another project already
// answers to, before anything is copied, cloned or made for it.
func (s *Server) projectNameFree(ctx context.Context, name string) error {
	return s.store.ProjectNameFree(ctx, name, "")
}

// registerProject stores a project whose repository is ready, and answers
// what the store has for it.
func (s *Server) registerProject(ctx context.Context, p state.Project) (state.Project, error) {
	// A new project may only use the account it was given, or the machine's
	// default when it was given none, until the user allows more. The list is
	// written out rather than left empty, which still allows every account.
	if own, err := s.manager(nil).Creds.ClaudeAccountOf(p.ClaudeAccount); err != nil {
		return p, err
	} else if own != "" {
		p.ClaudeAccounts = []string{own}
	}
	if err := s.serverCheckProject(p.Root); err != nil {
		return p, err
	}
	if err := s.store.AddProject(ctx, p); err != nil {
		return p, err
	}
	s.countFeature(api.FeatureProjectAdd)
	s.setupStep(ctx, setupFirstProject)
	// Read it back, so the answer carries what the store filled in, the slug
	// made from its name among them.
	ref := p.Name
	if ref == "" {
		ref = p.DisplayName
	}
	stored, err := s.store.Project(ctx, ref)
	if err != nil {
		return p, err
	}
	p = stored
	// The project is added already: a cancelled request mustn't leave it on
	// no pool, and one that fails anyway takes it back out, so the name can
	// be used again.
	placed, err := s.serverPlaceProject(context.WithoutCancel(ctx), p)
	if err != nil {
		if rerr := s.store.RemoveProject(context.WithoutCancel(ctx), p.Name); rerr != nil {
			s.logf("taking back %s, which couldn't be placed on the pool: %v", p.Name, rerr)
		} else {
			s.forgetProjectReads(p.Name)
		}
		return p, err
	}
	p = placed
	// A new project's chat has a session to start in (the id the chats from
	// before sessions have, so it is known by the same paths), and its
	// socket, so the project can be talked to straight away. It costs a row
	// until it is written to, and can be deleted like any session.
	if err := s.store.AddLeadSessionID(ctx, p.Name, state.MigratedSession, "Chat", time.Now()); err != nil && !errors.Is(err, state.ErrExists) {
		s.logf("the first session of %s's chat: %v", p.Name, err)
	}
	if err := s.serveLeadAPI(p.Name); err != nil {
		s.logf("lead API socket for %s: %v", p.Name, err)
	}
	s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name})
	return p, nil
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, s.projectInfo(r.Context(), p))
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	var req api.UpdateProjectRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	// The chat's brief states these settings, and its Claude Code account is
	// the project's, so the chat is reconfigured when one of them changes
	// rather than at whatever later moment it next starts. Failing to do that
	// doesn't undo the setting, which is stored: the brief is written, and the
	// account resolved, again from the store on the chat's next turn
	// (repairLead), so this is a delay worth logging, not a failed request.
	rewriteBrief := func() {
		if err := s.manager(nil).ReconfigureLead(r.Context(), p.Name); err != nil {
			s.logf("reconfiguring the %s chat: %v", p.Name, err)
		}
	}
	// Renaming changes only what the project is called: its slug, and with
	// it every container, folder, branch and socket, stays as it is.
	if req.DisplayName != nil {
		display := strings.TrimSpace(*req.DisplayName)
		if err := s.store.SetProjectDisplayName(r.Context(), p.Name, display); err != nil {
			return err
		}
		p.DisplayName = display
		rewriteBrief()
		s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name})
	}
	if req.Autonomy != nil {
		autonomy := strings.TrimSpace(*req.Autonomy)
		if err := s.store.SetProjectAutonomy(r.Context(), p.Name, autonomy); err != nil {
			return err
		}
		p.Autonomy = autonomy
		rewriteBrief()
	}
	if req.AgentTool != nil || req.AgentEffort != nil || req.AgentContextWindow != nil || req.AgentMode != nil {
		// The tool and its defaults are set together, the model with them:
		// they belong to the tool, and the store clears what a new tool
		// leaves unsaid.
		trim := func(v *string) *string {
			if v == nil {
				return nil
			}
			t := strings.TrimSpace(*v)
			return &t
		}
		if err := s.store.SetProjectAgentDefaults(r.Context(), p.Name, state.ProjectAgentDefaults{
			Tool: trim(req.AgentTool), Model: trim(req.AgentModel), Effort: trim(req.AgentEffort),
			ContextWindow: trim(req.AgentContextWindow), Mode: trim(req.AgentMode),
		}); err != nil {
			return err
		}
		updated, err := s.store.Project(r.Context(), p.Name)
		if err != nil {
			return err
		}
		p.AgentModel, p.AgentTool, p.AgentEffort, p.AgentContextWindow, p.AgentMode = updated.AgentModel, updated.AgentTool, updated.AgentEffort, updated.AgentContextWindow, updated.AgentMode
		rewriteBrief()
		s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name})
	} else if req.AgentModel != nil {
		model := strings.TrimSpace(*req.AgentModel)
		if err := s.store.SetProjectAgentModel(r.Context(), p.Name, model); err != nil {
			return err
		}
		p.AgentModel = model
		rewriteBrief()
		s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name})
	}
	if req.BranchPrefix != nil {
		// Not trimmed: a prefix is a literal part of a branch name, and one
		// with a space in it is refused rather than quietly changed.
		prefix := *req.BranchPrefix
		if err := gitrepo.CheckBranchPrefix(prefix); err != nil {
			return err
		}
		if repo, err := gitrepo.Open(p.Root); err == nil {
			if branch := repo.BranchInTheWay(prefix); branch != "" {
				return fmt.Errorf("%s already has a branch %s, so no branch can start with %s", p.DisplayName, branch, prefix)
			}
		}
		if err := s.store.SetProjectBranchPrefix(r.Context(), p.Name, prefix); err != nil {
			return err
		}
		p.BranchPrefix = prefix
		s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name})
	}
	if req.CommitName != nil || req.CommitEmail != nil {
		name, email := p.CommitName, p.CommitEmail
		if req.CommitName != nil {
			name = strings.TrimSpace(*req.CommitName)
		}
		if req.CommitEmail != nil {
			email = strings.TrimSpace(*req.CommitEmail)
		}
		if err := agent.CheckCommitIdentity(name, email); err != nil {
			return err
		}
		if err := s.store.SetProjectCommitIdentity(r.Context(), p.Name, name, email); err != nil {
			return err
		}
		p.CommitName, p.CommitEmail = name, email
		// The chat's git config is written as it starts; running agents
		// get theirs as they next start, like a changed GitHub account.
		if err := s.manager(nil).ReconfigureLead(r.Context(), p.Name); err != nil {
			s.logf("reconfiguring the %s chat: %v", p.Name, err)
		}
		s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name})
	}
	if req.FinishCheck != nil || req.FinishCheckDefault != nil {
		command, set, err := finishCheckRequest(req)
		if err != nil {
			return err
		}
		if err := s.store.SetProjectFinishCheck(r.Context(), p.Name, command, set); err != nil {
			return err
		}
		p.FinishCheck, p.FinishCheckSet = command, set
		s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name})
	}
	if list, ok := req.AllowedAccounts["claude"]; ok {
		// Claude Code's list goes with its account, as ClaudeAccounts.
		if req.ClaudeAccounts == nil {
			req.ClaudeAccounts = &list
		}
		delete(req.AllowedAccounts, "claude")
	}
	if req.ClaudeAccount != nil || req.ClaudeAccounts != nil {
		account, allowed := p.ClaudeAccount, p.ClaudeAccounts
		mgr := s.manager(nil)
		// Resolved before the store changes under it: what the project's
		// agents are actually on now, so moving them means moving them off
		// this, not off whatever the field literally says (it may be "").
		var oldResolved string
		moveAgents := req.ClaudeAccount != nil && req.MoveClaudeAgents
		if moveAgents {
			oldResolved, _ = mgr.ClaudeAccountFor(p, "")
		}
		if req.ClaudeAccount != nil {
			account = strings.TrimSpace(*req.ClaudeAccount)
			if err := s.checkClaudeAccount(account); err != nil {
				return err
			}
		}
		if req.ClaudeAccounts != nil {
			allowed = *req.ClaudeAccounts
			for _, name := range allowed {
				if err := s.checkClaudeAccount(strings.TrimSpace(name)); err != nil {
					return err
				}
			}
		}
		if err := s.store.SetProjectClaudeAccounts(r.Context(), p.Name, account, allowed); err != nil {
			return err
		}
		if stored, err := s.store.Project(r.Context(), p.Name); err == nil {
			p = stored
		}
		// The lead's brief names the accounts it may spread agents across, and
		// the lead itself runs on the account the project resolves to, so
		// both follow either change (ReconfigureLead). Its session, and those
		// of the agents moved with it, restart on the new token
		// (followClaudeAccounts).
		rewriteBrief()
		s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name})
		if moveAgents {
			if newResolved, err := mgr.ClaudeAccountFor(p, ""); err == nil {
				if err := mgr.MoveAgentsClaudeAccount(r.Context(), p.Name, oldResolved, newResolved); err != nil {
					s.logf("moving %s's agents to the %s Claude Code account: %v", p.Name, newResolved, err)
				}
			}
		}
		s.followClaudeAccounts(r.Context(), p.Name)
	}
	if req.GitHubAccount != nil {
		account := strings.TrimSpace(*req.GitHubAccount)
		if err := s.checkGitHubAccount(account); err != nil {
			return err
		}
		mgr := s.manager(nil)
		var oldResolved string
		if req.MoveGitHubAgents {
			oldResolved, _ = mgr.GitHubAccountFor(p, "")
		}
		if err := s.store.SetProjectGitHubAccount(r.Context(), p.Name, account); err != nil {
			return err
		}
		p.GitHubAccount = account
		// Pull requests are read with this account, so what was read with the
		// other one says nothing about this one: a 404 there can be a list
		// here. Dropped the same way as when an account is saved or removed.
		s.forgetForgeReads()
		// The chat uses the project's account too, and its git config says
		// whether it has one. Its session keeps the token it started with.
		rewriteBrief()
		s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name})
		if req.MoveGitHubAgents {
			if newResolved, err := mgr.GitHubAccountFor(p, ""); err == nil {
				if err := mgr.MoveAgentsGitHubAccount(r.Context(), p.Name, oldResolved, newResolved); err != nil {
					s.logf("moving %s's agents to the %s GitHub account: %v", p.Name, newResolved, err)
				}
			}
		}
	}
	if err := s.updateProjectToolAccounts(r.Context(), &p, req); err != nil {
		return err
	}
	if err := s.updateProjectAccountProfile(r.Context(), &p, req); err != nil {
		return err
	}
	if req.FinishNotices != nil {
		notices := strings.TrimSpace(*req.FinishNotices)
		if err := s.store.SetProjectFinishNotices(r.Context(), p.Name, notices); err != nil {
			return err
		}
		p.FinishNotices = notices
	}
	if req.RolloverThreshold != nil {
		if err := s.store.SetProjectRolloverThreshold(r.Context(), p.Name, *req.RolloverThreshold); err != nil {
			return err
		}
		p.RolloverThreshold = *req.RolloverThreshold
	}
	if req.ContextBudget != nil {
		if err := s.store.SetProjectContextBudget(r.Context(), p.Name, *req.ContextBudget); err != nil {
			return err
		}
		p.ContextBudget = *req.ContextBudget
		// Every brief carries a context built to this budget, so a new one
		// reaches the agents that already exist rather than only the next one
		// made — the same path a notes change takes.
		if err := s.manager(nil).RewriteBriefs(r.Context(), p.Name); err != nil {
			s.logf("rewriting %s's briefs after a context budget change: %v", p.Name, err)
		}
	}
	if req.Consolidation != nil {
		if err := s.store.SetProjectConsolidation(r.Context(), p.Name, *req.Consolidation); err != nil {
			return err
		}
		p.Consolidation = *req.Consolidation
	}
	if req.ConsolidationModel != nil {
		model := strings.TrimSpace(*req.ConsolidationModel)
		if err := s.store.SetProjectConsolidationModel(r.Context(), p.Name, model); err != nil {
			return err
		}
		p.ConsolidationModel = model
	}
	if req.Nesting != nil {
		if *req.Nesting && s.onServer() {
			return s.notOnServer(api.ServerFeatureNesting, "Nesting", "")
		}
		if *req.Nesting {
			components, err := s.imageComponents(r.Context())
			if err != nil {
				return err
			}
			if !components.Incus {
				return fmt.Errorf("the base image has no Incus: build it with agentbox image build --incus before turning nesting on")
			}
		}
		if err := s.store.SetProjectNesting(r.Context(), p.Name, *req.Nesting); err != nil {
			return err
		}
		p.Nesting = *req.Nesting
	}
	if req.IOSForwardPorts != nil {
		ports := slices.Clone(*req.IOSForwardPorts)
		slices.Sort(ports)
		ports = slices.Compact(ports)
		for _, port := range ports {
			if port < 1024 || port > 65535 {
				return fmt.Errorf("%d isn't a port the Mac can forward: use 1024 to 65535", port)
			}
		}
		if err := s.setIOSPorts(r.Context(), p.Name, func([]int) []int { return ports }); err != nil {
			return err
		}
		p.IOSForwardPorts = ports
	}
	if req.AgentPRs != nil {
		if err := s.store.SetProjectAgentPRs(r.Context(), p.Name, *req.AgentPRs); err != nil {
			return err
		}
		p.AgentPRs = *req.AgentPRs
		// Both sides of it are in briefs: the agents' Git section and the
		// lead's, which stops pushing for them. Rewritten now so an agent
		// started from here on, and the lead's next turn, read the new one.
		if err := s.manager(nil).RewriteBriefs(r.Context(), p.Name); err != nil {
			s.logf("rewriting %s's briefs after an agent PRs change: %v", p.Name, err)
		}
	}
	if req.PRWatch != nil {
		watch := strings.TrimSpace(*req.PRWatch)
		if err := s.store.SetProjectPRWatch(r.Context(), p.Name, watch); err != nil {
			return err
		}
		p.PRWatch = watch
		s.prWatch.poke(p.Name)
		rewriteBrief()
	}
	if req.PickUpIssues != nil {
		if err := s.store.SetProjectPickUpIssues(r.Context(), p.Name, *req.PickUpIssues); err != nil {
			return err
		}
		p.PickUpIssues = *req.PickUpIssues
		// Turned on, the issues already waiting are picked up now rather than
		// at the next pass.
		if p.PickUpIssues {
			s.issuePickup.poke()
		}
	}
	if req.FullTestSuite != nil {
		if err := s.store.SetProjectFullTestSuite(r.Context(), p.Name, *req.FullTestSuite); err != nil {
			return err
		}
		p.FullTestSuite = *req.FullTestSuite
		// The agents' briefs say whether they may run one.
		if err := s.manager(nil).RewriteBriefs(r.Context(), p.Name); err != nil {
			s.logf("rewriting %s's briefs after a full test suite change: %v", p.Name, err)
		}
	}
	if req.MaxRunning != nil {
		if err := s.store.SetProjectMaxRunning(r.Context(), p.Name, *req.MaxRunning); err != nil {
			return err
		}
		// More room starts what waits for it now.
		s.kickQueue()
	}
	if req.SyncBase != nil {
		if err := s.store.SetProjectBaseSync(r.Context(), p.Name, *req.SyncBase); err != nil {
			return err
		}
		p.BaseSyncOff = !*req.SyncBase
		if *req.SyncBase {
			go s.syncBase(s.background(), p)
		}
	}
	if req.SettleHours != nil {
		if err := s.store.SetProjectSettleHours(r.Context(), p.Name, *req.SettleHours); err != nil {
			return err
		}
		p.SettleHours = max(*req.SettleHours, -1)
		if p.SettleHours == 0 {
			p.SettleHours = -1
		}
	}
	if req.PullRequests != nil {
		if err := s.store.SetProjectPulls(r.Context(), p.Name, *req.PullRequests); err != nil {
			return err
		}
		p.PullsOff = !*req.PullRequests
	}
	if req.ReviewFinishes != nil {
		if err := s.store.SetProjectFinishReview(r.Context(), p.Name, *req.ReviewFinishes); err != nil {
			return err
		}
		p.FinishReviewOff = !*req.ReviewFinishes
		// The lead's brief says what "Reviewed: …" in a finish means.
		rewriteBrief()
	}
	if req.ReviewModel != nil || req.ReviewRounds != nil {
		model, stored := p.ReviewModel, p.ReviewRounds
		if req.ReviewModel != nil {
			model = strings.TrimSpace(*req.ReviewModel)
			if !reviewModelRE.MatchString(model) {
				return fmt.Errorf("%q isn't a model's name: a word such as sonnet or opus, or empty for the default", model)
			}
		}
		if req.ReviewRounds != nil {
			rounds := *req.ReviewRounds
			if rounds < -1 || rounds > state.MaxReviewRounds {
				return fmt.Errorf("a review sends work back 0 to %d times (or -1 for the default, %d), not %d", state.MaxReviewRounds, state.DefaultReviewRounds, rounds)
			}
			// Stored with zero as the default (state.Project.ReviewRounds).
			switch rounds {
			case -1:
				stored = 0
			case 0:
				stored = -1
			default:
				stored = rounds
			}
		}
		if err := s.store.SetProjectReviewer(r.Context(), p.Name, model, stored); err != nil {
			return err
		}
		p.ReviewModel, p.ReviewRounds = model, stored
	}
	if req.Placement != nil {
		placement, err := s.checkPlacement(r.Context(), p, *req.Placement)
		if err != nil {
			return err
		}
		if err := s.store.SetProjectPlacement(r.Context(), p.Name, placement); err != nil {
			return err
		}
		if p, err = s.store.Project(r.Context(), p.Name); err != nil {
			return err
		}
		s.profilesChanged()
	}
	if req.Places != nil {
		if err := s.updateProjectPlaces(r.Context(), &p, *req.Places); err != nil {
			return err
		}
	}
	return writeJSON(w, http.StatusOK, s.projectInfo(r.Context(), p))
}

// checkClaudeAccount and checkGitHubAccount reject an account name that no new
// agent could use anyway, whether the project is being added or changed. An
// empty name is the machine's default account, which is always allowed.
// followClaudeAccounts restarts the chats of a project's lead and agents that
// run on another Claude Code account than their rows now name, each resuming
// its conversation on the new token (chat.Manager.AccountChanged): the token
// is read only as a chat's adapter starts.
func (s *Server) followClaudeAccounts(ctx context.Context, project string) {
	agents, err := s.store.Agents(ctx, project)
	if err != nil {
		s.logf("moving %s's chats to their Claude Code accounts: %v", project, err)
		return
	}
	for _, a := range agents {
		s.accountChanged(a)
	}
}

func (s *Server) checkClaudeAccount(account string) error {
	if account == "" {
		return nil
	}
	ok, err := s.manager(nil).Creds.HasClaudeAccount(account)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no Claude Code account named %q: add it with agentbox auth claude --account %s", account, account)
	}
	return nil
}

func (s *Server) checkGitHubAccount(account string) error {
	if account == "" {
		return nil
	}
	ok, err := s.manager(nil).Creds.HasGitHubAccount(account)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no GitHub account named %q: add it with agentbox auth github --account %s", account, account)
	}
	return nil
}

func (s *Server) removeProject(w http.ResponseWriter, r *http.Request) error {
	// The project's chat goes with it; only its agents block removal.
	project := r.PathValue("project")
	if leads, err := s.manager(nil).SessionLeads(r.Context(), project); err == nil {
		for _, lead := range leads {
			s.chat.Stop(lead.Ref(), "the project was removed")
			s.chat.Forget(lead.Ref())
		}
	}
	if err := s.manager(s.cfg.Log).DestroyLead(r.Context(), project); err != nil {
		return err
	}
	defer s.stopLeadAPI(project)
	name := r.PathValue("project")
	// Synced with other computers, it isn't taken on again here.
	s.syncDecline(r.Context(), name)
	// The projects it shares secrets with lose them with it.
	peers, err := s.sharedWith(r.Context(), name, "")
	if err != nil {
		return err
	}
	if err := s.store.RemoveProject(r.Context(), name); err != nil {
		return err
	}
	s.forgetProjectReads(name)
	s.meter.ForgetProject(name)
	if err := s.deliverTo(r.Context(), peers); err != nil {
		s.logf("taking the secrets %s shared from the agents that had them: %v", name, err)
	}
	s.events.publish(api.EventProject, api.ProjectChange{Name: name, Removed: true})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) brief(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	repo, err := gitrepo.Open(p.Root)
	if err != nil {
		return err
	}
	included, err := repo.Included()
	if err != nil {
		return err
	}
	name := r.URL.Query().Get("agent")
	if name == "" {
		name = "agent-01"
	}
	// The names of the secrets such an agent would have: the project's, plus
	// anything set for this very name if the agent exists.
	delivered, err := s.secrets().DeliveredForAgent(r.Context(), p.Name, name)
	if err != nil {
		return err
	}
	// The preview is the whole brief, project notes and all: what the app
	// shows is what an agent made now would read.
	projectNotes, err := notes.Read(s.cfg.Paths.ProjectNotes(p.Name))
	if err != nil {
		return err
	}
	instructions, _, err := s.store.GlobalInstructions(r.Context())
	if err != nil {
		return err
	}
	// ...including the memory section, built for the agent named if it exists
	// and for the project's own current task if it doesn't, which is what an
	// agent made now would be given (D75).
	// An agent that exists keeps the branch it was made on, whatever the
	// project's prefix has become since.
	a, err := s.store.Agent(r.Context(), p.Name, name)
	if err != nil {
		a = state.Agent{Project: p.Name, Name: name, Branch: p.BranchPrefix + name}
	}
	knowledge, err := s.manager(nil).ProjectKnowledge(r.Context(), a)
	if err != nil {
		s.logf("building %s's memory section for a brief preview: %v", p.Name, err)
	}
	compactWindow, err := s.store.ClaudeCompactWindow(r.Context())
	if err != nil {
		return err
	}
	text, err := brief.Render(brief.Data{
		Project:      p.Name,
		ProjectName:  p.DisplayName,
		Agent:        name,
		Worktree:     s.manager(nil).WorktreeFor(p, name),
		Branch:       a.Branch,
		BaseRef:      repo.CurrentBranch(),
		EnvFiles:     agent.BriefFiles(included.Paths()),
		Secrets:      agent.BriefSecrets(delivered),
		Android:      android.IsProject(p.Root),
		VM:           hostos.InVM(),
		Host:         hostos.Name(),
		Instructions: instructions,
		Notes:        projectNotes,
		Nesting:      p.Nesting,
		AgentPRs:     p.AgentPRs,
		NoRemote:     gitrepo.NoRemote(p.Root),
		FullSuite:    p.FullTestSuite && s.blockFullSuite(r.Context()),
		// An agent not made yet gets the default tool, Claude Code.
		DesktopSubagent: a.AI == "" || a.AI == "claude",

		Knowledge:     knowledge,
		CompactWindow: compactWindow,
	})
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	_, _ = io.WriteString(w, text)
	return nil
}

// getNotes returns a project's notes: what every agent of it is told, over and
// above the brief AgentBox writes itself. They are one markdown file per
// project, so they read and diff by hand.
func (s *Server) getNotes(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	if _, err := s.store.Project(r.Context(), project); err != nil {
		return err
	}
	out, err := s.projectNotes(project)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// setNotes replaces them, from the app or the command line.
func (s *Server) setNotes(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	if _, err := s.store.Project(r.Context(), project); err != nil {
		return err
	}
	if err := s.syncReadOnly(r.Context(), project, "notes"); err != nil {
		return err
	}
	var req api.NotesRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if err := notes.Write(s.cfg.Paths.ProjectNotes(project), req.Text); err != nil {
		return err
	}
	out, err := s.notesChanged(r, project, "set")
	if err != nil {
		return err
	}
	s.countFeature(api.FeatureNotesSave)
	return writeJSON(w, http.StatusOK, out)
}

// appendNote adds one dated entry under the lead's own heading. It is how a
// project's chat writes down what it learned, and it only ever adds. Changing
// an entry that is already there is editNote and removeNote below, which the
// chat uses when it is asked to in the conversation ([D82](decisions.md#d82)).
func (s *Server) appendNote(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	if _, err := s.store.Project(r.Context(), project); err != nil {
		return err
	}
	var req api.NotesRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if strings.TrimSpace(req.Text) == "" {
		return errors.New("a note needs some text")
	}
	if _, err := notes.AppendToFile(s.cfg.Paths.ProjectNotes(project), req.Text, time.Now()); err != nil {
		return err
	}
	out, err := s.notesChanged(r, project, "append")
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// editNote changes what one entry says, and removeNote takes one out. Both are
// the lead carrying out an instruction from the conversation, so both name the
// entry by quoting it rather than by an id the file doesn't have, and both
// refuse a quote that doesn't pick out exactly one entry
// ([D82](decisions.md#d82)).
func (s *Server) editNote(w http.ResponseWriter, r *http.Request) error {
	return s.changeNote(w, r, func(path string, req api.EditNoteRequest) (string, notes.Change, error) {
		if strings.TrimSpace(req.Text) == "" {
			return "", notes.Change{}, errors.New("an edited note needs some text: removing one is its own route")
		}
		return notes.EditInFile(path, req.Match, req.Text)
	}, "edit")
}

func (s *Server) removeNote(w http.ResponseWriter, r *http.Request) error {
	return s.changeNote(w, r, func(path string, req api.EditNoteRequest) (string, notes.Change, error) {
		return notes.RemoveFromFile(path, req.Match)
	}, "remove")
}

func (s *Server) changeNote(w http.ResponseWriter, r *http.Request,
	apply func(string, api.EditNoteRequest) (string, notes.Change, error), how string) error {
	project := r.PathValue("project")
	if _, err := s.store.Project(r.Context(), project); err != nil {
		return err
	}
	var req api.EditNoteRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if strings.TrimSpace(req.Match) == "" {
		return errors.New("name the note to change by quoting it")
	}
	// A quote that matches nothing, or more than one entry, comes back as an
	// error and leaves the file alone: nothing below runs, so no brief is
	// rewritten for a change that didn't happen.
	_, change, err := apply(s.cfg.Paths.ProjectNotes(project), req)
	if err != nil {
		return err
	}
	out, err := s.notesChanged(r, project, how)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, api.NoteChange{
		Notes: out, Was: change.Was, Now: change.Now,
		Section: change.Section, FromLead: change.FromLead,
	})
}

// notesChanged rewrites the brief of every agent of the project that has one,
// so notes saved now reach the agents that already exist, and returns the
// notes as they stand. Every way the notes change goes through here — the
// user's own replacement, and the lead appending, editing and removing — so
// no agent is left carrying a note that has moved on.
func (s *Server) notesChanged(r *http.Request, project, how string) (api.Notes, error) {
	if err := s.manager(s.cfg.Log).RewriteBriefs(r.Context(), project); err != nil {
		// The notes are saved, and every agent made from here on has them. An
		// agent whose machine wouldn't take the file is worth a line in the
		// log, not a failed save.
		s.logf("rewriting %s's briefs after a notes change: %v", project, err)
	}
	s.events.publish(api.EventProject, api.ProjectChange{Name: project})
	out, err := s.projectNotes(project)
	if err != nil {
		return api.Notes{}, err
	}
	s.captureEvent(r.Context(), project, "", "notes_changed", map[string]any{
		"how":     how,
		"length":  len([]rune(out.Text)),
		"preview": truncateRunes(out.Text, 500),
	}, "")
	return out, nil
}

func (s *Server) projectNotes(project string) (api.Notes, error) {
	path := s.cfg.Paths.ProjectNotes(project)
	text, err := notes.Read(path)
	if err != nil {
		return api.Notes{}, err
	}
	out := api.Notes{Text: text}
	if info, err := os.Stat(path); err == nil {
		out.UpdatedAt = info.ModTime()
	}
	return out, nil
}

func (s *Server) getBase(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	if _, err := s.store.Project(r.Context(), project); err != nil {
		return err
	}
	m := s.manager(nil)
	base, ok, err := m.ProjectBase(r.Context(), project)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("project %s has no saved base: %w", project, state.ErrNotFound)
	}
	out := apiBase(base)
	// How far it is behind the image is worth showing but not worth failing
	// over: a machine whose base image is being rebuilt has none to compare
	// with for a while.
	if behind, err := m.BaseBehind(r.Context(), base); err == nil && behind.Any() {
		out.Behind = apiBaseBehind(behind)
	}
	// What the last save replaced, when it kept one: the app offers going back
	// to it, and says so beside the base that replaced it.
	if previous, ok, err := m.PreviousBase(r.Context(), project); err != nil {
		return err
	} else if ok {
		was := apiBase(previous)
		out.Previous = &was
	}
	return writeJSON(w, http.StatusOK, out)
}

func apiBase(base agent.Base) api.Base {
	return api.Base{Snapshot: base.SnapshotRef(), SavedFrom: base.SavedFrom, SavedAt: base.SavedAt,
		Image: base.Built.Version, Tools: base.Built.ToolsVersion}
}

func apiBaseBehind(b image.Behind) *api.BaseBehind {
	out := &api.BaseBehind{Components: b.Components, ToolsUnknown: b.ToolsUnknown}
	if b.Image {
		out.ImageFrom, out.ImageTo = b.From, image.Version
		for _, c := range b.Changes {
			out.Changes = append(out.Changes, api.BaseImageChange{Version: c.Version, What: c.What})
		}
	}
	if !b.ToolsUnknown {
		for _, c := range b.ToolChanges() {
			out.Tools = append(out.Tools, api.BaseToolChange{Name: c.Name, From: c.From, To: c.To})
		}
	}
	return out
}

func (s *Server) saveBase(w http.ResponseWriter, r *http.Request) error {
	var req api.SaveBaseRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	a, err := s.store.Agent(r.Context(), r.PathValue("project"), req.Agent)
	if err != nil {
		return err
	}
	if err := s.diskRefusal("saving a base"); err != nil {
		return err
	}
	return s.startJob(w, "base-save", a.Ref(), func(ctx context.Context, log io.Writer) (any, error) {
		base, err := s.manager(log).SaveBase(ctx, a)
		if err != nil {
			return nil, err
		}
		return apiBase(base), nil
	})
}

// removeBase drops the project's base, so new agents start from the plain
// image again. ?previous=1 drops only what the last save kept, which gives its
// disk back and leaves the base the project is on.
func (s *Server) removeBase(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	m := s.manager(nil)
	remove := m.RemoveBase
	if r.URL.Query().Get("previous") != "" {
		remove = m.RemovePreviousBase
	}
	if err := remove(r.Context(), project); err != nil {
		if strings.Contains(err.Error(), "no saved base") || strings.Contains(err.Error(), "no previous base") {
			return fmt.Errorf("%w: %w", err, state.ErrNotFound)
		}
		return err
	}
	s.trim.Kick()
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// revertBase puts back the base the last save replaced. It is two renames and
// a delete rather than a copy, so it answers in the request rather than as a
// job.
func (s *Server) revertBase(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	if _, err := s.store.Project(r.Context(), project); err != nil {
		return err
	}
	base, err := s.manager(nil).RevertBase(r.Context(), project)
	if err != nil {
		if strings.Contains(err.Error(), "no previous base") {
			return fmt.Errorf("%w: %w", err, state.ErrNotFound)
		}
		return err
	}
	s.events.publish(api.EventProject, api.ProjectChange{Name: project})
	return writeJSON(w, http.StatusOK, apiBase(base))
}

// Agents

// toAPIPoolQueue is where a pool agent's machine is in its pool's queue, for
// the API; nil while it isn't queued.
func toAPIPoolQueue(q *pool.Queue) *api.PoolQueue {
	if q == nil {
		return nil
	}
	return &api.PoolQueue{Position: q.Position, Waiting: q.Waiting}
}

// toAPIPoolRunner is the runner pod a pool agent's machine runs in, for the
// API; nil while none took it.
func toAPIPoolRunner(r *pool.Runner) *api.PoolRunner {
	if r == nil {
		return nil
	}
	return &api.PoolRunner{Pod: r.Pod, Node: r.Node}
}

func toAPIAgent(st agent.Status) api.Agent {
	a := st.Agent
	return api.Agent{
		Ref:        a.Ref(),
		Project:    a.Project,
		Name:       a.Name,
		Title:      a.Title,
		Instance:   a.Instance,
		AI:         a.AI,
		Autonomous: a.Autonomous,
		Branch:     a.Branch,
		BaseRef:    a.BaseRef,
		BaseCommit: a.BaseCommit,
		Worktree:   a.Worktree,
		Source:     a.Source,
		Placement:  a.Placement,
		PoolQueue:  toAPIPoolQueue(st.PoolQueue),
		PoolRunner: toAPIPoolRunner(st.PoolRunner),

		Unreachable: st.Unreachable,

		LeadSession:      a.Session(),
		ClaudeAccount:    a.ClaudeAccount,
		CodexAccount:     a.CodexAccount,
		OpenCodeAccounts: accountMap(a.OpenCodeAccounts),
		CursorAccount:    a.CursorAccount,
		GeminiAccount:    a.GeminiAccount,
		CopilotAccount:   a.CopilotAccount,
		GitHubAccount:    a.GitHubAccount,
		Interface:        a.Interface,
		Hold:             a.Hold,
		Untrusted:        a.Untrusted,

		State:     st.State,
		IP:        st.IP,
		CreatedAt: a.CreatedAt,
	}
}

// describe returns an agent with its live state.
func (s *Server) describe(ctx context.Context, a state.Agent) (api.Agent, error) {
	statuses, err := s.manager(nil).List(ctx, a.Project)
	if err != nil {
		return api.Agent{}, err
	}
	for _, st := range statuses {
		if st.Name == a.Name {
			return s.agentInfo(st), nil
		}
	}
	return api.Agent{}, fmt.Errorf("agent %s: %w", a.Ref(), state.ErrNotFound)
}

// agentFromPath finds the agent a route is about. A project's lead is refused
// here, once, for every route that assumes a machine: its terminal, browser,
// Android, media, snapshots, diff and lifecycle. The lead has none of those.
func (s *Server) agentFromPath(r *http.Request) (state.Agent, error) {
	a, err := s.store.Agent(r.Context(), r.PathValue("project"), r.PathValue("agent"))
	if err != nil {
		return state.Agent{}, err
	}
	if a.IsLead() {
		return state.Agent{}, fmt.Errorf("%s is the project's chat, which has no machine: use /v1/projects/%s/chat", a.Ref(), a.Project)
	}
	return a, nil
}

// agentReady serves a new agent's in-agent API and describes it.
func (s *Server) agentReady(ctx context.Context, a state.Agent) (api.Agent, error) {
	if err := s.serveAgentAPI(a.Instance); err != nil {
		return api.Agent{}, err
	}
	s.refreshAgents(ctx)
	return s.describe(ctx, a)
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) error {
	statuses, err := s.manager(nil).List(r.Context(), r.URL.Query().Get("project"))
	if err != nil {
		return err
	}
	out := make([]api.Agent, 0, len(statuses))
	for _, st := range statuses {
		if st.IsLead() {
			continue // the project's chat, shown as the project, not as an agent
		}
		out = append(out, s.agentInfo(st))
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) getAgent(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	info, err := s.describe(r.Context(), a)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, info)
}

func (s *Server) updateAgent(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	var req api.UpdateAgentRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if req.Title != nil {
		title, err := agent.CleanTitle(*req.Title)
		if err != nil {
			return err
		}
		if err := s.store.SetAgentTitle(r.Context(), a.Project, a.Name, title); err != nil {
			return err
		}
	}
	if req.ClaudeAccount != nil {
		moved, err := s.manager(nil).SetClaudeAccount(r.Context(), a, strings.TrimSpace(*req.ClaudeAccount))
		if err != nil {
			return err
		}
		s.accountChanged(moved)
	}
	if req.GitHubAccount != nil {
		if _, err := s.manager(nil).SetGitHubAccount(r.Context(), a, strings.TrimSpace(*req.GitHubAccount)); err != nil {
			return err
		}
	}
	if req.Interface != nil {
		updated, err := s.manager(nil).SetInterface(r.Context(), a, strings.TrimSpace(*req.Interface))
		if err != nil {
			return err
		}
		if updated.Interface == state.InterfaceCLI {
			s.chat.Stop(a.Ref(), "you switched to the command line")
			s.meter.Forget(a.ID) // not measured there (resourcetime.go)
		}
	}
	info, err := s.describe(r.Context(), a)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, info)
}

func (s *Server) createAgent(w http.ResponseWriter, r *http.Request) error {
	var req api.CreateAgentRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if strings.TrimSpace(req.Machine) != "" {
		return s.createAgentOnMachine(w, r, req) // connectlead.go
	}
	return s.createAgentFrom(w, r, req, false)
}

// createAgentFrom starts the job that makes an agent. When the request carries
// a task, the agent is given it as its first message once it is ready, which is
// how a project's chat hands work over.
// byLead says the project's chat asked for the agent, so it is waiting to hear
// how its task went (D87).
func (s *Server) createAgentFrom(w http.ResponseWriter, r *http.Request, req api.CreateAgentRequest, byLead bool) error {
	if p, err := s.store.Project(r.Context(), req.Project); err == nil && req.Placement == "" && req.Issue == 0 && p.Places.Default != state.PlaceLocal {
		// Before it is sent to another computer, which may not ask, and so
		// that a refusal says it is about a fork (checkCreate asks the rest).
		if req, err = s.pullOf(r.Context(), p, req); err != nil {
			return err
		}
	}
	if err := s.placeNew(r.Context(), &req, s.reachFor(r.Context(), req, byLead, true)); err != nil {
		return err
	}
	if req.Machine != "" {
		return s.createAgentOnMachine(w, r, req) // connectlead.go
	}
	j, err := s.createAgentJob(r.Context(), req, byLead)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusAccepted, j)
}

// createAgentJob is createAgentFrom's work, for a caller that answers with
// more than the job: the job that makes the agent, or the finished one that
// queued it.
func (s *Server) createAgentJob(ctx context.Context, req api.CreateAgentRequest, byLead bool) (api.Job, error) {
	if req.Issue != 0 {
		return s.issueAgentJob(ctx, req, byLead, false)
	}
	req, err := s.checkCreate(ctx, req, byLead)
	if err != nil {
		return api.Job{}, err
	}
	j, err := s.createOrQueue(ctx, req, byLead)
	return withTool(j, req), err
}

// withTool puts on the reply that started an agent's job the tool it runs and
// why, when it isn't the lead's, and where it runs when the request didn't say.
func withTool(j api.Job, req api.CreateAgentRequest) api.Job {
	if req.OriginID != "" && req.Placement == pool.Local {
		// Another computer's lead chose this one, which its own answer says.
		req.PlaceNotice = ""
	}
	if j.ID != "" {
		j.AI, j.Notice = req.AI, strings.TrimSpace(req.ToolNotice+" "+req.PlaceNotice)
	}
	return j
}

// checkCreate refuses a request to make an agent that could never succeed,
// before any job starts, and fills in what it leaves to the defaults: the
// project's own name and the AI tool. A group checks every one of its agents
// this way before it makes the first.
func (s *Server) checkCreate(ctx context.Context, req api.CreateAgentRequest, byLead bool) (api.CreateAgentRequest, error) {
	fail := func(err error) (api.CreateAgentRequest, error) { return api.CreateAgentRequest{}, err }
	p, err := s.store.Project(ctx, req.Project)
	if err != nil {
		return fail(err)
	}
	req.Project = p.Name // it may have been named by what it is called
	if err := hooks.CheckVars(req.HookVars); err != nil {
		return fail(err)
	}
	// A paired AgentBox over its slots hears that first, rather than of
	// this machine's own setup; the slot itself is held last.
	peer := s.shareCreator(ctx, p.Name, req.LeadSession, byLead)
	if peer != "" {
		if err := s.checkShareSlots(ctx, peer); err != nil {
			return fail(err)
		}
	}
	// Whether it is about a stranger's pull request (forkpulls.go), which
	// says where it may run.
	if req, err = s.pullOf(ctx, p, req); err != nil {
		return fail(err)
	}
	// An agent named as where to start is its branch: the new agent is
	// stacked on it, and opens its pull request against it (stack.go).
	if a, ok := s.agentStartedFrom(ctx, p, req); ok {
		req.From = a.Branch
	}
	// Where the machine runs (places.go). "local" stays said, so that a
	// creator reading "" as the project's default doesn't send it elsewhere.
	if err := s.placeNew(ctx, &req, s.reachFor(ctx, req, byLead, false)); err != nil {
		return fail(err)
	}
	if req.AI == "" {
		req = s.defaultTool(ctx, p, req)
	}
	// A model or effort this agent could never run on is a mistake worth
	// seeing now, in the reply to the request that made it, rather than in a
	// job that has already started copying a machine.
	if err := s.manager(nil).ChatChoices(ctx, req.AI, req.Model, req.Effort); err != nil {
		return fail(err)
	}
	// The lead is held to Settings → Models: the model and window chosen there
	// are either the only ones it may give an agent or the most it may, and
	// the error tells it which, so it can ask again rather than have its
	// choice quietly changed. The user, in the dialog or the command line,
	// isn't.
	if byLead {
		if err := s.manager(nil).CheckLeadChoice(ctx, p, req.AI, req.Model, req.ContextWindow); err != nil {
			return fail(err)
		}
	}
	// And for a branch that could never be one.
	if err := agent.CheckBranchSlug(req.Branch); err != nil {
		return fail(err)
	}
	// Same for the account: unknown, outside the project's allow-list, or
	// named for a tool that isn't Claude Code are all mistakes this can see
	// before anything starts. Caught here they come back as the tool's own
	// error; caught only inside the job, the caller has already been told the
	// agent is on its way and has nothing left to correct (see the byLead
	// notice below, for what Create can still fail at once the job is
	// running).
	if _, err := s.manager(nil).CheckLogin(req.AI, p, agent.Logins{Claude: req.ClaudeAccount, Codex: req.CodexAccount, OpenCode: req.OpenCodeAccounts, Cursor: req.CursorAccount, Gemini: req.GeminiAccount, Copilot: req.CopilotAccount}); err != nil {
		return fail(err)
	}
	if req.Connectors != nil {
		if err := s.manager(nil).CheckConnectorLimit(ctx, p.Name, *req.Connectors); err != nil {
			return fail(err)
		}
	}
	if req.Goal, err = checkGoal(req.Goal); err != nil {
		return fail(err)
	}
	if req.Goal != nil && strings.TrimSpace(req.Task) == "" && req.Issue == 0 {
		// The goal is what it is to do.
		req.Task = req.Goal.Objective
	}
	// Queue and Size are accepted and do nothing (CreateAgentRequest): an
	// agent queues when its project runs as many as it may (queue.go),
	// whatever the request says. The VM's memory pressure holds back heavy
	// commands, not agents (pressure.go).
	if err := s.diskRefusal("creating an agent"); err != nil {
		return fail(err)
	}
	// An agent a paired AgentBox asks for runs here, on this machine's AI
	// accounts, within its slots (sharepeers.go). Its slot is held from here,
	// the last check, so creates at once can't all take the last one: the
	// caller releases it if the create never starts, and the create's job
	// when it ends.
	if peer != "" {
		hold, err := s.holdShareSlot(ctx, peer)
		if err != nil {
			return fail(err)
		}
		req.SharedBy, req.ShareHold = peer, hold
	}
	return req, nil
}

// createFailedNote is what a project's chat is told of a create_agent that
// failed: whether anything was made, since a chat that tries again after a
// create that did leave an agent behind makes a second one.
func createFailedNote(err error) string {
	var left *agent.LeftBehindError
	if errors.As(err, &left) {
		return fmt.Sprintf("create_agent failed: %v. %s still exists: retire it rather than create the agent again.", err, left.Agent)
	}
	return fmt.Sprintf("create_agent failed: %v. %s", err, createFailedSafe)
}

// createFailedSafe ends the note of a create_agent that left nothing behind,
// by which another computer knows one from an AgentBox before peerEvent.Unmade.
const createFailedSafe = "Nothing was created, so trying again is safe."

// defaultTool fills in the AI tool of a request that names none: the one the
// account it names belongs to, else Claude Code for a model only Claude Code
// calls by that name, else the tool the project names for its agents
// (Project.AgentTool), else the project's lead's tool on the lead's account
// for it (agent.LeadToolDefault). The app's dialog and the command line always
// name a tool; a request that doesn't comes from the lead, a schedule, an
// issue or a group's variant, which follow the lead. Why the agent falls back
// to Claude Code, when it does, is kept in ToolNotice for the reply.
func (s *Server) defaultTool(ctx context.Context, p state.Project, req api.CreateAgentRequest) api.CreateAgentRequest {
	switch {
	case req.ClaudeAccount != "":
		req.AI = "claude"
	case req.CodexAccount != "":
		req.AI = "codex"
	case req.CursorAccount != "":
		req.AI = "cursor"
	case req.GeminiAccount != "":
		req.AI = "gemini"
	case req.CopilotAccount != "":
		req.AI = "copilot"
	case len(req.OpenCodeAccounts) > 0:
		req.AI = "opencode"
	case req.Model != nil && s.manager(nil).NamesClaudeModel(ctx, *req.Model):
		req.AI = "claude"
	case p.AgentTool != "":
		// The project's own word comes before its chat's: it was said for
		// every agent of the project, the chat's tool only for the chat.
		req.AI = p.AgentTool
	default:
		d := s.manager(nil).LeadToolDefault(ctx, p)
		req.AI, req.ToolNotice = d.AI, joinNotice(d.Fallback, req.ToolNotice)
		req.ClaudeAccount, req.CodexAccount, req.CursorAccount, req.GeminiAccount, req.CopilotAccount = d.Logins.Claude, d.Logins.Codex, d.Logins.Cursor, d.Logins.Gemini, d.Logins.Copilot
		if d.Fallback != "" {
			s.logf("A new agent of %s: %s", p.Name, d.Fallback)
		}
	}
	return req
}

// createJob is the job that makes an agent from req: a new one, or, when
// queued names one, the queued agent of that name, which the queue is
// starting (queue.go).
func (s *Server) createJob(req api.CreateAgentRequest, byLead bool, queued string) func(context.Context, io.Writer) (any, error) {
	var connectors []string
	if req.Connectors != nil {
		connectors = append([]string{}, *req.Connectors...)
	}
	// Absent means autonomous: that is what the command line, the app's dialog
	// and a project's chat have all always sent, so an omitted field keeps
	// doing what every caller already asked for.
	autonomous := req.Autonomous == nil || *req.Autonomous
	if queued != "" {
		req.Name = queued
	}
	task := strings.TrimSpace(req.Task)
	return func(ctx context.Context, log io.Writer) (any, error) {
		began := time.Now()
		var err error
		if req.Placement == "" {
			// Queued by a daemon from before places were always decided first.
			err = s.placeNew(ctx, &req, reachPools)
		}
		var untrusted *api.UntrustedPull
		if err == nil {
			untrusted, err = s.distrustFor(ctx, req, log)
		}
		if untrusted != nil && req.Placement != state.PlaceLocal {
			// It became one since it was asked for.
			var p state.Project
			if p, err = s.store.Project(ctx, req.Project); err == nil {
				err = placeUntrusted(p, &req, strangersPull(*untrusted))
			}
		}
		if err == nil {
			_, _ = fmt.Fprintln(log, placedLine(req))
		}
		// The project's check before finishing (finishcheck.go) is a check on
		// every new agent's goal, as the project has it when the agent is made.
		// AgentBox runs it, so not in a stranger's code.
		if untrusted == nil {
			req.Goal = withFinishCheck(req.Goal, s.projectFinishCheck(s.background(), req.Project))
		}
		// An agent made with no task isn't sent one: the goal it has only for
		// the check is kept (startGoal) for when it is given work, and told it
		// when it is first sent back.
		first := ""
		if task != "" {
			first = firstMessage(task, req.Goal)
		}
		// A peer's slot held for it is given back as the job ends: the agent
		// it made counts by its machine from then.
		defer s.releaseShareSlot(req.ShareHold)
		// The agent is this job's to make from Added on (beingMade), until
		// the job ends.
		var making func()
		defer func() {
			if making != nil {
				making()
			}
		}()
		// What a catch-up ran is kept too, so a failed one can show the agent
		// its last lines.
		var ran *tailWriter
		if req.CatchUp {
			ran = &tailWriter{max: catchUpTail}
			log = io.MultiWriter(log, ran)
		}
		var a state.Agent
		create := func(opts agent.CreateOptions) {
			if err == nil {
				a, err = s.manager(log).Create(ctx, req.Project, opts)
			}
		}
		create(agent.CreateOptions{
			Untrusted:     untrusted,
			Name:          req.Name,
			Branch:        req.Branch,
			Title:         req.Title,
			AI:            req.AI,
			Interface:     req.Interface,
			Autonomous:    autonomous,
			Model:         req.Model,
			Effort:        req.Effort,
			ContextWindow: req.ContextWindow,
			From:          req.From,
			StartAt:       req.StartAt,
			Placement:     req.Placement,

			ClaudeAccount:    req.ClaudeAccount,
			CodexAccount:     req.CodexAccount,
			OpenCodeAccounts: req.OpenCodeAccounts,
			CursorAccount:    req.CursorAccount,
			GeminiAccount:    req.GeminiAccount,
			CopilotAccount:   req.CopilotAccount,
			GitHubAccount:    req.GitHubAccount,

			CopyEnv: !req.NoEnv,
			Clean:   req.Clean,

			FinishNotice: req.FinishNotice,
			LeadSession:  req.LeadSession,
			Connectors:   connectors,
			HookVars:     req.HookVars,
			Task:         task,
			Queued:       queued != "",
			BeforeCreate: s.beforeCreate(req),
			// Kept with the agent until its AI tool has it (agenttasks.go):
			// the minutes its machine takes to make are minutes AgentBox may
			// stop in, and this job's memory goes with it.
			Added: func(ctx context.Context, a state.Agent) error {
				making = s.beingMade(ctx, a.Ref())
				if req.SharedBy != "" {
					if err := s.store.AddSharePeerAgent(ctx, req.SharedBy, a.Project, a.Name); err != nil {
						return err
					}
					s.shareSlotMade(req.ShareHold, a.Ref())
					detail := ""
					if byLead {
						detail = "chat"
					}
					s.recordShareActivity(ctx, req.SharedBy, api.ShareDidCreateAgent, a.Project, a.Name, detail)
				}
				if task == "" {
					return nil
				}
				return s.store.SaveAgentTask(ctx, state.AgentTask{
					Project: a.Project, Agent: a.Name, Text: first, Goal: req.Goal, ByLead: byLead, CreatedAt: time.Now(),
				})
			},
			// A machine copied from the project's own base doesn't need the
			// base image; any other waits for it, listed as waiting, while
			// it's being downloaded or built.
			AwaitImage: func(ctx context.Context, a state.Agent) error {
				return s.awaitImageFor(ctx, a, log)
			},
		})
		if err != nil {
			if byLead {
				// The chat was already told the job had started (D87): a
				// failure that only Create itself could find — the machine
				// couldn't be copied, the name collided — is news the chat
				// is still waiting on, the same as a finish it asked for.
				failed := createFailedNote(err)
				if req.OriginID != "" {
					ev := peerEvent{
						Project: req.OriginProject, Agent: cmp.Or(req.Name, req.Title, "(new agent)"), Title: req.Title,
						Status: state.RemoteFailed, Summary: failed, Notice: failed, Act: true, Unmade: true,
					}
					var left *agent.LeftBehindError
					if errors.As(err, &left) {
						// There is an agent, to be retired by its own name.
						_, ev.Agent, _ = strings.Cut(left.Agent, "/")
						ev.Unmade = false
					}
					s.sendPeerEvent(req.OriginID, req.OriginName, ev)
				} else {
					s.tellSession(ctx, req.Project, req.LeadSession, failed, true)
				}
			}
			// One the job's cancel stopped didn't fail.
			if ctx.Err() == nil {
				class, reason := s.createReason(err, req.Project, req.Name, req.Title, req.Branch)
				s.recordError(errCreateFailed, req.AI, class, reason)
			}
			s.setupStepFailed(context.WithoutCancel(ctx), setupReport{step: setupFirstAgent, took: time.Since(began)}, err)
			return nil, err
		}
		steps := trace.NewSteps(ctx, a.Ref())
		defer func() { steps.End(nil) }()
		steps.Next("handing it its task")
		if req.OriginID != "" {
			// Before its task is sent, so that its first notice already
			// goes back to the lead that asked for it.
			if err := s.store.AddPeerAgent(ctx, state.PeerAgent{
				Project: a.Project, Agent: a.Name, OriginID: req.OriginID, OriginName: req.OriginName, OriginProject: req.OriginProject,
				OriginSession: req.OriginSession, CreatedAt: time.Now(),
			}); err != nil {
				s.logf("peers: remembering that %s's lead made %s: %v", req.OriginName, a.Ref(), err)
			}
			s.sendPeerEvent(req.OriginID, req.OriginName, peerEvent{
				Project: req.OriginProject, Agent: a.Name, Title: a.Title, Branch: a.Branch, Status: state.RemoteWorking, Session: req.OriginSession,
			})
		}
		s.countFeature(agentFeature(a.AI, api.FeatureAgentCreateClaude, api.FeatureAgentCreateCodex, api.FeatureAgentCreateOpenCode, api.FeatureAgentCreateCursor, api.FeatureAgentCreateGemini, api.FeatureAgentCreateCopilot))
		s.countCreatedModel(ctx, a)
		s.notePeakAgents(ctx)
		s.setupReached(ctx, setupReport{step: setupFirstAgent, took: time.Since(began)})
		if byLead {
			s.countFeature(api.FeatureAgentCreateByLead)
		}
		// The agent is made: the rest is telling it, and everyone else, so,
		// which AgentBox starting to stop mustn't leave half done.
		made := context.WithoutCancel(ctx)
		// Before the task, which is why the agent was made from the base: a
		// catch-up changes the machine the task then checks and saves.
		s.startGoal(made, a, req.Goal, task)
		// Exactly what was kept: its chat knows the task is sent when a
		// prompt carries this text (package chat, tasks.go).
		send := first
		if req.CatchUp {
			s.manager(log).Finished(ctx, a) // its first snapshot is from before
			what, err := s.manager(log).CatchUp(steps.Next("catching up with the base image"), a)
			steps.Next("handing it its task")
			if err != nil {
				_, _ = fmt.Fprintf(log, "the agent was made, but it couldn't be caught up with the base image: %v\n", err)
			}
			if note := catchUpNote(what, err, ran.String()); note != "" && send != "" {
				send = note + "\n\n---\n\n" + send
			}
		}
		// The model it started on, chosen or the default (its chat's), which
		// its after_retire hooks read as {{model}}.
		model := ""
		if req.Model != nil {
			model = *req.Model
		}
		if model == "" {
			if stored, err := s.store.Chat(made, a.Project, a.Name); err == nil {
				model = stored.Options["model"]
			}
		}
		s.captureEvent(made, a.Project, a.Name, "agent_created", map[string]any{
			"title": a.Title, "task": task, "model": model, "branch": a.Branch,
		}, "")
		s.addActiveAgent(made, a.Project, a.Name)
		if task != "" {
			if byLead {
				s.leadAsked(a)
			}
			if _, err := s.chat.Send(a, send); err != nil {
				_, _ = fmt.Fprintf(log, "the agent was made, but its task couldn't be sent: %v\n", err)
			}
		}
		// What you wrote while it was being made (tellAgentMessage), after
		// its task: as a turn now, or once the task's turn ends.
		if err := s.chat.Release(a); err != nil {
			_, _ = fmt.Fprintf(log, "the agent was made, but what was written to it meanwhile couldn't be sent: %v\n", err)
		}
		// The thread in the project chat's rail opens on this, so an agent the
		// chat made is there from the start rather than at its first finish.
		s.record(made, createdEvent(a, task, time.Now()))
		return s.agentReady(made, a)
	}
}

func (s *Server) destroyAgent(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	force, _ := strconv.ParseBool(q.Get("force"))
	deleteBranch, _ := strconv.ParseBool(q.Get("deleteBranch"))
	deleteMedia, _ := strconv.ParseBool(q.Get("deleteMedia"))
	opts := agent.DestroyOptions{Force: force, DeleteBranch: deleteBranch, DeleteMedia: deleteMedia}
	if err := s.destroyAgentNow(r.Context(), s.manager(s.cfg.Log), a, opts); err != nil {
		return err
	}
	s.agentRetired(r.Context(), a, api.RetireDestroy, "destroyed")
	s.countFeature(api.FeatureAgentDestroy)
	if a.Status != state.AgentQueued {
		s.recordAgentFinished(r.Context(), a, "destroyed")
	}
	s.refreshAgentsBehind()
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) agentAction(action string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := s.agentFromPath(r)
		if err != nil {
			return err
		}
		ctx, m := r.Context(), s.manager(s.cfg.Log)
		if action == "start" || action == "resume" {
			if err := s.diskPausedRefusal(a.Ref()); err != nil {
				return err
			}
		}
		if action == "start" && a.Status == state.AgentQueued {
			// Starting a queued agent starts it now, past the number its
			// project runs at once and any files it waits on: the user's call.
			if err := s.startQueuedNow(ctx, a); err != nil {
				return err
			}
			s.refreshAgents(ctx)
			info, err := s.describe(ctx, a)
			if err != nil {
				return err
			}
			return writeJSON(w, http.StatusOK, info)
		}
		switch action {
		case "start":
			if s.unfinished(ctx, a) {
				// AgentBox stopped while it was being made: starting it
				// finishes making it, and hands it its task.
				_, err = s.finishCreate(a)
				break
			}
			// A pool agent's start waits for a runner to take its new
			// placement, minutes on a cluster adding a node: aside too, its
			// place in the queue showing meanwhile (Agent.PoolQueue), and
			// stopping it the way out.
			if s.bootWaits() || onPool(a) {
				// Its boot waits its turn, or for the user's computer to be
				// over its hard floor, On hold, for as long as that takes:
				// not in the request, which the app gives up on after
				// minutes, and which left it On hold for good when it did,
				// with nothing to start it.
				s.wakeAside(ctx, m, a, "a start request")
				break
			}
			if err = s.startMachine(ctx, m, a, "a start request"); err != nil {
				s.recordErr(errStartFailed, a.AI, err, agentNames(a)...)
			}
		case "stop":
			// ?why= is what its chat is told: the VM's supervisor stopping
			// it for the host's memory says so (chv/shed.go).
			why := "the agent was stopped"
			if q := strings.TrimSpace(r.URL.Query().Get("why")); q != "" && len(q) <= 200 {
				why = q
			}
			err = s.stopOnPurpose(a.Ref(), func() error { return s.stopAgent(ctx, m, a, why) })
		case "pause":
			err = s.stopOnPurpose(a.Ref(), func() error { return m.Pause(ctx, a) })
		case "resume":
			if err = m.Resume(ctx, a); err == nil {
				s.agentBack(a.Ref())
			}
		case "session":
			err = m.PrepareShell(ctx, a)
		}
		if err != nil {
			return err
		}
		s.refreshAgentsBehind()
		info, err := s.describe(ctx, a)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, info)
	}
}

func (s *Server) diff(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	switch since := r.URL.Query().Get("since"); since {
	case "":
	case "verdict":
		return s.sinceDiff(w, r, a)
	default:
		return fmt.Errorf("since must be %q", "verdict")
	}
	stat, _ := strconv.ParseBool(r.URL.Query().Get("stat"))
	var text string
	// ?files=true is the changed files with their counts, and ?path= (once or
	// more) is only those files' patch: the review reads a big diff a file at
	// a time.
	if files, _ := strconv.ParseBool(r.URL.Query().Get("files")); files {
		list, err := s.manager(nil).DiffFiles(a, prBase(s.cachedPR(r.Context(), a)))
		if err != nil {
			return err
		}
		text = gitrepo.FormatNumstat(list)
	} else if text, err = s.manager(nil).Diff(a, prBase(s.cachedPR(r.Context(), a)), stat, r.URL.Query()["path"]...); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, text)
	return nil
}

// Snapshots

func toAPISnapshot(sn agent.Snapshot) api.Snapshot {
	return api.Snapshot{Name: sn.Name, CreatedAt: sn.CreatedAt, Head: sn.Head}
}

func (s *Server) listSnapshots(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	snapshots, err := s.manager(nil).Snapshots(r.Context(), a)
	if err != nil {
		return err
	}
	out := make([]api.Snapshot, 0, len(snapshots))
	for _, sn := range snapshots {
		out = append(out, toAPISnapshot(sn))
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) takeSnapshot(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	var req api.SnapshotRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	sn, err := s.manager(s.cfg.Log).Snapshot(r.Context(), a, req.Name, req.Consistent)
	if err != nil {
		return err
	}
	s.countFeature(api.FeatureAgentSnapshot)
	return writeJSON(w, http.StatusCreated, toAPISnapshot(sn))
}

func (s *Server) deleteSnapshot(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	if err := s.manager(nil).DeleteSnapshot(r.Context(), a, r.PathValue("name")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) restore(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	var req api.RestoreRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	return s.startJob(w, "restore", a.Ref(), func(ctx context.Context, log io.Writer) (any, error) {
		m := s.manager(log)
		s.chat.Stop(a.Ref(), "the agent is being restored from a snapshot")
		if err := m.Restore(ctx, a, req.Snapshot); err != nil {
			return nil, err
		}
		s.countFeature(api.FeatureAgentRestore)
		m.EnsureImageCache(ctx, a)
		m.EnsureDockerOnDemand(ctx, a)
		m.EnsurePackageCache(ctx, a)
		m.EnsureBrowser(ctx, a)
		s.refreshAgents(ctx)
		return s.describe(ctx, a)
	})
}

func (s *Server) fork(w http.ResponseWriter, r *http.Request) error {
	src, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	var req api.ForkRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if err := s.diskRefusal("forking " + src.Ref()); err != nil {
		return err
	}
	// The conversation is taken now, as the user saw it when asking.
	var conv *forkConversation
	if req.Checkpoint != "" {
		if conv, err = s.forkConversation(r.Context(), src, req.Checkpoint); err != nil {
			return err
		}
	}
	return s.startJob(w, "fork", src.Ref(), func(ctx context.Context, log io.Writer) (any, error) {
		a, err := s.manager(log).Fork(ctx, src, agent.ForkOptions{Name: req.Name, Title: req.Title, Snapshot: req.Snapshot, Checkpoint: req.Checkpoint})
		if err != nil {
			return nil, err
		}
		s.countFeature(api.FeatureAgentFork)
		if conv != nil {
			s.countFeature(api.FeatureAgentForkTurn)
			if err := s.chat.Seed(a, src, conv.items, conv.handoff, conv.notice); err != nil {
				_, _ = fmt.Fprintf(log, "Couldn't copy %s's conversation: %v\n", src.Ref(), err)
			}
		}
		return s.agentReady(ctx, a)
	})
}

// Resources, image and logins

func toAPIUsage(host agent.HostUsage, agents []agent.AgentUsage) api.Usage {
	u := api.Usage{
		Host: api.HostUsage{
			CPU: host.CPU, Cores: host.Cores,
			MemUsed: host.MemUsed, MemTotal: host.MemTotal,
			PoolUsed: host.PoolUsed, PoolTotal: host.PoolTotal,
			DiskRead: host.DiskRead, DiskWrite: host.DiskWrite,
		},
		Agents: make([]api.AgentUsage, 0, len(agents)),
	}
	if p := host.Pressure; p != nil {
		u.Host.Pressure = &api.HostPressure{
			IOSome: p.IOSome, IOFull: p.IOFull, MemorySome: p.MemorySome, MemoryFull: p.MemoryFull,
			Stalling: p.Stalling(),
		}
	}
	for _, a := range agents {
		u.Agents = append(u.Agents, api.AgentUsage{
			Ref: a.Ref(), State: a.State, CPU: a.CPU, Memory: a.Memory, Processes: a.Processes,
			DiskRead: a.DiskRead, DiskWrite: a.DiskWrite, Pod: toAPIPod(a.Pod),
		})
	}
	return u
}

// toAPIPod is a runner's report as the apps show it; nil for none.
func toAPIPod(u *runnerapi.Usage) *api.PodResources {
	if u == nil {
		return nil
	}
	l := u.Limits
	out := &api.PodResources{
		At: u.At, Pod: l.Pod, Node: l.Node,
		CPURequest: float64(l.CPURequest) / 1000, CPULimit: float64(l.CPULimit) / 1000, CPULimited: l.CPULimited,
		MemoryRequest: l.MemoryRequest, MemoryLimit: l.MemoryLimit, MemoryLimited: l.MemoryLimited,
		CPU: u.CPU, Memory: u.Memory, Processes: u.Processes,
		MemoryPeak: u.MemoryPeak, Workspace: u.Workspace, Docker: u.Docker,
		Top: make([]api.PodProcess, 0, len(u.Top)),
	}
	// A runner the chart didn't tell (an older chart, a pod run by hand):
	// what the node has, as the pod sees it.
	if out.CPULimit == 0 && !l.CPULimited {
		out.CPULimit = float64(l.NodeCores)
	}
	if out.MemoryLimit == 0 && !l.MemoryLimited {
		out.MemoryLimit = l.NodeMemory
	}
	for _, p := range u.Top {
		out.Top = append(out.Top, api.PodProcess{PID: p.PID, Name: p.Name, Command: p.Command, CPU: p.CPU, Memory: p.Memory})
	}
	return out
}

func (s *Server) usage(w http.ResponseWriter, r *http.Request) error {
	interval := time.Second
	if v := r.URL.Query().Get("interval"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 || d > 10*time.Second {
			return fmt.Errorf("invalid interval %q: use a duration up to 10s", v)
		}
		interval = d
	}
	host, agents, err := s.usageOver(r.Context(), interval)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, toAPIUsage(host, agents))
}

func toAPIDiskUsage(u agent.DiskUsage) api.DiskUsage {
	out := api.DiskUsage{Total: u.Total, Categories: make([]api.DiskUsageCategory, 0, len(u.Categories))}
	for _, c := range u.Categories {
		cat := api.DiskUsageCategory{Kind: c.Kind, Label: c.Label, Bytes: c.Bytes, Items: make([]api.DiskUsageItem, 0, len(c.Items))}
		for _, it := range c.Items {
			cat.Items = append(cat.Items, api.DiskUsageItem{Label: it.Label, Bytes: it.Bytes, Kind: it.Kind, Name: it.Name, BuildOutput: it.BuildOutput})
		}
		out.Categories = append(out.Categories, cat)
	}
	return out
}

func (s *Server) diskUsage(w http.ResponseWriter, r *http.Request) error {
	usage, err := s.manager(nil).DiskUsage(r.Context(), s.cachesDiskUsage())
	if err != nil {
		return err
	}
	out := toAPIDiskUsage(usage)
	if t := s.trim.Last(); !t.At.IsZero() && hostos.InVM() {
		out.Trim = &api.DiskTrim{At: t.At, Bytes: t.Bytes, Error: t.Err}
	}
	return writeJSON(w, http.StatusOK, out)
}

// cachesDiskUsage is what the caches agents share hold, from the sizes their
// own trims keep: the package managers' by tool, and the Docker image cache.
func (s *Server) cachesDiskUsage() agent.DiskUsageCategory {
	caches := agent.DiskUsageCategory{Kind: api.DiskCaches, Label: "Shared caches"}
	if s.packageCache != nil {
		for _, p := range s.packageCache.Breakdown() {
			name := p.Dir
			if name == "" {
				name = "other"
			}
			if p.Bytes > 0 {
				caches.Items = append(caches.Items, agent.DiskUsageItem{Label: "Package cache: " + name, Bytes: p.Bytes, Kind: api.DiskItemPackageCache, Name: name})
			}
		}
	}
	if s.imageCache != nil {
		if n := s.imageCache.Size(); n > 0 {
			caches.Items = append(caches.Items, agent.DiskUsageItem{Label: "Docker images", Bytes: n, Kind: api.DiskItemDockerImages})
		}
	}
	return caches
}

// trimDisk is POST /v1/usage/disk/trim: trims the VM's file systems now, and
// has the package caches trimmed to their cap, for "Give space back now".
func (s *Server) trimDisk(w http.ResponseWriter, r *http.Request) error {
	if !hostos.InVM() {
		return errors.New("only AgentBox's VM trims its disks: a host install's are its owner's")
	}
	if err := s.refuseGuest("trimming the VM's disks"); err != nil {
		return err
	}
	s.kickPackageCache()
	t := s.trim.trimOnce(context.WithoutCancel(r.Context()))
	return writeJSON(w, http.StatusOK, api.DiskTrim{At: t.At, Bytes: t.Bytes, Error: t.Err})
}

func toAPIMemoryUsage(u agent.MemoryUsage) api.MemoryUsage {
	out := api.MemoryUsage{
		HostTotal: u.HostTotal, AgentsUsed: u.AgentsUsed, OtherUsed: u.OtherUsed,
		SwapTotal: u.SwapTotal, SwapUsed: u.SwapUsed, AgentsSwap: u.AgentsSwap,
		Used: u.Used, FileCache: u.FileCache, Leads: u.Leads, AgentBox: u.AgentBox, Kernel: u.Kernel,
		Agents: make([]api.MemoryUsageAgent, 0, len(u.Agents)),
	}
	if u.Zram != nil {
		out.Zram = &api.ZramUsage{SwapBytes: u.Zram.SwapBytes, RealBytes: u.Zram.RealBytes}
	}
	for _, a := range u.Agents {
		out.Agents = append(out.Agents, api.MemoryUsageAgent{
			Ref: a.Ref, Title: a.Title, State: a.State, Memory: a.Memory, Swap: a.Swap,
		})
	}
	return out
}

// hostMemory is GET /v1/usage/host, from /proc/meminfo alone.
func (s *Server) hostMemory(w http.ResponseWriter, _ *http.Request) error {
	mem := readMemInfo()
	return writeJSON(w, http.StatusOK, api.HostMemory{Total: mem["MemTotal"], Available: mem["MemAvailable"], CPUs: agent.HostCores()})
}

func (s *Server) memoryUsage(w http.ResponseWriter, r *http.Request) error {
	usage, err := s.manager(nil).MemoryUsage(r.Context())
	if err != nil {
		return err
	}
	out := toAPIMemoryUsage(usage)
	for i, a := range out.Agents {
		out.Agents[i].Idle = s.idleForMemory(a.Ref, a.State)
	}
	return writeJSON(w, http.StatusOK, out)
}

// idleForMemory says whether an agent is known to be doing nothing
// (api.MemoryUsageAgent.Idle): its machine runs or is paused, with no turn
// of its chat going, no background work it waits on and no heavy command.
// What stops agents for the user's computer's memory takes these first.
func (s *Server) idleForMemory(ref, machine string) bool {
	if machine != "running" && machine != "paused" {
		return false
	}
	return !s.chatBusy(ref) && !s.heavyHeld(ref)
}

func toAPICPUUsage(u agent.CPUUsage) api.CPUUsage {
	out := api.CPUUsage{
		HostCPU: u.HostCPU, HostCores: u.HostCores, OtherCPU: u.OtherCPU,
		Agents: make([]api.CPUUsageAgent, 0, len(u.Agents)),
	}
	for _, a := range u.Agents {
		out.Agents = append(out.Agents, api.CPUUsageAgent{Ref: a.Ref, Title: a.Title, State: a.State, CPU: a.CPU})
	}
	return out
}

func (s *Server) cpuUsage(w http.ResponseWriter, r *http.Request) error {
	interval := time.Second
	if v := r.URL.Query().Get("interval"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 || d > 10*time.Second {
			return fmt.Errorf("invalid interval %q: use a duration up to 10s", v)
		}
		interval = d
	}
	host, agents, err := s.usageOver(r.Context(), interval)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, toAPICPUUsage(agent.CPUUsageOf(host, agents)))
}

// chooseImageComponents works out which optional components this build
// includes, and remembers them. The ones the request names become the
// installation's choice; the ones it leaves out stay as they were, so a
// rebuild after a version bump never silently drops a component someone
// turned on. Codex, in every image now, is no choice: a request that still
// names it changes nothing.
func (s *Server) chooseImageComponents(ctx context.Context, req api.BuildImageRequest) (image.Components, error) {
	components, err := s.imageComponents(ctx)
	if err != nil {
		return image.Components{}, err
	}
	for _, c := range []struct {
		want    *bool
		on      *bool
		setting string
	}{
		{req.Android, &components.Android, state.SettingImageAndroid},
		{req.OpenCode, &components.OpenCode, state.SettingImageOpenCode},
		{req.DevCaches, &components.DevCaches, state.SettingImageDevCaches},
		{req.Incus, &components.Incus, state.SettingImageIncus},
	} {
		if c.want == nil {
			continue
		}
		*c.on = *c.want
		if err := s.store.SetFlag(ctx, c.setting, *c.want); err != nil {
			return image.Components{}, err
		}
	}
	return components, nil
}

// saveGitHubToken stores a GitHub token under an account. It is checked
// against GitHub before it is stored, so a bad paste is refused here rather
// than failing inside an agent later.
func (s *Server) saveGitHubToken(w http.ResponseWriter, r *http.Request) error {
	var req api.GitHubTokenRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	token := strings.TrimSpace(req.Token)
	if token == "" {
		return errors.New("no token: paste the one from gh auth token, or a personal access token")
	}
	login, err := s.storeGitHubToken(r.Context(), req.Account, token)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]string{"user": login})
}

// storeGitHubToken asks GitHub whose token it is and stores it under the
// account, the first account becoming the default. It is how a pasted token
// and a sign-in through gh (githublogin.go) both end.
func (s *Server) storeGitHubToken(ctx context.Context, account, token string) (string, error) {
	// The identity, not just the login: who the account's agents commit as
	// (agent.Manager.GitIdentity) is learnt from the same call.
	id, err := s.gitHub(token).Identity(github.WithCaller(ctx, "accounts"))
	if err != nil {
		return "", err
	}
	login := id.Login
	creds := s.manager(nil).Creds
	if err := creds.SaveGitHubToken(account, token); err != nil {
		return "", err
	}
	s.saveGitHubIdentity(account, id)
	// Remember who the token belongs to: the app says which GitHub user a
	// project reads pull requests as, and asking GitHub on every poll to find
	// out would cost a call per account.
	if err := creds.SaveGitHubLogin(account, login); err != nil {
		return "", err
	}
	s.forgetForgeReads()
	s.reconfigureLeads(ctx)
	return login, nil
}

// reconfigureLeads writes every project's chat again, for a change to the
// GitHub accounts: a chat uses its project's, or the machine's default, and
// its git config is there only while it has one (configureLead).
func (s *Server) reconfigureLeads(ctx context.Context) {
	projects, err := s.store.Projects(ctx)
	if err != nil {
		s.logf("reconfiguring the chats: %v", err)
		return
	}
	for _, p := range projects {
		if err := s.manager(nil).ReconfigureLead(ctx, p.Name); err != nil {
			s.logf("reconfiguring the %s chat: %v", p.Name, err)
		}
	}
}

// removeGitHubAccount forgets a stored GitHub account. Agents already created
// keep the token that was written into them.
func (s *Server) removeGitHubAccount(w http.ResponseWriter, r *http.Request) error {
	if err := s.manager(nil).Creds.RemoveGitHubAccount(r.PathValue("account")); err != nil {
		return err
	}
	s.forgetForgeReads()
	s.reconfigureLeads(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) setDefaultGitHubAccount(w http.ResponseWriter, r *http.Request) error {
	if err := s.manager(nil).Creds.SetDefaultGitHubAccount(r.PathValue("account")); err != nil {
		return err
	}
	s.forgetForgeReads()
	s.reconfigureLeads(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// renameGitHubAccount gives a stored GitHub account another name and carries
// every reference to it over: the machine default, each project's account and
// each agent's. The token doesn't change, so agents holding it keep running as
// they are.
func (s *Server) renameGitHubAccount(w http.ResponseWriter, r *http.Request) error {
	var req api.RenameGitHubAccountRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	old, name := r.PathValue("account"), strings.TrimSpace(req.Name)
	creds := s.manager(nil).Creds
	// The store's checks come first, so a refused name leaves the database
	// alone; the move itself runs again inside the transaction.
	if err := credentials.ValidateAccount(name); err != nil {
		return err
	}
	if taken, err := creds.HasGitHubAccount(name); err != nil {
		return err
	} else if taken && name != old {
		return fmt.Errorf("there is already a GitHub account named %q: remove it first, or pick another name", name)
	}
	moved := false
	done, err := s.store.RenameGitHubAccount(r.Context(), old, name, func() error {
		if err := creds.RenameGitHubAccount(old, name); err != nil {
			return err
		}
		moved = true
		return nil
	})
	if err != nil {
		if moved {
			// The transaction didn't commit, so the token goes back to the
			// name the database still has.
			if undo := creds.RenameGitHubAccount(name, old); undo != nil {
				s.logf("renaming the GitHub account %q back from %q: %v", old, name, undo)
			}
		}
		return err
	}
	s.logf("Renamed the GitHub account %q to %q", old, name)
	// Pull requests and the fleet say which account they were read with.
	s.forgetForgeReads()
	for _, p := range done.Projects {
		s.events.publish(api.EventProject, api.ProjectChange{Name: p})
	}
	out := api.RenamedGitHubAccount{Old: old, Name: name, Projects: done.Projects, Agents: done.Agents}
	if out.Projects == nil {
		out.Projects = []string{}
	}
	if out.Agents == nil {
		out.Agents = []string{}
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) authStatus(w http.ResponseWriter, _ *http.Request) error {
	creds := s.manager(nil).Creds
	claude, err := claudeAccounts(creds)
	if err != nil {
		return err
	}
	gh, err := githubAccounts(creds)
	if err != nil {
		return err
	}
	status := api.AuthStatus{
		Claude:         len(claude) > 0,
		Codex:          creds.HasCodexLogin(""),
		OpenCode:       creds.HasOpenCodeLogin(nil),
		ClaudeAccounts: claude,
		GitHub:         len(gh) > 0,
		GitHubAccounts: gh,
		GitLabHosts:    []api.GitLabHost{},
	}
	hosts, err := creds.GitLabHosts()
	if err != nil {
		return err
	}
	for _, h := range hosts {
		status.GitLabHosts = append(status.GitLabHosts, api.GitLabHost{Host: h.Host, Login: h.Login, SavedAt: h.SavedAt})
	}
	for tool, list := range map[string]*[]api.ToolAccount{credentials.ToolCodex: &status.CodexAccounts, credentials.ToolOpenCode: &status.OpenCodeAccounts, credentials.ToolCursor: &status.CursorAccounts, credentials.ToolGemini: &status.GeminiAccounts, credentials.ToolCopilot: &status.CopilotAccounts} {
		if *list, err = toolAccounts(creds, tool); err != nil {
			return err
		}
	}
	if login, ok := creds.CursorLogin(""); ok {
		status.Cursor, status.CursorEmail = true, login.Email
	}
	if login, ok := creds.GeminiLogin(""); ok {
		status.Gemini, status.GeminiEmail = true, login.Email
	}
	if login, ok := creds.CopilotLogin(""); ok {
		status.Copilot, status.CopilotUser = true, login.User
	}
	s.refreshClaudeTokens(creds)
	if status.GitHub {
		// Who the default account's token belongs to, and whether GitHub
		// still accepts it. A stale token is worth saying so here rather than
		// in an agent.
		if token, err := creds.GitHubToken(""); err == nil && token != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if login, err := s.gitHub(token).Login(github.WithCaller(ctx, "accounts")); err != nil {
				status.GitHubError = err.Error()
			} else {
				status.GitHubUser = login
				s.rememberDefaultGitHubLogin(creds, gh, login)
			}
		}
	}
	return writeJSON(w, http.StatusOK, status)
}

// rememberDefaultGitHubLogin records who the default account is on GitHub,
// having just asked GitHub, and puts it on that account in the answer being
// built. It is the only place a login is learnt without a token being saved,
// and it costs nothing: the check above already made the call. An account
// stored before AgentBox kept logins has none until one of the two happens.
func (s *Server) rememberDefaultGitHubLogin(creds credentials.Store, accounts []api.GitHubAccount, login string) {
	for i := range accounts {
		if !accounts[i].Default || login == "" {
			continue
		}
		accounts[i].Login = login
		if err := creds.SaveGitHubLogin(accounts[i].Name, login); err != nil {
			s.logf("remembering the GitHub login of %q: %v", accounts[i].Name, err)
		}
	}
}

func claudeAccounts(creds credentials.Store) ([]api.ClaudeAccount, error) {
	stored, err := creds.ClaudeAccounts()
	if err != nil {
		return nil, err
	}
	accounts := make([]api.ClaudeAccount, 0, len(stored))
	for _, a := range stored {
		accounts = append(accounts, api.ClaudeAccount{Name: a.Name, Default: a.Default, SavedAt: a.SavedAt, Valid: string(a.Valid)})
	}
	return accounts, nil
}

// refreshClaudeTokens asks Anthropic about the accounts whose stored answer has
// aged out, in the background. The app polls this every few seconds and can't
// wait for the network, so the answer it gets is the last one written down and
// the next poll has the new one. The store keeps one check per account in
// flight, so polling can't pile them up.
func (s *Server) refreshClaudeTokens(creds credentials.Store) {
	accounts, err := creds.ClaudeAccounts()
	if err != nil {
		return
	}
	for _, a := range accounts {
		if !creds.ClaudeValidity(a.Name).Stale() {
			continue
		}
		s.bgChecks.Add(1)
		go func(name string) {
			defer s.bgChecks.Done()
			// Tied to the daemon's own run, not context.Background(): a check
			// left running past Run's return would still write its answer
			// beside the token afterwards, racing whatever comes next for that
			// directory - a test's cleanup among it.
			ctx, cancel := context.WithTimeout(s.runCtx, 30*time.Second)
			defer cancel()
			v, err := creds.CheckClaudeAccount(ctx, name)
			if err != nil {
				s.logf("checking the Claude Code token of %q: %v", name, err)
				return
			}
			if v.State == credentials.TokenRejected {
				s.logf("Anthropic rejected the Claude Code token of %q: %s", name, v.Detail)
			}
		}(a.Name)
	}
}

// claudeAuthFailed marks an agent's Claude Code account rejected when its own
// turn failed on its login. The token was refused where it is really used, so
// there is nothing to check: the app and `agentbox auth status` say so at once
// rather than at the next hourly check.
func (s *Server) claudeAuthFailed(a state.Agent, detail string) {
	s.recordError(errAuthFailed, a.AI, classAuth, s.errorReason(detail, agentNames(a)...))
	if a.AI != "claude" {
		return
	}
	creds := s.manager(nil).Creds
	account, _ := creds.ClaudeAccountOf(a.ClaudeAccount)
	if err := creds.RejectClaudeAccount(a.ClaudeAccount, detail); err != nil {
		s.logf("recording that %s was refused: %v", a.Ref(), err)
		return
	}
	s.logf("%s was refused by Anthropic, so the Claude Code account %q is marked rejected: %s", a.Ref(), account, detail)
}

func githubAccounts(creds credentials.Store) ([]api.GitHubAccount, error) {
	stored, err := creds.GitHubAccounts()
	if err != nil {
		return nil, err
	}
	accounts := make([]api.GitHubAccount, 0, len(stored))
	for _, a := range stored {
		accounts = append(accounts, api.GitHubAccount{Name: a.Name, Default: a.Default, SavedAt: a.SavedAt, Login: a.Login})
	}
	return accounts, nil
}

// Jobs

func (s *Server) startJob(w http.ResponseWriter, kind, target string, fn func(context.Context, io.Writer) (any, error)) error {
	j, err := s.launchJob(kind, target, fn)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusAccepted, j)
}

// launchJob is startJob without the answer: the job as it is now.
func (s *Server) launchJob(kind, target string, fn func(context.Context, io.Writer) (any, error)) (api.Job, error) {
	j, err := s.jobs.start(kind, target, func(ctx context.Context, log io.Writer) (any, error) {
		s.logf("job %s started", kind+" "+target)
		result, err := fn(ctx, log)
		if err != nil {
			s.logf("job %s failed: %v", kind+" "+target, err)
		}
		return result, err
	})
	if err != nil {
		return api.Job{}, err
	}
	return j.snapshot(), nil
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) error {
	jobs, err := s.jobs.list(r.Context(), 50)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, jobs)
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) error {
	info, _, err := s.jobs.lookup(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, info)
}

func (s *Server) jobLog(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	follow, _ := strconv.ParseBool(r.URL.Query().Get("follow"))
	// A finished job's log is all there is: read whole below, from the store
	// once the job has let it go (jobKept).
	if j, ok := s.jobs.get(id); ok && follow && !j.snapshot().Done() {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		_, _ = j.follow(r.Context(), 0, func(line string) error {
			if _, err := io.WriteString(w, line+"\n"); err != nil {
				return err
			}
			if flusher != nil {
				flusher.Flush()
			}
			return nil
		})
		return nil
	}
	_, lines, err := s.jobs.lookup(r.Context(), id)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	for _, line := range lines {
		_, _ = io.WriteString(w, line+"\n")
	}
	return nil
}

func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	j, ok := s.jobs.get(id)
	if !ok {
		return fmt.Errorf("job %q isn't running in this daemon: %w", id, state.ErrNotFound)
	}
	j.cancel()
	// Wait for the rollback to finish, so the caller sees the final state.
	info, err := j.follow(r.Context(), math.MaxInt, func(string) error { return nil })
	if err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return writeJSON(w, http.StatusOK, info)
}

// blockFullSuite says whether the installation blocks agents' whole test
// suites (state.SettingBlockFullSuite).
func (s *Server) blockFullSuite(ctx context.Context) bool {
	on, _ := s.store.Flag(ctx, state.SettingBlockFullSuite)
	return on
}
