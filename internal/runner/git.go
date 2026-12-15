//go:build linux

package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"agentbox/internal/runnerapi"
)

// wipState is what a work-in-progress commit held: the worktree's tree and
// the HEAD it was made on. The same pair needs no push again.
type wipState struct{ tree, head string }

// git runs git in the workspace as the agent's user, so everything it writes
// in the repository is theirs, with the setup's GitHub token for the remote.
func (r *runner) git(ctx context.Context, s runnerapi.Setup, args ...string) (string, error) {
	return r.gitWith(ctx, s, nil, args...)
}

// gitWith is git with env added to its environment.
func (r *runner) gitWith(ctx context.Context, s runnerapi.Setup, env []string, args ...string) (string, error) {
	full := []string{"-c", "safe.directory=*"}
	token, _ := os.ReadFile(r.gitTokenPath())
	if len(token) > 0 {
		// The token reaches git's helper through its environment, never its
		// command line, and the helper only answers for the remote.
		full = append(full, "-c", "credential.helper=",
			"-c", `credential.helper=!f() { test "$1" = get || exit 0; echo username=x-access-token; echo "password=$AGENTBOX_GIT_TOKEN"; }; f`)
	}
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = r.cfg.Workspace
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "AGENTBOX_GIT_TOKEN="+strings.TrimSpace(string(token)))
	cmd.Env = append(cmd.Env, env...)
	if os.Geteuid() == 0 && s.User.UID != 0 {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(s.User.UID), Gid: uint32(s.User.GID)}}
		cmd.Env = append(cmd.Env, "HOME=/home/"+s.User.Name, "USER="+s.User.Name)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// clone fetches the repository into the workspace and checks out the branch:
// the repository's own when it has it, made from the placement's ref when it
// doesn't. A work-in-progress commit for the branch that the branch hasn't
// moved past is put back, its changes uncommitted as they were.
func (r *runner) clone(ctx context.Context, s runnerapi.Setup) (head string, restored bool, err error) {
	ws := r.cfg.Workspace
	if _, err := os.Stat(filepath.Join(ws, ".git")); err == nil {
		return "", false, fmt.Errorf("%s has a repository already", ws)
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		return "", false, err
	}
	chown(ws, s.User.UID, s.User.GID)
	if _, err := r.git(ctx, s, "init", "-q"); err != nil {
		return "", false, err
	}
	// The agent commits as the daemon says, whatever its ~/.gitconfig ends
	// up saying: in the repository's own config, which nothing rewrites.
	if s.GitName != "" && s.GitEmail != "" {
		if _, err := r.git(ctx, s, "config", "user.name", s.GitName); err != nil {
			return "", false, err
		}
		if _, err := r.git(ctx, s, "config", "user.email", s.GitEmail); err != nil {
			return "", false, err
		}
	}
	if _, err := r.git(ctx, s, "remote", "add", "origin", s.Repo); err != nil {
		return "", false, err
	}
	if _, err := r.git(ctx, s, "fetch", "-q", "origin"); err != nil {
		return "", false, err
	}
	ref := s.Ref
	if ref != "" && !strings.HasPrefix(ref, "refs/") {
		ref = "refs/heads/" + ref
	}
	wip := runnerapi.WIPRef(s.Branch)
	remote, err := r.lsRemote(ctx, s, "refs/heads/"+s.Branch, ref, wip)
	if err != nil {
		return "", false, err
	}
	var base string
	switch {
	case remote["refs/heads/"+s.Branch] != "":
		base = remote["refs/heads/"+s.Branch]
	case ref != "" && remote[ref] != "":
		if _, err := r.git(ctx, s, "fetch", "-q", "origin", ref); err != nil {
			return "", false, err
		}
		base = remote[ref]
		if s.Commit != "" && base != s.Commit {
			return "", false, fmt.Errorf("%s is at %s, not %s: it moved since the placement was asked for", s.Ref, short(base), short(s.Commit))
		}
	case ref != "":
		return "", false, fmt.Errorf("the repository has neither %s nor %s", s.Branch, s.Ref)
	default:
		return "", false, fmt.Errorf("the repository has no branch %s, and the placement says nothing to make it from", s.Branch)
	}
	if _, err := r.git(ctx, s, "checkout", "-q", "-B", s.Branch, base); err != nil {
		return "", false, err
	}
	if remote["refs/heads/"+s.Branch] != "" {
		if _, err := r.git(ctx, s, "branch", "-q", "--set-upstream-to=origin/"+s.Branch); err != nil {
			return "", false, err
		}
	}
	head = base
	if remote[wip] != "" {
		if h, ok, err := r.restoreWIP(ctx, s, base, wip); err != nil {
			r.logf("not restoring the work in progress: %v", err)
		} else if ok {
			head, restored = h, true
		}
	}
	return head, restored, nil
}

