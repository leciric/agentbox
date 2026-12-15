package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/codex"
	"agentbox/internal/credentials"
	"agentbox/internal/hostos"
	"agentbox/internal/opencode"
)

func newAuthCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Log agents in to Claude Code, Codex, OpenCode, Cursor, Gemini CLI and GitHub Copilot CLI",
		Long: `Agents use AgentBox's own logins, never your host's ~/.claude, ~/.codex,
~/.local/share/opencode or ~/.cursor. Sharing those directories would let an
agent change your host configuration.`,
	}
	cmd.AddCommand(newAuthClaudeCmd(a), newAuthCodexCmd(a), newAuthOpenCodeCmd(a), newAuthCursorCmd(a), newAuthGeminiCmd(a), newAuthCopilotCmd(a), newAuthGitHubCmd(a), newAuthStatusCmd(a))
	return cmd
}

func newAuthClaudeCmd(a *app) *cobra.Command {
	var fromStdin bool
	var account string
	cmd := &cobra.Command{
		Use:   "claude",
		Short: "Store a long-lived Claude Code token for agents",
		Long: `Runs 'claude setup-token' and keeps the token it mints, so there is nothing
to copy: open the page it prints, approve the login, and it saves itself. It
uses the Claude Code AgentBox installed for itself, and installs it if this
machine has none. With --token-stdin, reads a token from stdin instead.

Tokens are stored under a name, so this machine can hold several Anthropic
accounts: run this once per account, with --account. An agent uses its project's
account (agentbox claude-account), and otherwise the default one.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var token string
			if fromStdin {
				b, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return err
				}
				token = string(b)
			} else {
				t, err := setupToken(cmd, a)
				if err != nil {
					return err
				}
				token = t
			}
			creds := a.credentials()
			if account == "" {
				account = credentials.DefaultAccount
			}
			if err := creds.SaveClaudeToken(account, token); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Saved the Claude Code account %q for agents in %s\n", account, creds.ClaudeTokenPath(account))
			def, err := creds.DefaultClaudeAccount()
			if err != nil {
				return err
			}
			if def == account {
				_, _ = fmt.Fprintf(out, "Agents use it unless their project picks another one.\n")
			} else {
				_, _ = fmt.Fprintf(out, "Agents still use %q by default: change that with agentbox auth claude default %s, or give it to one project with agentbox claude-account <project> %s\n", def, account, account)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&fromStdin, "token-stdin", false, "read the token from stdin")
	cmd.Flags().StringVar(&account, "account", "", `store it under this name (default "`+credentials.DefaultAccount+`")`)
	cmd.AddCommand(newAuthClaudeListCmd(a), newAuthClaudeDefaultCmd(a), newAuthClaudeRenameCmd(a), newAuthClaudeRemoveCmd(a))
	return cmd
}

func newAuthClaudeListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the stored Claude Code accounts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			accounts, err := a.credentials().ClaudeAccounts()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(accounts) == 0 {
				_, _ = fmt.Fprintln(out, "No Claude Code accounts yet. Add one with: agentbox auth claude")
				return nil
			}
			w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
			_, _ = fmt.Fprintln(w, "ACCOUNT\tDEFAULT\tSAVED")
			for _, acc := range accounts {
				def := ""
				if acc.Default {
					def = "yes"
				}
				// A token stored before AgentBox recorded the date has none,
				// and the file's own timestamp isn't one: copying a
				// credentials directory rewrites it.
				saved := "unknown"
				if acc.SavedAtKnown {
					saved = acc.SavedAt.Local().Format(time.DateTime)
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", acc.Name, orDash(def), saved)
			}
			return w.Flush()
		},
	}
}

func newAuthClaudeDefaultCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "default <account>",
		Short: "Pick the Claude Code account agents use when their project doesn't name one",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.credentials().SetDefaultClaudeAccount(args[0]); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "New agents use the Claude Code account %q unless their project picks another one\n", args[0])
			return nil
		},
	}
}

func newAuthClaudeRenameCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "rename <account> <new-name>",
		Short: "Give a stored Claude Code account another name",
		Long: `Everything that names the account follows it: the machine's default, each
project's account and allowed accounts, each agent's account and each project
chat's, and its usage-limit reading. The token stays the same, so agents on
the account keep running without a restart. A name another account already
has is refused.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			got, err := c.RenameClaudeAccount(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Renamed the Claude Code account %q to %q\n", got.Old, got.Name)
			if len(got.Projects) > 0 {
				_, _ = fmt.Fprintf(out, "Projects carried over: %s\n", strings.Join(got.Projects, ", "))
			}
			if len(got.Agents) > 0 {
				_, _ = fmt.Fprintf(out, "Agents carried over: %s. They keep the same token, so none needs a restart.\n", strings.Join(got.Agents, ", "))
			}
			return nil
		},
	}
}

func newAuthClaudeRemoveCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <account>",
		Short: "Forget a stored Claude Code account",
		Long: `Agents that already have this account's token keep working with it:
the token was written into them when they were created.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			creds := a.credentials()
			if err := creds.RemoveClaudeAccount(args[0]); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Removed the Claude Code account %q\n", args[0])
			def, err := creds.DefaultClaudeAccount()
			if err != nil {
				return err
			}
			if def == "" {
				_, _ = fmt.Fprintln(out, "No accounts left: new Claude Code agents need one (agentbox auth claude)")
			} else {
				_, _ = fmt.Fprintf(out, "New agents now use %q by default. Projects that picked the removed account need another one: agentbox claude-account <project> <account>\n", def)
			}
			return nil
		},
	}
}

func newAuthCodexCmd(a *app) *cobra.Command {
	var apiKey, deviceAuth bool
	var account, from string
	cmd := &cobra.Command{
		Use:   "codex",
		Short: "Log agents in to Codex",
		Long: `Runs 'codex login' against a Codex home of AgentBox's own, so the login is
separate from your host's ~/.codex, and keeps it as a named account. New agents
get a copy of their project's account, or the default one.

It signs in with ChatGPT in your browser. In AgentBox's VM the Codex it runs is
AgentBox's own, the version agents run, downloaded the first time, and while it
waits your computer passes localhost:1455, where OpenAI's page sends you back
to, on to the VM: on Linux and a Mac AgentBox does, and on Windows WSL does.
If something on your computer holds that port (a Codex login of its own, say),
close it, or sign in with --device-auth instead: a one-time code entered on
OpenAI's page, which ChatGPT refuses until device code login is turned on in
its security settings, and which some workspaces don't allow.

--from imports a login Codex already made on this computer instead, from the
directory holding its auth.json (usually ~/.codex). Both then share one
ChatGPT session: signing out of one signs out the other.

