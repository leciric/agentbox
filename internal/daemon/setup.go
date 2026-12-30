package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/android"
	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/hostsetup"
	"agentbox/internal/image"
	"agentbox/internal/incus"
	"agentbox/internal/opencode"
	"agentbox/internal/state"
)

// setup checks what AgentBox needs on this machine, for the app's Setup page
// and `agentbox host check`.
func (s *Server) setup(w http.ResponseWriter, r *http.Request) error {
	status, err := s.setupStatus(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, status)
}

// setupStatus is what setup answers, which a problem report also carries.
func (s *Server) setupStatus(ctx context.Context) (api.SetupStatus, error) {
	var checks []api.SetupCheck
	check := func(c api.SetupCheck, ok bool, okDetail string) {
		if ok {
			c.Status, c.Detail = api.SetupOK, okDetail
		}
		checks = append(checks, c)
	}

	// An AgentBox server has no Incus, user mapping or base image to set up:
	// its pool is all of that (serverpool.go).
	wanted, err := s.imageComponents(ctx)
	if err != nil {
		return api.SetupStatus{}, err
	}
	var built bool
	var installed image.Installed
	if s.onServer() {
		checks = append(checks, s.serverSetupCheck())
	} else {
		machine, b, inst, err := s.machineSetupChecks(ctx, wanted)
		if err != nil {
			return api.SetupStatus{}, err
		}
		checks, built, installed = append(checks, machine...), b, inst
	}

	creds := s.manager(nil).Creds
	accounts, _ := creds.ClaudeAccounts()
	claude := api.SetupCheck{ID: "claude", Title: "Claude Code login", Status: api.SetupMissing, Detail: "agents can't run Claude Code yet", Fix: "agentbox auth claude"}
	if len(accounts) > 0 {
		claude.Status, claude.Detail = api.SetupOK, describeClaudeAccounts(accounts)
		if def, _ := creds.DefaultClaudeAccount(); creds.ClaudeValidity(def).State == credentials.TokenRejected {
			// A stored token still counts as a login: the rejection is worth
			// surfacing, not a reason to hold up the wizard on it. It also isn't
			// proof the token is dead on its own — the periodic check calls
			// /api/oauth/profile, which a `setup-token` login may not have the
			// scope for even while the token keeps working for real chat
			// traffic, so treat this as a caveat, not a missing login.
			claude.Status = api.SetupWarn
			claude.Detail = fmt.Sprintf("Anthropic rejected the token of %q: log in again to store a new one", def)
		}
	}
	checks = append(checks, claude)
	// Whatever was said above is the last answer written down; this asks for a
	// new one when that has aged out, for the next poll to show.
	s.refreshClaudeTokens(creds)
	// Codex is in every image, so only its login is optional. A base image
	// from before that gets it from its agent tools update, with no rebuild;
	// until then this says so rather than offering a login it can't use yet.
	codex := api.SetupCheck{ID: "codex", Title: "Codex login", Status: api.SetupOptional, Detail: "optional: agents can't run Codex yet", Fix: "agentbox auth codex"}
	if built && !installed.HasCodex() {
		codex.Detail = "optional: Codex is " + image.CodexComing
		checks = append(checks, codex)
	} else {
		check(codex, creds.HasCodexLogin(""), "AgentBox has its own login for agents")
	}

	// OpenCode is optional in the image and in the credentials too, and reads
	// the same way as Codex above: the image first, then the login.
	// Which OpenCode build counts is the one the installation chose. OpenCode 2
	// is not in the image at all: each agent installs it when it first starts
	// on it, so under it the image has nothing to be missing.
	opencodeVersion := opencode.V1
	if raw, err := s.store.Setting(ctx, state.SettingOpenCodeVersion); err == nil {
		opencodeVersion = opencode.ReleaseOf(raw)
	}
	openCodeComponent := installed.Components.OpenCode
	if opencodeVersion == opencode.V2 {
		openCodeComponent = true
	}
	opencodeCheck := api.SetupCheck{ID: "opencode", Title: "OpenCode login", Status: api.SetupOptional,
		Detail: "optional: agents can't run OpenCode yet", Fix: "agentbox auth opencode"}
	if built && !openCodeComponent {
		opencodeCheck.Detail, opencodeCheck.Fix = "optional: "+image.OpenCodeMissing, "agentbox image build --opencode"
		checks = append(checks, opencodeCheck)
	} else {
		check(opencodeCheck, creds.HasOpenCodeLogin(nil), "AgentBox has its own OpenCode login for agents")
	}

	// Cursor needs only a sign-in: every base image has its SDK. One whose
	// key ran out reads as not signed in (credentials.CursorLogin).
	cursorCheck := api.SetupCheck{ID: "cursor", Title: "Cursor sign-in", Status: api.SetupOptional,
		Detail: "optional: agents can't run Cursor yet", Fix: "agentbox auth cursor"}
	if login, ok := creds.CursorLogin(""); ok {
		cursorCheck.Status, cursorCheck.Detail = api.SetupOK, "AgentBox has its own Cursor sign-in for agents"
		if login.Email != "" {
			cursorCheck.Detail += " (" + login.Email + ")"
		}
	}
	checks = append(checks, cursorCheck)

	// Gemini CLI needs only a login too: every base image has it.
	geminiCheck := api.SetupCheck{ID: "gemini", Title: "Gemini CLI sign-in", Status: api.SetupOptional,
		Detail: "optional: agents can't run Gemini CLI yet", Fix: "agentbox auth gemini"}
	if login, ok := creds.GeminiLogin(""); ok {
		geminiCheck.Status, geminiCheck.Detail = api.SetupOK, "AgentBox has its own Gemini CLI login for agents"
		if login.Email != "" {
			geminiCheck.Detail += " (" + login.Email + ")"
		}
	}
	checks = append(checks, geminiCheck)

	// So does GitHub Copilot CLI: each machine installs it itself.
	copilotCheck := api.SetupCheck{ID: "copilot", Title: "GitHub Copilot CLI sign-in", Status: api.SetupOptional,
		Detail: "optional: agents can't run GitHub Copilot CLI yet", Fix: "agentbox auth copilot"}
	if login, ok := creds.CopilotLogin(""); ok {
		copilotCheck.Status, copilotCheck.Detail = api.SetupOK, "AgentBox has a GitHub token with Copilot access for agents"
		if login.User != "" {
			copilotCheck.Detail += " (" + login.User + ")"
		}
	}
	checks = append(checks, copilotCheck)

	// A server has no emulators, nor the preview proxy on its own machines.
	if !s.onServer() {
		if sdk, err := s.manager(nil).AndroidHost(); err == nil {
			checks = append(checks, api.SetupCheck{ID: "android", Title: "Android emulators", Status: api.SetupOK,
				Detail: fmt.Sprintf("KVM, and the Android SDK in %s with %s", sdk.Path, sdk.Images[0].ID)})
		} else if agent.AndroidUnsupported() != nil {
			// Nothing to install makes them work here, so there's no fix to offer.
			checks = append(checks, api.SetupCheck{ID: "android", Title: "Android emulators", Status: api.SetupOptional,
				Detail: "off: " + firstLine(err)})
		} else {
			checks = append(checks, api.SetupCheck{ID: "android", Title: "Android emulators", Status: api.SetupOptional,
				Detail: "optional: " + firstLine(err), Fix: android.InstallHint})
		}

		s.mu.Lock()
		preview := s.previewAddr
		s.mu.Unlock()
		check(api.SetupCheck{ID: "preview", Title: "Preview URLs", Status: api.SetupOptional, Detail: "off: another program uses the port, or AGENTBOX_PREVIEW_ADDR turned it off"},
			preview != "", "http://<port>.<agent>.<project>.localhost:"+preview[strings.LastIndex(preview, ":")+1:])
	}

	s.noteSetupChecks(ctx, checks)
	ready := true
	for _, c := range checks {
		// An image whose tools are being updated, or failed to be, is still
		// the one agents use: a caveat, not a reason to hold anything up.
		if c.Required && c.Status != api.SetupOK && c.Status != api.SetupUpdating && c.Status != api.SetupWarn && c.Status != api.SetupBuilding {
			ready = false
		}
	}
	return api.SetupStatus{
		Ready:  ready,
		Checks: checks,
		Image: api.ImageBuild{
			Version:    image.Version,
			Components: toAPIImageComponents(wanted),
			Installed:  toAPIImageComponents(installed.Components),
			Downloads:  apiDownloads(image.Downloads),
			Hint:       image.DownloadsHint,
		},
	}, nil
}

