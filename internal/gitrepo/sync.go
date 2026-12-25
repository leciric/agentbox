package gitrepo

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/internal/gitsafe"
	"agentbox/internal/trace"
)

// FetchTimeout is how long Fetch waits on a remote before giving up on it.
const FetchTimeout = 30 * time.Second

// Upstream is a local branch's copy on a remote.
type Upstream struct {
	Remote string // the remote's name, like origin
	Ref    string // its remote-tracking ref, like refs/remotes/origin/main
}

// branch is the branch on the remote that up.Ref follows, by the refspec git
// clone writes: "" for a ref that follows it any other way.
func (up Upstream) branch() string {
	name, ok := strings.CutPrefix(up.Ref, "refs/remotes/"+up.Remote+"/")
	if !ok || name == "" {
		return ""
	}
	return "refs/heads/" + name
}

// UpstreamOf is branch's copy on a remote: the branch it tracks, or else
// origin's branch of the same name. It is there whether or not it has been
// fetched yet; ok is false when branch has neither, or tracks another local
// branch.
func (r Repo) UpstreamOf(branch string) (up Upstream, ok bool) {
	out, _ := run(r.Root, "for-each-ref", "--format=%(upstream:remotename) %(upstream)", "refs/heads/"+branch)
	if f := strings.Fields(out); len(f) == 2 && strings.HasPrefix(f[1], "refs/remotes/") {
		return Upstream{Remote: f[0], Ref: f[1]}, true
	}
	if out != "" {
		return Upstream{}, false // it tracks something, just not a remote
	}
	if _, err := run(r.Root, "config", "--get", "remote.origin.url"); err != nil {
		return Upstream{}, false
	}
	return Upstream{Remote: "origin", Ref: "refs/remotes/origin/" + branch}, true
}

// BaseBranch is the local branch a project's work is based on, and its copy
// on a remote: the branch origin's default one is named after (origin/HEAD,
// as git clone records it), or else main or master. ok is false when the
// repository has none of those with a copy on a remote.
func (r Repo) BaseBranch() (branch string, up Upstream, ok bool) {
	candidates := []string{"main", "master"}
	if def, err := run(r.Root, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		candidates = []string{strings.TrimPrefix(def, "refs/remotes/origin/")}
	}
	for _, branch := range candidates {
		if !r.BranchExists(branch) {
			continue
		}
		if up, ok := r.UpstreamOf(branch); ok {
			return branch, up, true
		}
	}
	return "", Upstream{}, false
}

// GitHubCredentialHelper answers git's credential requests with GH_TOKEN, as
// `gh auth git-credential` would, without needing gh: AgentBox runs where
// the user's gh may not be, such as its VM, whose home is the host's and so
// names the host's gh in its gitconfig.
const GitHubCredentialHelper = `!f() { test "$1" = get && test -n "$GH_TOKEN" || return 0; echo username=x-access-token; echo "password=$GH_TOKEN"; }; f`

// githubURL is where a GitHub token is offered; a test's server stands in.
var githubURL = "https://github.com"

// Fetch brings remote's branches up to date, as git fetch does, and gives up
// after FetchTimeout. It never asks for a password or a passphrase, since
// nobody is there to answer: a remote that needs one fails instead.
// githubToken, when set, is what github.com gets, in place of whatever
// credential helpers the user's gitconfig names for it (their gitconfig
// stays as it is); other hosts keep the user's.
func (r Repo) Fetch(ctx context.Context, remote, githubToken string) error {
	return r.fetch(ctx, remote, githubToken)
}

// fetch is Fetch for the refspecs given, or, with none, for all of remote's
// branches.
func (r Repo) fetch(ctx context.Context, remote, githubToken string, refspecs ...string) error {
	args := []string{"fetch", "--quiet", "--no-write-fetch-head"}
	if len(refspecs) > 0 {
		// Somebody waits for these: the whole fetch, every few minutes, is
		// what brings tags and tidies the repository.
		args = append(args, "--no-tags", "--no-auto-maintenance")
	}
	// remote comes from config an agent can write (UpstreamOf): never an option.
	args = append(args, gitsafe.UploadPack, "--end-of-options", remote)
	_, err := r.askRemote(ctx, "fetch", remote, githubToken, append(args, refspecs...))
	return err
}

