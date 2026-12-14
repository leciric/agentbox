package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/codex"
	"agentbox/internal/credentials"
)

// fakeCodex stands in for `codex login`: it prints the page and, with
// --device-auth, the code, as Codex 0.155.0 does, waits to be approved (a file
// appearing), and writes its login into $CODEX_HOME.
const fakeCodex = `#!/bin/sh
test "$1" = login || { echo "unexpected: $*" >&2; exit 2; }
test -n "$OPENAI_API_KEY" && { echo "the daemon's own key leaked in" >&2; exit 4; }
echo "$@" > "$AGENTBOX_TEST_OUT/args"
if [ "$2" = --device-auth ]; then
  printf '1. Open this link in your browser and sign in to your account\n   \033[94mhttps://auth.openai.com/codex/device\033[0m\n'
  printf '2. Enter this one-time code \033[90m(expires in 15 minutes)\033[0m\n   \033[94m1GGO-D7PWF\033[0m\n'
else
  echo 'Starting local login server on http://localhost:1455.'
  echo 'If your browser did not open, navigate to this URL to authenticate:'
  echo
  echo 'https://auth.openai.com/oauth/authorize?response_type=code&state=x'
fi
while [ ! -e "$AGENTBOX_TEST_OUT/approved" ]; do sleep 0.05; done
printf '{"auth_mode":"chatgpt","tokens":{"account_id":"a"}}' > "$CODEX_HOME/auth.json"
echo 'Successfully logged in'
`

func installFakeCodex(t *testing.T, d testDaemon) string {
	t.Helper()
	out := t.TempDir()
	own := codex.Installer{Dir: d.paths.Tools()}.Path()
	if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte(strings.ReplaceAll(fakeCodex, "$AGENTBOX_TEST_OUT", out)), 0o755); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestCodexLoginAPI drives a login the way Settings → Accounts does: start it,
// take the page (and code) to sign in with, approve it, and find the login
// stored as a Codex account. In a Linux host's VM the browser can't reach
// Codex's callback, so the login is by device code there. Nothing here talks
// to OpenAI.
func TestCodexLoginAPI(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name               string
		unreachable        bool
		wantArgs, wantURL  string
		wantCode, wantAcct string
	}{
		{"vm", true, "login --device-auth", "https://auth.openai.com/codex/device", "1GGO-D7PWF", "work"},
		{"browser", false, "login", "https://auth.openai.com/oauth/authorize?response_type=code&state=x", "", credentials.DefaultAccount},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{loginCallbackUnreachable: tc.unreachable})
			ctx := context.Background()
			out := installFakeCodex(t, d)

			account := tc.wantAcct
			if account == credentials.DefaultAccount {
				account = ""
			}
			job, err := d.client.StartCodexLogin(ctx, api.CodexLoginRequest{Account: account})
			if err != nil {
				t.Fatal(err)
			}
			if job.Kind != "codex-login" || job.Target != tc.wantAcct {
				t.Errorf("StartCodexLogin() = %+v", job)
			}
			if _, err := d.client.StartCodexLogin(ctx, api.CodexLoginRequest{}); err == nil || !strings.Contains(err.Error(), "already running") {
				t.Errorf("a second login while one runs = %v, want it refused", err)
			}
			var login api.CodexLogin
			waitFor(t, "the page to sign in on", func() bool {
				login, _ = d.client.CodexLogin(ctx, job.ID)
				return login.URL != ""
			})
			if login.URL != tc.wantURL || login.Code != tc.wantCode || login.Status != api.JobRunning {
				t.Errorf("CodexLogin() = %+v", login)
			}
			if err := os.WriteFile(filepath.Join(out, "approved"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the login to finish", func() bool {
				login, _ = d.client.CodexLogin(ctx, job.ID)
				return login.Status != api.JobRunning
			})
			if login.Status != api.JobSucceeded {
				t.Fatalf("CodexLogin() = %+v", login)
			}
			if args, _ := os.ReadFile(filepath.Join(out, "args")); strings.TrimSpace(string(args)) != tc.wantArgs {
				t.Errorf("ran codex %q, want %q", args, tc.wantArgs)
			}
			auth, err := d.client.Auth(ctx)
			if err != nil || len(auth.CodexAccounts) != 1 || auth.CodexAccounts[0].Name != tc.wantAcct {
				t.Errorf("Auth() = %+v, %v", auth.CodexAccounts, err)
			}
		})
	}
}