// incusSetupCheck is Setup's check of Incus, and why it can't be used.
func (s *Server) incusSetupCheck(ctx context.Context) (api.SetupCheck, error) {
	incusErr := s.cfg.Incus.Ping(ctx)
	incusCheck := api.SetupCheck{ID: "incus", Title: "Incus", Required: true, Status: api.SetupMissing, Detail: firstLine(incusErr), Fix: hostsetup.Command}
	if errors.Is(incusErr, exec.ErrNotFound) {
		incusCheck.Detail = "Incus isn't installed"
	}
	// Host setup puts an ACL for this user on the Incus socket, which applies
	// to processes already running, so joining incus-admin is the fallback
	// rather than the route. Only when that ACL isn't there — no setfacl, or a
	// filesystem without ACLs — is logging in again what's left to do.
	if incusErr != nil && !incus.CanOpenSocket() && joinedButInactive(s.cfg.User.Name, "incus-admin") {
		incusCheck.Detail = "you're in incus-admin, but this session started before that: log out and back in, then open AgentBox again"
		incusCheck.Fix = "log out and back in"
	}
	if st := s.incusStatus(); !st.Answering && st.Detail != "" {
		incusCheck.Detail, incusCheck.Fix = st.Detail, "sudo systemctl restart incus.service"
	}
	if incusErr == nil {
		incusCheck.Status, incusCheck.Detail = api.SetupOK, "installed, and your user can use it"
	}
	return incusCheck, incusErr
}