// lsRemote is which of refs the remote has, and where each points.
func (r *runner) lsRemote(ctx context.Context, s runnerapi.Setup, refs ...string) (map[string]string, error) {
	args := []string{"ls-remote", "origin"}
	for _, ref := range refs {
		if ref != "" {
			args = append(args, ref)
		}
	}
	out, err := r.git(ctx, s, args...)
	if err != nil {
		return nil, err
	}
	found := map[string]string{}
	for line := range strings.Lines(out) {
		if sha, name, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
			found[name] = sha
		}
	}
	return found, nil
}

// restoreWIP puts the work in progress at ref back when its HEAD is base or
// comes after it: the branch moves to that HEAD, and the worktree to what it
// held. A branch that moved elsewhere since keeps its own, and the ref stays
// for someone to look at.
func (r *runner) restoreWIP(ctx context.Context, s runnerapi.Setup, base, ref string) (string, bool, error) {
	if _, err := r.git(ctx, s, "fetch", "-q", "origin", "+"+ref+":"+ref); err != nil {
		return "", false, err
	}
	subject, err := r.git(ctx, s, "log", "-1", "--format=%s", ref)
	if err != nil {
		return "", false, err
	}
	if subject != runnerapi.WIPMarker {
		return "", false, fmt.Errorf("%s isn't a work-in-progress commit", ref)
	}
	parent, err := r.git(ctx, s, "rev-parse", ref+"^1")
	if err != nil {
		return "", false, err
	}
	if _, err := r.git(ctx, s, "merge-base", "--is-ancestor", base, parent); err != nil {
		return "", false, fmt.Errorf("the branch moved since it was saved (%s isn't before %s)", short(base), short(parent))
	}
	if _, err := r.git(ctx, s, "reset", "-q", "--hard", parent); err != nil {
		return "", false, err
	}
	// The worktree becomes the saved one, files it had deleted included,
	// and the index goes back to HEAD: changes uncommitted, new files
	// untracked, as they were.
	if _, err := r.git(ctx, s, "read-tree", "-u", "--reset", ref); err != nil {
		return "", false, err
	}
	if _, err := r.git(ctx, s, "reset", "-q"); err != nil {
		return "", false, err
	}
	tree, err := r.git(ctx, s, "rev-parse", ref+"^{tree}")
	if err != nil {
		return "", false, err
	}
	r.mu.Lock()
	r.pushed = wipState{tree: tree, head: parent}
	r.mu.Unlock()
	return parent, true, nil
}

// pushWIP commits everything in the worktree — committed or not, untracked
// files too, ignored ones not — as a work-in-progress commit on HEAD, and
// pushes it to the branch's WIPRef. The agent's own index and branch are left
// alone. Nothing changed since the last push, or since the clone, pushes
// nothing.
func (r *runner) pushWIP(ctx context.Context) (runnerapi.Push, error) {
	r.pushMu.Lock()
	defer r.pushMu.Unlock()
	r.mu.Lock()
	s, cloned, last := r.setup, r.head, r.pushed
	r.mu.Unlock()
	if s == nil {
		return runnerapi.Push{}, nil
	}
	head, err := r.git(ctx, *s, "rev-parse", "HEAD")
	if err != nil {
		return runnerapi.Push{}, err
	}
	tree, err := r.wipTree(ctx, *s)
	if err != nil {
		return runnerapi.Push{}, err
	}
	now := wipState{tree: tree, head: head}
	if now == last {
		return runnerapi.Push{Head: head}, nil
	}
	if last == (wipState{}) && head == cloned {
		if headTree, err := r.git(ctx, *s, "rev-parse", "HEAD^{tree}"); err == nil && headTree == tree {
			return runnerapi.Push{Head: head}, nil
		}
	}
	name, email := s.GitName, s.GitEmail
	if name == "" {
		name = "AgentBox"
	}
	if email == "" {
		email = "agentbox@localhost"
	}
	commit, err := r.gitWith(ctx, *s, []string{
		"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email,
		"GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + email,
	}, "commit-tree", tree, "-p", head, "-m", runnerapi.WIPMarker)
	if err != nil {
		return runnerapi.Push{}, err
	}
	ref := runnerapi.WIPRef(s.Branch)
	if _, err := r.git(ctx, *s, "push", "-q", "--no-verify", "--force", "origin", commit+":"+ref); err != nil {
		return runnerapi.Push{}, err
	}
	r.mu.Lock()
	r.pushed = now
	r.mu.Unlock()
	r.logf("pushed the work in progress to %s (%s, on %s)", ref, short(commit), short(head))
	return runnerapi.Push{Pushed: true, Ref: ref, Commit: commit, Head: head}, nil
}