Run it once per account, with --account, to keep several.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			creds := a.credentials()
			account = cmp.Or(account, credentials.DefaultAccount)
			if err := credentials.ValidateAccount(account); err != nil {
				return err
			}
			if from != "" {
				auth, err := codexAuthFrom(from)
				if err != nil {
					return err
				}
				if err := creds.SaveToolAccount(credentials.ToolCodex, "", account, auth); err != nil {
					return err
				}
				return savedToolAccount(cmd, a, credentials.ToolCodex, "", account)
			}
			login := codex.Login{Command: codex.Command, DeviceAuth: deviceAuth, Output: cmd.OutOrStdout()}
			if apiKey {
				login.APIKey = cmd.InOrStdin()
			}
			if hostos.InVM() {
				// The VM has no Codex of its own: AgentBox fetches the
				// version agents run, once.
				command, err := codex.Installer{Dir: a.paths.Tools()}.Ensure(cmd.Context(), func(s string) {
					_, _ = fmt.Fprintln(cmd.ErrOrStderr(), s)
				})
				if err != nil {
					return fmt.Errorf("logging agents in to Codex needs the Codex CLI: %w", err)
				}
				login.Command = command
				// There's no browser in the VM to open: Codex prints the
				// page, and the user opens it on their computer.
				login.Env = append(os.Environ(), "BROWSER=true")
				if !login.DeviceAuth && !apiKey {
					release, err := holdCodexCallback(cmd, a)
					if err != nil {
						return err
					}
					defer release()
				}
			} else if _, err := exec.LookPath(codex.Command); err != nil {
				return errors.New("logging agents in to Codex needs the Codex CLI on this machine, and it isn't installed: install it (npm install -g @openai/codex, or a release from https://github.com/openai/codex/releases), then run agentbox auth codex again")
			}
			if login.DeviceAuth && !apiKey {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), codex.DeviceAuthNote)
			}
			auth, err := login.Run(cmd.Context(), creds.Dir)
			if err != nil {
				return err
			}
			if err := creds.SaveToolAccount(credentials.ToolCodex, "", account, auth); err != nil {
				return err
			}
			return savedToolAccount(cmd, a, credentials.ToolCodex, "", account)
		},
	}
	cmd.Flags().BoolVar(&apiKey, "api-key-stdin", false, "read an OpenAI API key from stdin instead of logging in with ChatGPT")
	cmd.Flags().BoolVar(&deviceAuth, "device-auth", false, "sign in with a one-time code entered on OpenAI's page, for a browser that can't reach localhost:1455")
	cmd.Flags().StringVar(&from, "from", "", "import the login in this directory's auth.json (like ~/.codex) instead of logging in")
	cmd.Flags().StringVar(&account, "account", "", `store it under this name (default "`+credentials.DefaultAccount+`")`)
	cmd.MarkFlagsMutuallyExclusive("api-key-stdin", "device-auth", "from")
	addToolAccountCmds(cmd, a, credentials.ToolCodex)
	return cmd
}

// holdCodexCallback has the daemon ask the computer AgentBox's VM runs on to
// pass Codex's callback port on to the VM, and keeps it passed on until
// release. WSL2 needs nothing: Windows' localhost reaches the distro's.
func holdCodexCallback(cmd *cobra.Command, a *app) (release func(), err error) {
	if hostos.OS() == hostos.Windows {
		return func() {}, nil
	}
	hint := func(err error) error {
		return fmt.Errorf("%w.\n%s: agentbox auth codex --device-auth", err, codex.CallbackBusyHint)
	}
	c, err := a.client(cmd)
	if err != nil {
		return nil, hint(fmt.Errorf("the browser login needs AgentBox's daemon to pass port %d on from your computer: %w", api.CodexCallbackPort, err))
	}
	report, release, err := c.HoldLoginCallback(cmd.Context())
	if err != nil {
		return nil, hint(fmt.Errorf("passing port %d on from your computer for Codex's browser login: %w", api.CodexCallbackPort, err))
	}
	if !report.Listening {
		release()
		return nil, hint(fmt.Errorf("the browser login can't finish: %s", report.Error))
	}
	return release, nil
}

// codexAuthFrom is the auth.json in dir (or dir itself, when it names the
// file), checked to be a Codex login.
func codexAuthFrom(dir string) ([]byte, error) {
	path := dir
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		path = filepath.Join(dir, "auth.json")
	}
	auth, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("there is no Codex login at %s: log in with codex login on this computer first, or point --from at the directory holding auth.json", path)
		}
		return nil, err
	}
	var login struct {
		Key    *string         `json:"OPENAI_API_KEY"`
		Tokens json.RawMessage `json:"tokens"`
	}
	if err := json.Unmarshal(auth, &login); err != nil {
		return nil, fmt.Errorf("%s isn't a Codex login: %w", path, err)
	}
	if (login.Key == nil || *login.Key == "") && (len(login.Tokens) == 0 || string(login.Tokens) == "null") {
		return nil, fmt.Errorf("%s has neither a ChatGPT login nor an API key in it: log in with codex login on this computer first", path)
	}
	return auth, nil
}