// imageSetupCheck is Setup's check of the base image, which needs Incus first.
func (s *Server) imageSetupCheck(ctx context.Context, incusOK, built bool, installed image.Installed, wanted image.Components) (api.SetupCheck, error) {
	if !incusOK {
		return api.SetupCheck{ID: "image", Title: "Base image", Required: true, Status: api.SetupMissing, Detail: "needs Incus first", Fix: "agentbox image build"}, nil
	}
	overrides, err := s.store.ToolOverrides(ctx)
	if err != nil {
		return api.SetupCheck{}, err
	}
	return s.baseImageCheck(image.PlanFor(built, installed, wanted, overrides), installed, wanted), nil
}

// storagePoolCheck warns when the "default" storage pool isn't btrfs or zfs:
// agentbox create copies the base image's files instead of taking an instant
// copy-on-write snapshot, which host-setup.sh's own comments put at about 15s
// per agent instead of under a second. It never asks to migrate an existing
// pool — that's for host setup to offer, and only on a pool it made itself.
func (s *Server) storagePoolCheck(ctx context.Context) api.SetupCheck {
	c := api.SetupCheck{ID: "storage", Title: "Storage pool", Status: api.SetupOK, Detail: "btrfs or zfs: agents are created with an instant snapshot"}
	driver, err := s.cfg.Incus.PoolDriver(ctx, "default")
	if err != nil {
		c.Status, c.Detail = api.SetupWarn, "couldn't tell the storage pool's driver: "+firstLine(err)
		return c
	}
	if driver != "btrfs" && driver != "zfs" {
		c.Status = api.SetupWarn
		c.Detail = fmt.Sprintf("the pool's driver is %q, not btrfs or zfs: agents are created by copying the base image's files, which takes seconds instead of being instant. Run host setup on a machine whose kernel supports btrfs to fix this for new pools; it won't touch this one.", driver)
	}
	return c
}

// imageComponents is the optional components chosen for this installation's
// base image. Nothing chosen means none, so a first build is the smallest one.
// Codex isn't read: it is in every image, whatever an older AgentBox stored.
func (s *Server) imageComponents(ctx context.Context) (image.Components, error) {
	android, err := s.store.Flag(ctx, state.SettingImageAndroid)
	if err != nil {
		return image.Components{}, err
	}
	opencode, err := s.store.Flag(ctx, state.SettingImageOpenCode)
	if err != nil {
		return image.Components{}, err
	}
	devCaches, err := s.store.Flag(ctx, state.SettingImageDevCaches)
	if err != nil {
		return image.Components{}, err
	}
	incus, err := s.store.Flag(ctx, state.SettingImageIncus)
	if err != nil {
		return image.Components{}, err
	}
	return image.Components{Android: android, OpenCode: opencode, DevCaches: devCaches, Incus: incus}, nil
}

