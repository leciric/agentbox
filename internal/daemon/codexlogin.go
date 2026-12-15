package daemon

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"

	"agentbox/internal/api"
	"agentbox/internal/codex"
	"agentbox/internal/credentials"
)

// codexLogin is one in-app `codex login` run: what the app shows while it
// waits.
type codexLogin struct {
	account    string
	deviceAuth bool

	mu   sync.Mutex
	url  string
	code string
}

func (l *codexLogin) setPage(url, code string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.url, l.code = url, code
}

func (l *codexLogin) page() (url, code string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.url, l.code
}

// startCodexLogin runs `codex login` on this machine and stores the login it
// writes, so signing agents in to Codex with ChatGPT needs no terminal. The
// machine is the VM wherever AgentBox runs in one, which has no Codex: the
// pinned one is downloaded first (codex.Installer). It waits for a browser,
// so it is a job the app follows, and can cancel.
func (s *Server) startCodexLogin(w http.ResponseWriter, r *http.Request) error {
	var req api.CodexLoginRequest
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
	login := &codexLogin{account: account, deviceAuth: req.DeviceAuth}
	s.mu.Lock()
	defer s.mu.Unlock()
	// One at a time: the browser login listens on a fixed port, 1455, which
	// a second one couldn't have.
	for id := range s.codexLogins {
		if j, ok := s.jobs.get(id); ok && !j.snapshot().Done() {
			return fmt.Errorf("a Codex login is already running (job %s): finish it, or cancel it, before starting another", id)
		}
		delete(s.codexLogins, id)
	}
	registered := make(chan struct{})
	j, err := s.jobs.start("codex-login", account, func(ctx context.Context, log io.Writer) (any, error) {
		<-registered
		return s.runCodexLogin(ctx, log, login)
	})
	if err != nil {
		return err
	}
	s.codexLogins[j.snapshot().ID] = login
	close(registered)
	return writeJSON(w, http.StatusAccepted, j.snapshot())
}

func (s *Server) runCodexLogin(ctx context.Context, log io.Writer, login *codexLogin) (any, error) {
	status := func(detail string) { _, _ = fmt.Fprintf(log, "==> %s\n", detail) }
	status("Logging in to Codex as the account " + login.account)
	m := s.manager(log)
	command, err := codex.Installer{Dir: m.Paths.Tools()}.Ensure(ctx, status)
	if err != nil {
		return nil, fmt.Errorf("logging agents in to Codex needs the Codex CLI: %w", err)
	}
	// Codex's browser login comes back to a server on this machine's
	// localhost, 127.0.0.1:1455. In AgentBox's VM the computer it runs on
	// passes that port on for as long as the login runs (logincallback.go),
	// and once it has opened it there Codex can start. Codex mustn't open a
	// browser itself: the app opens the page.
	device := login.deviceAuth
	if device {
		status(codex.DeviceAuthNote)
	} else {
		release, err := s.openLoginCallback(ctx)
		if err != nil {
			return nil, fmt.Errorf("%w. %s", err, codex.CallbackBusyHint)
		}
		defer release()
	}
	auth, err := codex.Login{
		Command:    command,
		DeviceAuth: device,
		Env:        append(codexLoginEnv(), "BROWSER=true"),
		Page: func(url, code string) {
			login.setPage(url, code)
			if device {
				status("Waiting for you to enter the code " + code + " at " + url)
			} else {
				status("Waiting for you to approve the login in your browser")
			}
		},
	}.Run(ctx, m.Creds.Dir)
	if err != nil {
		return nil, err
	}
	status("Saving the login for agents")
	if err := m.Creds.SaveToolAccount(credentials.ToolCodex, "", login.account, auth); err != nil {
		return nil, err
	}
	return map[string]string{"account": login.account}, nil
}

// codexLoginEnv is the daemon's environment for a login, less what would
// point Codex at another login or open a browser.
func codexLoginEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "BROWSER", "OPENAI_API_KEY", "CODEX_API_KEY":
			continue
		}
		env = append(env, kv)
	}
	return env
}

// codexLoginStatus is what the app polls while a login runs: the job's status,
// and the page to open.
func (s *Server) codexLoginStatus(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("job")
	info, _, err := s.jobs.lookup(r.Context(), id)
	if err != nil {
		return err
	}
	out := api.CodexLogin{Job: info.ID, Account: info.Target, Status: info.Status, Error: info.Error}
	s.mu.Lock()
	login := s.codexLogins[id]
	s.mu.Unlock()
	if login != nil {
		out.Account = login.account
		out.URL, out.Code = login.page()
	}
	return writeJSON(w, http.StatusOK, out)
}
