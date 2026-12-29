// Package gitsafe runs git in a repository an agent can write to, without
// letting that repository make git run a command.
//
// An agent's machine has its project's .git read-write: it commits, fetches
// and pushes there. Much of git's config names a program for git to run —
// core.fsmonitor, a filter driver, core.sshCommand, a credential helper — and
// so do hooks, so anything that could write .git/config or .git/hooks could
// run a command as whoever runs git next in that repository. AgentBox's daemon
// runs git there all the time (status, diffs, snapshots, fetches), so every
// git it runs in a project goes through Command, which:
//
//   - turns off, with -c (and --no-ext-diff), every setting that runs a
//     command whatever the repository says: hooks, fsmonitor, external
//     diffs, signing and signature checks, the alternate-refs command,
//     protocols other than file, git, ssh and http(s) (ext:: and remote
//     helpers), submodule recursion;
//   - for the settings whose name the repository chooses (filter.<driver>.*,
//     diff.<driver>.textconv, credential.<url>.helper, protocol.<x>.allow …)
//     or whose value the user may need (core.sshCommand, credential.helper),
//     reads the config first and sets each one the repository or a worktree
//     sets back to what the user's own (system and global) config says, or to
//     nothing. That costs one `git config` per call, so it is skipped for the
//     subcommands that never run any of them (Safe).
//
// It also keeps every command but gc from starting git's automatic clean-up
// (noCleanup).
//
// remote.<name>.uploadpack and receivepack keep their first value, so no -c
// undoes them: a fetch or push passes UploadPack or ReceivePack, and
// --end-of-options before a remote that came from config. The -c settings
// reach any git that git starts, as GIT_CONFIG_PARAMETERS.
//
// What it can't do: an agent rewriting the config between the read and the
// run could slip a driver in (which is why an agent's machine has .git/config
// read-only), and a submodule's own config isn't read.
package gitsafe

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
)

// fixed is set on every call, whatever the config says.
var fixed = []string{
	"core.fsmonitor=false",
	"core.hooksPath=/dev/null",
	"core.alternateRefsCommand=",
	"commit.gpgSign=false",
	"tag.gpgSign=false",
	"merge.verifySignatures=false",
	"log.showSignature=false",
	"fetch.recurseSubmodules=false",
	"submodule.recurse=false",
	// ext:: runs any command, and <helper>:: runs git-remote-<helper>.
	"protocol.allow=never",
	"protocol.ext.allow=never",
	"protocol.file.allow=always",
	"protocol.git.allow=always",
	"protocol.ssh.allow=always",
	"protocol.http.allow=always",
	"protocol.https.allow=always",
}

// noCleanup keeps a command from starting git's background clean-up: after a
// fetch or a merge it can repack the whole repository while agents build. It
// is for the one command, never written to a config. gc goes without it, since
// with gc.auto=0 `gc --auto` does nothing: AgentBox runs that one on purpose
// (gitrepo.Repo.GCAuto).
var noCleanup = []string{"gc.auto=0", "maintenance.auto=false"}

var allowed = map[string]bool{}

func init() {
	for _, kv := range fixed {
		if k, v, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "protocol.") && v == "always" {
			allowed[k] = true
		}
	}
}

// UploadPack and ReceivePack go in a fetch's and a push's arguments, since
// a repository's remote.<name>.uploadpack beats any -c.
const (
	UploadPack  = "--upload-pack=git-upload-pack"
	ReceivePack = "--receive-pack=git-receive-pack"
)

// fixedEnv beats config for the programs git would otherwise take from it.
var fixedEnv = []string{
	"GIT_EDITOR=true",
	"GIT_SEQUENCE_EDITOR=true",
	"GIT_PAGER=cat",
	"GIT_TERMINAL_PROMPT=0",
}

// Safe are the subcommands that run no program named by config beyond what
// fixed turns off, so Command doesn't read the config before them: they deal
// in refs and objects, never in the index or the files. (Even write-tree can
// run a clean filter.)
var Safe = map[string]bool{
	"rev-parse": true, "rev-list": true, "for-each-ref": true, "show-ref": true,
	"symbolic-ref": true, "update-ref": true, "merge-base": true, "cat-file": true,
	"ls-tree": true, "commit-tree": true,
	"config": true, "remote": true, "branch": true, "init": true, "clone": true,
	"check-ref-format": true,
}

// Command is git run in dir (as -C dir) with args, which can't be made to run
// a command by the repository's config or hooks. Its Env is set: append to it.
func Command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	pre := []string{"-C", dir}
	for _, kv := range fixed {
		pre = append(pre, "-c", kv)
	}
	env := append(os.Environ(), fixedEnv...)
	sub, at := subcommand(args)
	if sub != "gc" {
		for _, kv := range noCleanup {
			pre = append(pre, "-c", kv)
		}
	}
	if extDiff[sub] {
		// An empty diff.external isn't none: git would run "". This also
		// covers diff.<driver>.command.
		args = append(append(append([]string{}, args[:at+1]...), "--no-ext-diff"), args[at+1:]...)
	}
	if !Safe[sub] {
		overrides, extra := neutralize(ctx, dir)
		for _, kv := range overrides {
			pre = append(pre, "-c", kv)
		}
		env = append(env, extra...)
	}
	cmd := exec.CommandContext(ctx, "git", append(pre, args...)...)
	cmd.Env = env
	return cmd
}