func toAPIImageComponents(c image.Components) api.ImageComponents {
	// Codex is in every image, so it always reads as on.
	return api.ImageComponents{Android: c.Android, Codex: true, OpenCode: c.OpenCode, DevCaches: c.DevCaches, Incus: c.Incus}
}

func apiDownloads(downloads []image.Download) []api.ImageDownload {
	out := make([]api.ImageDownload, 0, len(downloads))
	for _, d := range downloads {
		out = append(out, api.ImageDownload{Name: d.Name, Purpose: d.Purpose, MB: d.MB, Option: d.Option})
	}
	return out
}

// describeClaudeAccounts says which accounts agents can be given, and which one
// they get by default.
func describeClaudeAccounts(accounts []credentials.ClaudeAccount) string {
	if len(accounts) == 1 {
		return "AgentBox has its own login for agents"
	}
	names := make([]string, 0, len(accounts))
	for _, a := range accounts {
		if a.Default {
			names = append(names, a.Name+" (default)")
			continue
		}
		names = append(names, a.Name)
	}
	return fmt.Sprintf("%d accounts for agents: %s", len(accounts), strings.Join(names, ", "))
}

func (s *Server) saveClaudeToken(w http.ResponseWriter, r *http.Request) error {
	var req api.ClaudeTokenRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if strings.TrimSpace(req.Token) == "" {
		return errors.New("the token is empty: run claude setup-token in a terminal, and paste the token it prints")
	}
	if err := s.manager(nil).Creds.SaveClaudeToken(req.Account, req.Token); err != nil {
		return err
	}
	s.last.forget(state.LastReadClaudes) // what another sign-in under this name could see
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// claudeLogin is one in-app `claude setup-token` run: what the app shows while
// it waits, and the way back in for the code a browser that can't reach this
// machine ends on.
type claudeLogin struct {
	account string
	codes   chan string

	mu      sync.Mutex
	url     string
	codeURL string
}

func (l *claudeLogin) setURL(url string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.url = url
}

func (l *claudeLogin) setCodeURL(url string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.codeURL = url
}

// urls is the page to approve and the fallback one, each empty until Claude
// Code has produced it. The fallback deliberately doesn't stand in for the
// first: they are two different logins, and opening both would leave the user
// with two browser tabs and only one of them worth finishing.
func (l *claudeLogin) urls() (url, codeURL string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.url, l.codeURL
}

// startClaudeLogin runs `claude setup-token` on this machine and stores the
// token it mints, so logging in never means a terminal and a paste (D59). It
// waits for a browser, so it is a job: the app follows it, shows the page to
// approve, and can cancel it.
func (s *Server) startClaudeLogin(w http.ResponseWriter, r *http.Request) error {
	var req api.ClaudeLoginRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	account := strings.TrimSpace(req.Account)
	if account == "" {
		account = credentials.DefaultAccount
	}
	if err := credentials.ValidateAccount(account); err != nil {
		return err
	}
	job, err := s.claimClaudeLogin(&claudeLogin{account: account, codes: make(chan string, 1)})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusAccepted, job)
}

// claimClaudeLogin starts the login's job, under the lock that decides there is
// only one: a second login would share this machine's browser and the first
// one's prompt, so it is refused rather than left to confuse it. Finished
// logins are forgotten here, which is the only place the map grows.
func (s *Server) claimClaudeLogin(login *claudeLogin) (api.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.claudeLogins {
		if j, ok := s.jobs.get(id); ok && !j.snapshot().Done() {
			return api.Job{}, fmt.Errorf("a Claude Code login is already running (job %s): finish it, or cancel it, before starting another", id)
		}
		delete(s.claudeLogins, id)
	}
	// The job mustn't run before it is one the app can ask about: it reports
	// the page to approve within a second of starting.
	registered := make(chan struct{})
	j, err := s.jobs.start("claude-login", login.account, func(ctx context.Context, log io.Writer) (any, error) {
		<-registered
		began := time.Now()
		out, err := s.runClaudeLogin(ctx, log, login)
		signedIn := setupReport{step: setupSignedIn, tool: "claude", took: time.Since(began)}
		if err != nil {
			s.setupStepFailed(context.WithoutCancel(ctx), signedIn, err)
		} else {
			s.setupReached(ctx, signedIn)
		}
		return out, err
	})
	if err != nil {
		return api.Job{}, err
	}
	s.claudeLogins[j.snapshot().ID] = login
	close(registered)
	return j.snapshot(), nil
}