// newAuthOpenCodeCmd logs agents in to OpenCode. OpenCode's logins are
// provider keys, all of them in one auth.json it reads from
// $XDG_DATA_HOME/opencode: the login runs with that variable, and the config
// one, pointing at directories of AgentBox's own (D6), so the host's own
// opencode.json — which may be written for the other release — is neither read
// nor rewritten. Each provider it wrote is kept as an account of that provider.
func newAuthOpenCodeCmd(a *app) *cobra.Command {
	var provider, method, account string
	var openCodeV2 bool
	cmd := &cobra.Command{
		Use:   "opencode",
		Short: "Log agents in to OpenCode",
		Long: `Runs 'opencode auth login' against a data and config directory of AgentBox's
own, so the login is separate from your host's ~/.local/share/opencode and
~/.config/opencode (whose opencode.json may belong to the other OpenCode
release), and keeps what it stores as a named account of that provider. The OpenCode it runs is AgentBox's
own, the version agents run, downloaded the first time: OpenCode 2 (when the
installation chose it) keeps credentials in its database, so they are read back
with its own 'auth export'.

The version is the installation's setting (Settings → Run OpenCode 2). Pass
--opencode2 to sign in to OpenCode 2 anyway, without moving the agents to it:
the account is stored the same way, and both versions can use it.

OpenCode's accounts are per provider: a project picks one for each provider
(the default otherwise), and an OpenCode agent gets all of them. Run this once
per account, with --account, to keep several for a provider.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			args := []string{"auth", "login"}
			if provider != "" {
				args = append(args, "--provider", provider)
			}
			if method != "" {
				args = append(args, "--method", method)
			}
			creds := a.credentials()
			account = cmp.Or(account, credentials.DefaultAccount)
			if err := credentials.ValidateAccount(account); err != nil {
				return err
			}
			if err := os.MkdirAll(creds.Dir, 0o700); err != nil {
				return err
			}
			// Which OpenCode this installation runs is the daemon's setting. It
			// is asked rather than guessed: the two write credentials in
			// different places, and a login captured in the wrong one is no use
			// to the agents. A daemon that isn't reachable leaves OpenCode 1,
			// which is what an installation that never chose runs.
			version := opencode.V1
			if settings, err := api.NewClient(a.paths.Socket()).Settings(cmd.Context()); err == nil {
				version = opencode.ReleaseOf(settings.OpenCodeVersion)
			}
			if openCodeV2 {
				version = opencode.V2
			}
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Signing in to OpenCode %s\n", version)
			if version == opencode.V2 {
				return openCode2Login(cmd, a, creds, provider, method, account)
			}
			dataHome, err := os.MkdirTemp(creds.Dir, ".opencode-login-")
			if err != nil {
				return err
			}
			defer func() { _ = os.RemoveAll(dataHome) }()
			if err := os.MkdirAll(filepath.Join(dataHome, "opencode"), 0o700); err != nil {
				return err
			}
			// The machine this runs on is the VM, which has no OpenCode of
			// its own: AgentBox fetches the version agents run, once.
			command, err := opencode.Installer{Dir: a.paths.Tools()}.Ensure(cmd.Context(), func(s string) {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), s)
			})
			if err != nil {
				return fmt.Errorf("logging agents in to OpenCode needs the OpenCode CLI: %w", err)
			}
			login := exec.CommandContext(cmd.Context(), command, args...)
			login.Env = opencode.HostEnv(dataHome, os.Environ())
			login.Stdin, login.Stdout, login.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
			if err := login.Run(); err != nil {
				return fmt.Errorf("opencode %s: %w", strings.Join(args, " "), err)
			}
			auth, err := os.ReadFile(filepath.Join(dataHome, "opencode", "auth.json"))
			if err != nil {
				return errors.New("opencode stored no provider login: run agentbox auth opencode again and finish the login")
			}
			providers, err := credentials.SplitOpenCodeAuth(auth)
			if err != nil {
				return err
			}
			if len(providers) == 0 {
				return errors.New("opencode stored no provider login: run agentbox auth opencode again and finish the login")
			}
			for _, p := range slices.Sorted(maps.Keys(providers)) {
				if err := creds.SaveToolAccount(credentials.ToolOpenCode, p, account, providers[p]); err != nil {
					return err
				}
				if err := savedToolAccount(cmd, a, credentials.ToolOpenCode, p, account); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", "provider id to log in to, skipping OpenCode's own list")
	cmd.Flags().StringVar(&method, "method", "", "login method, skipping OpenCode's own list")
	cmd.Flags().BoolVar(&openCodeV2, "opencode2", false, "sign in to OpenCode 2 even when the installation runs OpenCode 1")
	cmd.Flags().StringVar(&account, "account", "", `store it under this name (default "`+credentials.DefaultAccount+`")`)
	addToolAccountCmds(cmd, a, credentials.ToolOpenCode)
	return cmd
}

// openCode2Login runs OpenCode 2's own login against a data home of AgentBox's
// own, then asks it to export what it stored. OpenCode 2 keeps credentials in a
// database rather than an auth.json, so this is the only way to read them back;
// the entry it exports is the same shape AgentBox stores for OpenCode 1.
func openCode2Login(cmd *cobra.Command, a *app, creds credentials.Store, provider, method, account string) error {
	m := &agent.Manager{Paths: a.paths}
	command, err := m.EnsureOpenCode2(cmd.Context(), func(s string) {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), s)
	})
	if err != nil {
		return fmt.Errorf("logging agents in to OpenCode 2 needs its CLI: %w", err)
	}
	dataHome, err := os.MkdirTemp(creds.Dir, ".opencode2-login-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dataHome) }()
	if err := os.MkdirAll(filepath.Join(dataHome, "opencode"), 0o700); err != nil {
		return err
	}
	args := []string{"auth", "login", "--standalone"}
	if method != "" {
		args = append(args, "--method", method)
	}
	if provider != "" {
		args = append(args, provider)
	}
	login := exec.CommandContext(cmd.Context(), command, args...)
	login.Env = opencode.HostEnv(dataHome, os.Environ())
	login.Stdin, login.Stdout, login.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	if err := login.Run(); err != nil {
		return fmt.Errorf("opencode %s: %w", strings.Join(args, " "), err)
	}
	export, err := opencode.Export(cmd.Context(), command, dataHome)
	if err != nil {
		return err
	}
	providers, err := credentials.SplitOpenCodeExport(export)
	if err != nil {
		return err
	}
	if len(providers) == 0 {
		return errors.New("opencode stored no provider login: run agentbox auth opencode again and finish the login")
	}
	for _, p := range slices.Sorted(maps.Keys(providers)) {
		if err := creds.SaveToolAccount(credentials.ToolOpenCode, p, account, providers[p]); err != nil {
			return err
		}
		if err := savedToolAccount(cmd, a, credentials.ToolOpenCode, p, account); err != nil {
			return err
		}
	}
	return nil
}

func newAuthStatusCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show which agent logins are configured",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			creds := a.credentials()
			accounts, err := creds.ClaudeAccounts()
			if err != nil {
				return err
			}
			claude := "not configured (run: agentbox auth claude)"
			tools := map[string][]credentials.ToolAccount{}
			for _, tool := range credentials.AccountTools {
				if tools[tool], err = creds.ToolAccounts(tool); err != nil {
					return err
				}
			}
			if len(accounts) > 0 {
				names := make([]string, 0, len(accounts))
				for _, acc := range accounts {
					if acc.Default {
						names = append(names, acc.Name+" (default)")
						continue
					}
					names = append(names, acc.Name)
				}
				claude = fmt.Sprintf("%d account(s): %s", len(accounts), strings.Join(names, ", "))
			}
			ghAccounts, err := creds.GitHubAccounts()
			if err != nil {
				return err
			}
			gh := "not configured (run: agentbox auth github)"
			if len(ghAccounts) > 0 {
				names := make([]string, 0, len(ghAccounts))
				for _, acc := range ghAccounts {
					if acc.Default {
						names = append(names, acc.Name+" (default)")
						continue
					}
					names = append(names, acc.Name)
				}
				gh = fmt.Sprintf("%d account(s): %s", len(ghAccounts), strings.Join(names, ", "))
			}
			// What Anthropic makes of each stored token. An answer stands for
			// an hour and is shared with the daemon, so asking twice in a row
			// costs one round trip.
			checked := checkClaudeAccounts(cmd.Context(), creds, accounts)
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 3, ' ', 0)
			_, _ = fmt.Fprintf(w, "Claude Code\t%s\n", claude)
			for _, acc := range accounts {
				_, _ = fmt.Fprintf(w, "  %s\t%s\n", acc.Name, claudeAccountStatus(acc, checked[acc.Name]))
			}
			for _, tool := range credentials.AccountTools {
				name := credentials.ToolName(tool)
				if tool == credentials.ToolCopilot {
					name = "Copilot CLI" // as wide as the others
				}
				if len(tools[tool]) == 0 {
					_, _ = fmt.Fprintf(w, "%s\tnot configured (run: agentbox auth %s)\n", name, tool)
					continue
				}
				_, _ = fmt.Fprintf(w, "%s\t%d account(s)\n", name, len(tools[tool]))
				for _, acc := range tools[tool] {
					_, _ = fmt.Fprintf(w, "  %s\t%s\n", toolAccountLabel(acc), toolAccountStatus(acc))
				}
			}
			_, _ = fmt.Fprintf(w, "GitHub\t%s\n", gh)
			return w.Flush()
		},
	}
}

// checkClaudeAccounts asks Anthropic about every stored token, all at once so
// several accounts cost one wait rather than one each.
func checkClaudeAccounts(ctx context.Context, creds credentials.Store, accounts []credentials.ClaudeAccount) map[string]credentials.Validity {
	out := make(map[string]credentials.Validity, len(accounts))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, acc := range accounts {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			v, err := creds.CheckClaudeAccount(ctx, name)
			if err != nil {
				v = credentials.Validity{Detail: err.Error()}
			}
			mu.Lock()
			defer mu.Unlock()
			out[name] = v
		}(acc.Name)
	}
	wg.Wait()
	return out
}

// claudeAccountStatus is the line under a Claude Code account: whether
// Anthropic still takes its token, when it was stored, and what to do when it
// is dead. A token nobody could check is never called dead — an offline
// machine mustn't read as a revoked login.
func claudeAccountStatus(acc credentials.ClaudeAccount, v credentials.Validity) string {
	saved := "saved on an unknown date"
	if acc.SavedAtKnown {
		saved = "saved " + acc.SavedAt.Format(time.DateOnly)
	}
	switch v.State {
	case credentials.TokenValid:
		return "valid, " + saved
	case credentials.TokenRejected:
		login := "agentbox auth claude"
		if acc.Name != credentials.DefaultAccount {
			login += " --account " + acc.Name
		}
		return fmt.Sprintf("rejected, run %s (%s)", login, saved)
	default:
		// Whatever went wrong — no connection, a rate limit, an outage — says
		// nothing about the token, and the daemon's log has the detail.
		if v.Detail != "" {
			return "couldn't be checked, " + saved
		}
		return "not checked yet, " + saved
	}
}

func readSecret(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("stdin is not a terminal: use --token-stdin")
	}
	fmt.Fprint(os.Stderr, prompt)
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return string(b), err
}

// newAuthGitHubCmd stores a GitHub token for agents, so `gh` and the GitHub
// API work inside them and AgentBox can show each agent's pull request.
func newAuthGitHubCmd(a *app) *cobra.Command {
	var fromStdin bool
	var account string
	cmd := &cobra.Command{
		Use:   "github",
		Short: "Store a GitHub token for agents",
		Long: `Stores a GitHub token for agents, as GH_TOKEN and GITHUB_TOKEN, so 'gh' and
the GitHub API work inside them without logging in. AgentBox also uses it to
show which pull request each agent's branch has, and whether its checks pass.

Without --token-stdin, it signs in with the code 'gh auth login' gives, gh
run where the daemon runs: it prints the code and opens
github.com/login/device, where you enter it, in any browser. No token is
needed, and no app of your own on GitHub. With --token-stdin, it reads a
token from stdin instead, for an organization that blocks OAuth apps. A token
is checked against GitHub before it is stored.

Tokens are stored under a name, so this machine can hold several GitHub
accounts: run this once per account, with --account. A project picks which
one its agents use (agentbox github-account), and otherwise the default one.
Agents are told to read pull requests, not to push or merge.`,
		Example: `  agentbox auth github
  gh auth token | agentbox auth github --token-stdin
  agentbox auth github --account work
  agentbox auth github rename default personal
  agentbox auth github remove personal`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			var user string
			if fromStdin {
				token, err := githubTokenFromStdin(cmd)
				if err != nil {
					return err
				}
				if user, err = c.SaveGitHubToken(cmd.Context(), account, token); err != nil {
					return err
				}
			} else if user, err = githubDeviceLogin(cmd, c, account); err != nil {
				return err
			}
			if account == "" {
				account = credentials.DefaultAccount
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Saved the GitHub account %q for agents, as %s\n", account, user)
			def, err := defaultGitHubAccountName(cmd, c)
			if err != nil {
				return err
			}
			if def == account {
				_, _ = fmt.Fprintln(out, "Agents use it unless their project picks another one.")
			} else {
				_, _ = fmt.Fprintf(out, "Agents still use %q by default: change that with agentbox auth github default %s, or give it to one project with agentbox github-account <project> %s\n", def, account, account)
			}
			_, _ = fmt.Fprintln(out, "They are told to read pull requests, not to push or merge.")
			return nil
		},
	}
	cmd.Flags().BoolVar(&fromStdin, "token-stdin", false, "read a token from stdin instead of signing in with the browser")
	cmd.Flags().StringVar(&account, "account", "", `store it under this name (default "`+credentials.DefaultAccount+`")`)
	cmd.AddCommand(newAuthGitHubListCmd(a), newAuthGitHubDefaultCmd(a), newAuthGitHubRenameCmd(a), newAuthGitHubRemoveCmd(a))
	return cmd
}

func newAuthGitHubListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the stored GitHub accounts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			accounts, err := a.credentials().GitHubAccounts()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(accounts) == 0 {
				_, _ = fmt.Fprintln(out, "No GitHub accounts yet. Add one with: agentbox auth github")
				return nil
			}
			w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
			_, _ = fmt.Fprintln(w, "ACCOUNT\tDEFAULT\tSAVED")
			for _, acc := range accounts {
				def := ""
				if acc.Default {
					def = "yes"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", acc.Name, orDash(def), acc.SavedAt.Local().Format(time.DateTime))
			}
			return w.Flush()
		},
	}
}

func newAuthGitHubDefaultCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "default <account>",
		Short: "Pick the GitHub account agents use when their project doesn't name one",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if err := c.SetDefaultGitHubAccount(cmd.Context(), args[0]); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "New agents use the GitHub account %q unless their project picks another one\n", args[0])
			return nil
		},
	}
}

// defaultGitHubAccountName is the account new agents get when nothing else names one.
func defaultGitHubAccountName(cmd *cobra.Command, c *api.Client) (string, error) {
	auth, err := c.Auth(cmd.Context())
	if err != nil {
		return "", err
	}
	for _, acc := range auth.GitHubAccounts {
		if acc.Default {
			return acc.Name, nil
		}
	}
	return "", nil
}

// githubToken reads the token from stdin, or borrows the one the host's gh has.
func githubTokenFromStdin(cmd *cobra.Command) (string, error) {
	data, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", errors.New("no token on stdin")
	}
	return token, nil
}

// githubDeviceLogin signs in with the daemon's gh and returns whose
// account it was: it prints the code, opens the page to enter it on, and
// waits. Interrupting it cancels the sign-in, so the daemon stops polling.
func githubDeviceLogin(cmd *cobra.Command, c *api.Client, account string) (string, error) {
	ctx := cmd.Context()
	job, err := c.StartGitHubLogin(ctx, account)
	if err != nil {
		return "", err
	}
	out := cmd.ErrOrStderr()
	shown := false
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		login, err := c.GitHubLogin(ctx, job.ID)
		if ctx.Err() != nil {
			cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			_, _ = c.CancelJob(cancelCtx, job.ID)
			cancel()
			return "", ctx.Err()
		}
		if err != nil {
			return "", err
		}
		if !shown && login.UserCode != "" {
			shown = true
			_, _ = fmt.Fprintf(out, "\nEnter this code on GitHub:\n\n    %s\n\nat %s (opening it in your browser)\n\nWaiting for you to enter it…\n", login.UserCode, login.VerificationURI)
			openBrowser(cmd, login.VerificationURI)
		}
		switch login.Status {
		case api.JobSucceeded:
			return login.User, nil
		case api.JobCancelled:
			return "", errors.New("the GitHub sign-in was cancelled")
		case api.JobFailed:
			switch login.Outcome {
			case api.GitHubLoginExpired:
				return "", errors.New("the code expired before it was entered: run agentbox auth github again for a new one")
			case api.GitHubLoginDenied:
				return "", errors.New("the sign-in was denied on GitHub: run agentbox auth github again, or pipe a token in with --token-stdin")
			}
			return "", errors.New(login.Error)
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
		}
	}
}

func newAuthGitHubRenameCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "rename <account> <new-name>",
		Short: "Give a stored GitHub account another name",
		Long: `Everything that names the account follows it: the machine's default, each
project's account and each agent's. The token stays the same, so agents that
hold it keep running without a restart. A name another account already has is
refused.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			got, err := c.RenameGitHubAccount(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Renamed the GitHub account %q to %q\n", got.Old, got.Name)
			if len(got.Projects) > 0 {
				_, _ = fmt.Fprintf(out, "Projects carried over: %s\n", strings.Join(got.Projects, ", "))
			}
			if len(got.Agents) > 0 {
				_, _ = fmt.Fprintf(out, "Agents carried over: %s. They keep the same token, so none needs a restart.\n", strings.Join(got.Agents, ", "))
			}
			return nil
		},
	}
}

func newAuthGitHubRemoveCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <account>",
		Short: "Forget a stored GitHub account",
		Long: `Agents that already have this account's token keep working with it:
the token was written into them when they were created.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if err := c.RemoveGitHubAccount(cmd.Context(), args[0]); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Removed the GitHub account %q\n", args[0])
			def, err := defaultGitHubAccountName(cmd, c)
			if err != nil {
				return err
			}
			if def == "" {
				_, _ = fmt.Fprintln(out, "No GitHub accounts left for agents.")
			} else {
				_, _ = fmt.Fprintf(out, "New agents now use %q by default. Projects that picked the removed account need another one: agentbox github-account <project> <account>\n", def)
			}
			return nil
		},
	}
}