// extDiff are the subcommands that run diff.external.
var extDiff = map[string]bool{"diff": true, "log": true, "show": true, "whatchanged": true}

// Subcommand is git's subcommand in args, past the options before it.
func Subcommand(args []string) string {
	sub, _ := subcommand(args)
	return sub
}

func subcommand(args []string) (string, int) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-c" || a == "-C":
			i++
		case !strings.HasPrefix(a, "-"):
			return a, i
		}
	}
	return "", -1
}

type entry struct{ scope, key, value string }

// neutralize reads dir's config and answers the -c settings, and the
// environment, that undo every command-running setting the repository or a
// worktree makes.
func neutralize(ctx context.Context, dir string) (overrides, env []string) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "config", "--list", "--show-scope", "--includes", "-z")
	cmd.Env = append(os.Environ(), fixedEnv...)
	out, err := cmd.Output()
	if err != nil {
		// Not a repository (yet), or a config git can't parse, which the
		// command itself will then refuse too.
		return nil, nil
	}
	return neutralizeEntries(parse(out))
}

func parse(out []byte) []entry {
	var entries []entry
	fields := bytes.Split(out, []byte{0})
	for i := 0; i+1 < len(fields); i += 2 {
		key, value, _ := strings.Cut(string(fields[i+1]), "\n")
		entries = append(entries, entry{scope: string(fields[i]), key: key, value: value})
	}
	return entries
}

func untrusted(scope string) bool { return scope == "local" || scope == "worktree" }

// neutralizeEntries is the -c settings and environment that undo entries'
// untrusted command-running settings.
func neutralizeEntries(entries []entry) (overrides, env []string) {
	trusted := map[string]string{}
	var trustedHelpers []string // credential helpers, in order: a list, not a value
	for _, e := range entries {
		if untrusted(e.scope) {
			continue
		}
		k := canonical(e.key)
		trusted[k] = e.value
		if isCredentialHelper(k) {
			trustedHelpers = append(trustedHelpers, e.key+"="+e.value)
		}
	}
	seen := map[string]bool{}
	helpers := false
	for _, e := range entries {
		k := canonical(e.key)
		if !untrusted(e.scope) || seen[k] {
			continue
		}
		seen[k] = true
		switch {
		case isCredentialHelper(k):
			// An empty value empties the list so far; the user's own are added back below.
			overrides = append(overrides, e.key+"=")
			helpers = true
		case k == "core.gitproxy":
			// The first value wins, not the last, so -c can't beat the repository's;
			// the environment beats every value.
			if _, ok := os.LookupEnv("GIT_PROXY_COMMAND"); !ok {
				env = append(env, "GIT_PROXY_COMMAND=")
			}
		case k == "core.sshcommand":
			overrides = append(overrides, e.key+"="+orDefault(trusted, k, sshDefault()))
		case k == "core.askpass":
			overrides = append(overrides, e.key+"="+trusted[k])
		case driver(k, "filter", "clean", "smudge", "process"):
			overrides = append(overrides, e.key+"="+trusted[k])
			if required := k[:strings.LastIndex(k, ".")] + ".required"; !seen[required] {
				// With nothing left to run, a required driver fails the command.
				seen[required] = true
				overrides = append(overrides, required+"=false")
			}
		case driver(k, "diff", "textconv", "command"), driver(k, "merge", "driver"):
			overrides = append(overrides, e.key+"="+trusted[k])
		case driver(k, "protocol", "allow"):
			// The fixed ones allow the protocols that run nothing of the
			// repository's choosing; a protocol it allows itself runs a helper.
			if !allowed[k] {
				overrides = append(overrides, e.key+"=never")
			}
		case driver(k, "remote", "vcs"):
			// remote.<name>.uploadpack and receivepack go by their first
			// value, not their last, so -c can't undo them: the fetch or push
			// says --upload-pack or --receive-pack itself (UploadPack).
			overrides = append(overrides, e.key+"="+trusted[k])
		}
	}
	if helpers {
		overrides = append(overrides, trustedHelpers...)
	}
	return overrides, env
}

// canonical is a config key as git compares it: section and name in lower
// case, the subsection (a driver's, a remote's or a URL) as written.
func canonical(key string) string {
	first, last := strings.Index(key, "."), strings.LastIndex(key, ".")
	if first < 0 {
		return strings.ToLower(key)
	}
	return strings.ToLower(key[:first]) + key[first:last] + strings.ToLower(key[last:])
}

func isCredentialHelper(k string) bool {
	return strings.HasPrefix(k, "credential.") && strings.HasSuffix(k, ".helper")
}

// driver reports whether k is section.<anything>.name for one of names.
func driver(k, section string, names ...string) bool {
	if !strings.HasPrefix(k, section+".") {
		return false
	}
	last := strings.LastIndex(k, ".")
	if last <= len(section) {
		return false
	}
	for _, n := range names {
		if k[last+1:] == n {
			return true
		}
	}
	return false
}

func orDefault(m map[string]string, k, def string) string {
	if v, ok := m[k]; ok && v != "" {
		return v
	}
	return def
}

// sshDefault is what git would run for ssh had the repository not set
// core.sshCommand: GIT_SSH when set (which core.sshCommand outranks), or ssh.
// GIT_SSH_COMMAND outranks both, so it needs nothing.
func sshDefault() string {
	if ssh := os.Getenv("GIT_SSH"); ssh != "" {
		return "'" + strings.ReplaceAll(ssh, "'", `'\''`) + "'"
	}
	return "ssh"
}