func (s *Server) runClaudeLogin(ctx context.Context, log io.Writer, login *claudeLogin) (any, error) {
	status := func(detail string) { _, _ = fmt.Fprintf(log, "==> %s\n", detail) }
	status("Logging in to Claude Code as the account " + login.account)
	token, err := s.manager(log).SetupToken(ctx, agent.SetupTokenEvents{
		Status: status,
		Browser: func(url string) {
			// Its callback is on this machine's localhost, which a browser
			// outside the VM can't reach: the code page is the only login
			// that can finish, so it is the only one offered.
			if s.loginCallbackUnreachable {
				status("Waiting for you to approve the login in your browser and paste the code it gives you")
				return
			}
			login.setURL(url)
			status("Waiting for you to approve the login in your browser")
		},
		Paste: func(url string) { login.setCodeURL(url) },
	}, login.codes)
	if err != nil {
		return nil, err
	}
	status("Saving the token for agents")
	if err := s.manager(nil).Creds.SaveClaudeToken(login.account, token); err != nil {
		return nil, err
	}
	s.last.forget(state.LastReadClaudes)
	return map[string]string{"account": login.account}, nil
}

// claudeLoginStatus is what the app polls while a login runs: the job's status,
// and the pages to open.
func (s *Server) claudeLoginStatus(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("job")
	info, _, err := s.jobs.lookup(r.Context(), id)
	if err != nil {
		return err
	}
	out := api.ClaudeLogin{Job: info.ID, Account: info.Target, Status: info.Status, Error: info.Error}
	if login := s.claudeLoginByJob(id); login != nil {
		out.Account = login.account
		out.URL, out.CodeURL = login.urls()
	}
	return writeJSON(w, http.StatusOK, out)
}

