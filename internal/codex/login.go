package codex

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// What `codex login` does, found by running Codex 0.155.0:
//
//   - With no flags it starts a server on localhost:1455 for the OAuth
//     callback, tries to open a browser, and prints the sign-in URL under "If
//     your browser did not open, navigate to this URL". Approving the page
//     finishes the login, but only when the browser can reach that port on
//     the machine Codex runs on: from AgentBox's VM, the host's browser is
//     refused (seen on a Linux host's VM).
//     AgentBox's VM gets that port passed on from the user's computer while
//     the login runs (internal/daemon/logincallback.go), and WSL2 shares
//     Windows' localhost already, so this is how AgentBox logs in.
//   - With --device-auth it starts no server: it prints a page
//     (https://auth.openai.com/codex/device) and a one-time code, like
//     1GGO-D7PWF, to enter there, and polls until it has been. That works
//     wherever the browser is.
//   - With --with-api-key it reads a key from stdin and stores it with nothing
//     checked online.
//   - None of them needs a terminal, and each writes auth.json into
//     $CODEX_HOME, which must exist, and nothing else worth keeping.

// DeviceAuthNote is what a device-code login says before it starts: ChatGPT
// refuses one until it is allowed for the account.
const DeviceAuthNote = "Signing in with a one-time code. If ChatGPT refuses it, turn on device code login for Codex in ChatGPT's security settings, then run this again."

// CallbackBusyHint is what to do when the browser login's callback port,
// 1455, can't be passed on from the user's computer to AgentBox's VM.
const CallbackBusyHint = "Close what holds it (often a Codex login started on your computer itself) and try again, or sign in with a one-time code instead"

// LoginTimeout is how long a login waits for the page to be approved before
// giving up, so a tab closed and forgotten doesn't leave a Codex running.
// Codex's own device codes expire after 15 minutes.
const LoginTimeout = 16 * time.Minute

// Login says how to run `codex login`.
type Login struct {
	Command string // the Codex CLI, from Installer.Ensure
	// DeviceAuth logs in with a one-time code entered on OpenAI's page, for a
	// browser that can't reach this machine's localhost:1455. Some ChatGPT
	// workspaces don't allow it.
	DeviceAuth bool
	// APIKey, when set, is read for an OpenAI API key instead of logging in
	// with ChatGPT.
	APIKey io.Reader
	// Env is the environment Codex runs with, CODEX_HOME aside; nil is this
	// process's.
	Env []string
	// Output gets what Codex prints, as it prints it; nil drops it.
	Output io.Writer
	// Page is called once Codex has said where to sign in: the page to open
	// and, with DeviceAuth, the code to enter there.
	Page func(url, code string)
}

var (
	urlPattern = regexp.MustCompile(`https://[^\s\x1b]+`)
	// codePattern is a device code: two groups of capitals and digits.
	codePattern = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4,6}\b`)
	ansiPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
)

// Run runs the login against a CODEX_HOME of its own, under dir, so it never
// touches the user's ~/.codex, and returns the auth.json it wrote for the
// caller to store.
func (l Login) Run(ctx context.Context, dir string) ([]byte, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	home, err := os.MkdirTemp(dir, ".codex-login-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(home) }()

	args := l.Args()
	ctx, cancel := context.WithTimeout(ctx, LoginTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, l.Command, args...)
	env := l.Env
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = append(withoutVars(env, "CODEX_HOME"), "CODEX_HOME="+home)
	cmd.Stdin = l.APIKey
	r, w := io.Pipe()
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("there is no Codex CLI at %s", l.Command)
		}
		return nil, err
	}
	var tail lastLines
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		l.watch(r, &tail)
	}()
	err = cmd.Wait()
	_ = w.Close()
	wg.Wait()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("the Codex login wasn't approved within %s: start it again", LoginTimeout)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("codex %s: %w%s", strings.Join(args, " "), err, tail.String())
	}
	auth, err := os.ReadFile(filepath.Join(home, "auth.json"))
	if err != nil {
		return nil, fmt.Errorf("codex stored no login: start it again and finish it (%w)", err)
	}
	return auth, nil
}

// Args are the arguments `codex` runs with.
func (l Login) Args() []string {
	switch {
	case l.APIKey != nil:
		return []string{"login", "--with-api-key"}
	case l.DeviceAuth:
		return []string{"login", "--device-auth"}
	}
	return []string{"login"}
}

// watch copies Codex's output to l.Output and reads the page and code out of
// it, reporting them once, as soon as both are there.
func (l Login) watch(r io.Reader, tail *lastLines) {
	var url, code string
	reported := false
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			if l.Output != nil {
				_, _ = io.WriteString(l.Output, line)
			}
			plain := strings.TrimSpace(ansiPattern.ReplaceAllString(line, ""))
			tail.add(plain)
			if url == "" {
				url = urlPattern.FindString(plain)
			}
			if l.DeviceAuth && code == "" {
				code = codePattern.FindString(plain)
			}
			if !reported && url != "" && (code != "" || !l.DeviceAuth) && l.Page != nil && l.APIKey == nil {
				reported = true
				l.Page(url, code)
			}
		}
		if err != nil {
			_, _ = io.Copy(io.Discard, r)
			return
		}
	}
}

// lastLines keeps the end of Codex's output, for the error when it fails.
type lastLines struct{ lines []string }

func (t *lastLines) add(line string) {
	if line == "" {
		return
	}
	t.lines = append(t.lines, line)
	if len(t.lines) > 4 {
		t.lines = t.lines[1:]
	}
}

func (t *lastLines) String() string {
	if len(t.lines) == 0 {
		return ""
	}
	return ": " + strings.Join(t.lines, " / ")
}

func withoutVars(env []string, names ...string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, n := range names {
			drop = drop || name == n
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return out
}