// wipTree is the worktree as a tree, written through an index of its own so
// the agent's stays as it is.
func (r *runner) wipTree(ctx context.Context, s runnerapi.Setup) (string, error) {
	dir, err := os.MkdirTemp("", "agentbox-wip-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	chown(dir, s.User.UID, s.User.GID)
	index := filepath.Join(dir, "index")
	// Starting from the agent's index spares hashing every file again.
	if data, err := os.ReadFile(filepath.Join(r.cfg.Workspace, ".git", "index")); err == nil {
		if err := os.WriteFile(index, data, 0o600); err != nil {
			return "", err
		}
		chown(index, s.User.UID, s.User.GID)
	}
	env := []string{"GIT_INDEX_FILE=" + index}
	// --ignore-errors: a file git can't read (a stray root-owned 0600 core
	// dump) is left out rather than failing the whole push. git still exits
	// non-zero then, so an error is only fatal when it isn't about a file.
	if _, err := r.gitWith(ctx, s, env, "add", "-A", "--ignore-errors"); err != nil && !unreadableOnly(err) {
		return "", err
	}
	return r.gitWith(ctx, s, env, "write-tree")
}

// errNotSetUp is a request that needs the clone before Setup made it.
var errNotSetUp = errors.New("the runner isn't set up: it has no clone yet")

// restore puts the worktree back to a checkpoint (runnerapi.PathRestore): it
// fetches the commit from req.Ref, moves the branch to its first parent, and
// makes the files its own — changes uncommitted, new files untracked, as
// restoreWIP does. Untracked files the commit doesn't have go, ignored ones
// stay, as a local agent's rollback leaves them (gitrepo.RestoreWorktree).
// The work in progress is pushed again after, so a runner taken away next
// brings back the restored files rather than those rolled back.
func (r *runner) restore(ctx context.Context, req runnerapi.Restore) (runnerapi.Push, error) {
	r.mu.Lock()
	s := r.setup
	r.mu.Unlock()
	if s == nil {
		return runnerapi.Push{}, errNotSetUp
	}
	if !strings.HasPrefix(req.Ref, "refs/agentbox/") || req.Commit == "" {
		return runnerapi.Push{}, fmt.Errorf("restore %q at %q: a ref under refs/agentbox/ and a commit, please", req.Commit, req.Ref)
	}
	err := func() error {
		// Not in the middle of a push of the files being replaced.
		r.pushMu.Lock()
		defer r.pushMu.Unlock()
		const local = "refs/agentbox/restoring"
		if _, err := r.git(ctx, *s, "fetch", "-q", "--no-tags", "origin", "+"+req.Ref+":"+local); err != nil {
			return err
		}
		defer func() { _, _ = r.git(context.WithoutCancel(ctx), *s, "update-ref", "-d", local) }()
		got, err := r.git(ctx, *s, "rev-parse", local)
		if err != nil {
			return err
		}
		if got != req.Commit {
			return fmt.Errorf("%s is at %s, not %s", req.Ref, short(got), short(req.Commit))
		}
		parent, err := r.git(ctx, *s, "rev-parse", req.Commit+"^1")
		if err != nil {
			return err
		}
		for _, args := range [][]string{
			{"reset", "-q", "--hard", parent},
			{"clean", "-q", "-f", "-d"},
			{"read-tree", "-u", "--reset", req.Commit},
			{"reset", "-q"},
		} {
			if _, err := r.git(ctx, *s, args...); err != nil {
				return err
			}
		}
		r.logf("put the worktree back to %s (on %s)", short(req.Commit), short(parent))
		return nil
	}()
	if err != nil {
		return runnerapi.Push{}, err
	}
	return r.pushWIP(ctx)
}

// unreadableOnly is whether a failed `git add --ignore-errors` only couldn't
// read some files ("error: open("core.1"): Permission denied", "error: unable
// to index file 'core.1'"), which it has skipped.
func unreadableOnly(err error) bool {
	_, out, ok := strings.Cut(err.Error(), ": ")
	if !ok {
		return false
	}
	_, out, _ = strings.Cut(out, ": ") // past "exit status 1: "
	n := 0
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "error: open(") && !strings.HasPrefix(line, "error: unable to index file") {
			return false
		}
		n++
	}
	return n > 0
}