// askRemote runs git args, which talk to remote, the way Fetch describes, and
// returns its output. what names it in an error.
func (r Repo) askRemote(ctx context.Context, what, remote, githubToken string, args []string) (out string, err error) {
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	env := []string{"SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never"}
	if githubToken != "" {
		// An empty helper clears the ones configured before it, the
		// user's for github.com included, since -c is read last.
		key := "credential." + githubURL + ".helper="
		args = append([]string{"-c", key, "-c", key + GitHubCredentialHelper}, args...)
		env = append(env, "GH_TOKEN="+githubToken)
	}
	_, span := trace.Start(ctx, "git "+what, "dir", r.Root)
	defer func() { span.End(err) }()
	cmd := gitsafe.Command(ctx, r.Root, args...)
	cmd.Env = append(cmd.Env, env...)
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
	// ssh, started by git, holds the output open after git is killed.
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("git %s %s: no answer in %s", what, remote, FetchTimeout)
		}
		return "", fmt.Errorf("git %s %s: %w: %s", what, remote, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// Moved asks ups' remotes where those branches are now, and returns the ones
// whose remote-tracking ref isn't there: what a fetch would move. It is one
// round trip for each remote, and neither reads nor writes the repository's
// objects, where Fetch does both. A branch its remote doesn't have is left out.
// One whose ref doesn't say which branch it follows counts as moved.
func (r Repo) Moved(ctx context.Context, githubToken string, ups ...Upstream) ([]Upstream, error) {
	var moved []Upstream
	byRemote := map[string][]Upstream{}
	var remotes []string
	for _, up := range ups {
		if up.branch() == "" {
			moved = append(moved, up)
			continue
		}
		if byRemote[up.Remote] == nil {
			remotes = append(remotes, up.Remote)
		}
		if !slices.Contains(byRemote[up.Remote], up) {
			byRemote[up.Remote] = append(byRemote[up.Remote], up)
		}
	}
	for _, remote := range remotes {
		args := []string{"ls-remote", "--quiet", gitsafe.UploadPack, "--end-of-options", remote}
		for _, up := range byRemote[remote] {
			args = append(args, up.branch())
		}
		out, err := r.askRemote(ctx, "ls-remote", remote, githubToken, args)
		if err != nil {
			return nil, err
		}
		tips := map[string]string{}
		for line := range strings.Lines(out) {
			if f := strings.Fields(line); len(f) == 2 {
				tips[f[1]] = f[0]
			}
		}
		for _, up := range byRemote[remote] {
			tip, ok := tips[up.branch()]
			if have, err := r.ResolveRef(up.Ref); ok && (err != nil || have != tip) {
				moved = append(moved, up)
			}
		}
	}
	return moved, nil
}

// Ahead is where up is when it is strictly ahead of branch — it has every
// commit branch has, and more — as last fetched. ok is false when either
// doesn't resolve, they are at the same commit, or branch has commits of its
// own.
func (r Repo) Ahead(branch string, up Upstream) (commit string, ok bool) {
	local, err := r.ResolveCommit("refs/heads/" + branch)
	if err != nil {
		return "", false
	}
	remote, err := r.ResolveCommit(up.Ref)
	if err != nil || remote == local || !r.IsAncestor(local, remote) {
		return "", false
	}
	return remote, true
}

// FastForward moves branch to its upstream when the upstream is strictly
// ahead of it, and says whether it moved. It never forces: a branch with
// commits of its own is left where it is. A branch checked out somewhere
// moves only when that checkout has no changes to tracked files, with git
// merge --ff-only there, so the files move with it; one checked out nowhere
// is moved in place, and only from the commit it was read at.
func (r Repo) FastForward(branch string, up Upstream) (bool, error) {
	remote, ok := r.Ahead(branch, up)
	if !ok {
		return false, nil
	}
	local, err := r.ResolveCommit("refs/heads/" + branch)
	if err != nil {
		return false, nil
	}
	checkout, err := r.checkoutOf(branch)
	if err != nil {
		return false, err
	}
	if checkout == "" {
		_, err := run(r.Root, "update-ref", "-m", "agentbox: fast-forward to "+up.Ref, "refs/heads/"+branch, remote, local)
		return err == nil, err
	}
	if _, err := os.Stat(checkout); err != nil {
		return false, nil // a worktree whose directory is gone: git would refuse anyway
	}
	changes, err := run(checkout, "status", "--porcelain", "--untracked-files=no")
	if err != nil || changes != "" {
		return false, err
	}
	if _, err := run(checkout, "merge", "--ff-only", "--quiet", remote); err != nil {
		return false, err
	}
	return true, nil
}

// Synced is what SyncBase did.
type Synced struct {
	Branch   string   // the base branch, "" when the repository has none to keep up to date
	Upstream Upstream // its copy on a remote
	Moved    bool     // whether it was fast-forwarded
}

// syncing keeps SyncBase, SyncMoved and Merge to one at a time per repository:
// the daemon's own sync, every few minutes, the one before an agent is created
// and a merge would otherwise move the same refs at once.
var syncing sync.Map // Root → *sync.Mutex

func (r Repo) lockSync() (unlock func()) {
	mu, _ := syncing.LoadOrStore(r.Root, new(sync.Mutex))
	mu.(*sync.Mutex).Lock()
	return mu.(*sync.Mutex).Unlock
}

// synced is when this process last knew a repository's base branch to be where
// its remote has it.
var synced sync.Map // Root → time.Time

// SyncedAt is when SyncBase or SyncMoved last succeeded on the repository, in
// this process: the zero time when neither has.
func (r Repo) SyncedAt() time.Time {
	at, _ := synced.Load(r.Root)
	t, _ := at.(time.Time)
	return t
}

// SyncBase fetches the remote of the repository's base branch (BaseBranch)
// and fast-forwards the branch to the remote's copy when it is strictly
// behind it, with FastForward's care for a checkout and a diverged branch.
// githubToken is Fetch's.
func (r Repo) SyncBase(ctx context.Context, githubToken string) (Synced, error) {
	branch, up, ok := r.BaseBranch()
	if !ok {
		return Synced{}, nil
	}
	defer r.lockSync()()
	at := time.Now()
	if err := r.Fetch(ctx, up.Remote, githubToken); err != nil {
		return Synced{Branch: branch, Upstream: up}, err
	}
	synced.Store(r.Root, at)
	moved, err := r.FastForward(branch, up)
	return Synced{Branch: branch, Upstream: up, Moved: moved}, err
}

// SyncMoved is SyncBase for somebody who waits for it, once Moved, asked at
// at, has said which branches moved: only those are fetched. With none, the
// base branch is still fast-forwarded to what was fetched before.
func (r Repo) SyncMoved(ctx context.Context, githubToken string, at time.Time, moved []Upstream) (Synced, error) {
	branch, base, ok := r.BaseBranch()
	out := Synced{Branch: branch, Upstream: base}
	if len(moved) == 0 {
		synced.Store(r.Root, at)
		if !ok {
			return out, nil
		}
		// Nothing to do, usually: then a sync in progress isn't waited for.
		if _, behind := r.Ahead(branch, base); !behind {
			return out, nil
		}
	}
	defer r.lockSync()()
	refspecs := map[string][]string{}
	for _, up := range moved {
		refspecs[up.Remote] = append(refspecs[up.Remote], "+"+up.branch()+":"+up.Ref)
	}
	for remote, specs := range refspecs {
		if slices.ContainsFunc(moved, func(up Upstream) bool { return up.Remote == remote && up.branch() == "" }) {
			specs = nil // one doesn't say its branch: all of them
		}
		if err := r.fetch(ctx, remote, githubToken, specs...); err != nil {
			return out, err
		}
	}
	synced.Store(r.Root, at)
	if !ok {
		return out, nil
	}
	var err error
	out.Moved, err = r.FastForward(branch, base)
	return out, err
}

// ResetWorktree puts the worktree at dir, and the branch checked out in it, on
// commit, for a worktree nobody has worked in yet: what it tracked that
// changed is lost.
func ResetWorktree(dir, commit string) error {
	_, err := run(dir, sparse(dir, "reset", "--hard", "--quiet", commit, "--")...)
	return err
}

// checkoutOf is the directory of the worktree branch is checked out in, the
// main checkout included, or "" when it is checked out nowhere.
func (r Repo) checkoutOf(branch string) (string, error) {
	out, err := run(r.Root, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	var dir string
	for line := range strings.SplitSeq(out, "\n") {
		if d, ok := strings.CutPrefix(line, "worktree "); ok {
			dir = d
		} else if line == "branch refs/heads/"+branch {
			return dir, nil
		}
	}
	return "", nil
}