// claudeLoginCode types the code from the fallback page into the waiting
// Claude Code, for a browser that couldn't reach this machine's callback.
func (s *Server) claudeLoginCode(w http.ResponseWriter, r *http.Request) error {
	var req api.ClaudeLoginCodeRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	code := strings.TrimSpace(req.Code)
	if code == "" {
		return errors.New("no code: copy it from the page you approved")
	}
	id := r.PathValue("job")
	info, _, err := s.jobs.lookup(r.Context(), id)
	if err != nil {
		return err
	}
	login := s.claudeLoginByJob(id)
	if login == nil || info.Done() {
		return fmt.Errorf("the Claude Code login %s isn't running any more: start another one", id)
	}
	select {
	case login.codes <- code:
	case <-r.Context().Done():
		return r.Context().Err()
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) claudeLoginByJob(id string) *claudeLogin {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.claudeLogins[id]
}

func (s *Server) removeClaudeAccount(w http.ResponseWriter, r *http.Request) error {
	// Agents already created keep the token that was written into them. A
	// project still pointing at this account is left alone on purpose: its next
	// agent fails with a clear error, rather than quietly billing another account.
	if err := s.manager(nil).Creds.RemoveClaudeAccount(r.PathValue("account")); err != nil {
		return err
	}
	s.last.forget(state.LastReadClaude(r.PathValue("account")))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) setDefaultClaudeAccount(w http.ResponseWriter, r *http.Request) error {
	if err := s.manager(nil).Creds.SetDefaultClaudeAccount(r.PathValue("account")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// renameClaudeAccount gives a stored account another name and carries every
// reference to it over: the machine default, each project's account and
// allow-list, each agent's account and the leads', and its usage-limit
// reading. The token doesn't change, so agents on it keep running as they are.
func (s *Server) renameClaudeAccount(w http.ResponseWriter, r *http.Request) error {
	var req api.RenameClaudeAccountRequest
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
	if taken, err := creds.HasClaudeAccount(name); err != nil {
		return err
	} else if taken && name != old {
		return fmt.Errorf("there is already a Claude Code account named %q: remove it first, or pick another name", name)
	}
	if err := s.claudeLoginFor(old, name); err != nil {
		return err
	}
	moved := false
	done, err := s.store.RenameClaudeAccount(r.Context(), old, name, func() error {
		if err := creds.RenameClaudeAccount(old, name); err != nil {
			return err
		}
		moved = true
		return nil
	})
	if err != nil {
		if moved {
			// The transaction didn't commit, so the token goes back to the
			// name the database still has.
			if undo := creds.RenameClaudeAccount(name, old); undo != nil {
				s.logf("renaming the Claude Code account %q back from %q: %v", old, name, undo)
			}
		}
		return err
	}
	s.logf("Renamed the Claude Code account %q to %q", old, name)
	s.last.forget(state.LastReadClaude(old))
	s.chat.RenameClaudeAccount(old, name)
	// Every project's chat brief may list the account by name, whether or not
	// the project picked it, so each lead gets its brief written again.
	if projects, err := s.store.Projects(r.Context()); err == nil {
		for _, p := range projects {
			if err := s.manager(nil).ReconfigureLead(r.Context(), p.Name); err != nil {
				s.logf("reconfiguring the %s chat: %v", p.Name, err)
			}
		}
	}
	for _, p := range done.Projects {
		s.events.publish(api.EventProject, api.ProjectChange{Name: p})
	}
	out := api.RenamedClaudeAccount{Old: old, Name: name, Projects: done.Projects, Agents: done.Agents}
	if out.Projects == nil {
		out.Projects = []string{}
	}
	if out.Agents == nil {
		out.Agents = []string{}
	}
	return writeJSON(w, http.StatusOK, out)
}

// claudeLoginFor refuses a rename while a login is running for either name:
// it would store its token under a name that has just been freed or taken.
func (s *Server) claudeLoginFor(names ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, login := range s.claudeLogins {
		if j, ok := s.jobs.get(id); ok && !j.snapshot().Done() && slices.Contains(names, login.account) {
			return fmt.Errorf("a Claude Code login for %q is running (job %s): finish it, or cancel it, before renaming", login.account, id)
		}
	}
	return nil
}

// groupFile is where the machine's groups are listed. A variable so tests can
// put a group this process isn't in somewhere harmless.
var groupFile = "/etc/group"

// joinedButInactive reports whether /etc/group lists user in group while this
// process doesn't have it: the user joined it after logging in.
func joinedButInactive(user, group string) bool {
	data, err := os.ReadFile(groupFile)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) != 4 || fields[0] != group || !slices.Contains(strings.Split(fields[3], ","), user) {
			continue
		}
		gid, err := strconv.Atoi(fields[2])
		if err != nil {
			return false
		}
		groups, _ := os.Getgroups()
		return !slices.Contains(groups, gid)
	}
	return false
}

func firstLine(err error) string {
	if err == nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	return line
}

func cmpOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// machineSetupChecks are setupStatus's checks of what agents' machines need
// here: Incus, the user mapping, the storage pool and the base image, which
// wanted is what the next build of would include. It says whether the image
// is built, and what it has.
func (s *Server) machineSetupChecks(ctx context.Context, wanted image.Components) (checks []api.SetupCheck, built bool, installed image.Installed, err error) {
	incusCheck, incusErr := s.incusSetupCheck(ctx)
	checks = append(checks, incusCheck)

	hostErr := image.CheckHost(s.cfg.User)
	host := api.SetupCheck{ID: "host", Title: "User mapping", Required: true, Status: api.SetupMissing, Detail: firstLine(hostErr), Fix: hostsetup.Command}
	if hostErr == nil {
		host.Status, host.Detail = api.SetupOK, "agents write files in their worktrees as you"
	}
	checks = append(checks, host)

	if incusErr == nil {
		checks = append(checks, s.storagePoolCheck(ctx))
	}

	// What the image really has differs from wanted after someone turns a
	// component on and hasn't rebuilt yet.
	installed, _ = image.InstalledBuild(ctx, s.cfg.Incus)
	built, _ = image.Ready(ctx, s.cfg.Incus)
	base, err := s.imageSetupCheck(ctx, incusErr == nil, built, installed, wanted)
	if err != nil {
		return nil, false, image.Installed{}, err
	}
	return append(checks, base), built, installed, nil
}
