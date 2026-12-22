package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"agentbox/internal/github"
	"agentbox/internal/gitrepo"
)

// repoFacts are what the projects list says of a project's repository.
type repoFacts struct {
	branch   string
	noRemote bool
	github   string
}

// repoFactsCache keeps them between readings of the list. Each takes four git
// processes, and the list is read by every client that opens or reconnects:
// with 44 projects, up to 0.85 s that a phone's first screen waited on. They
// are read again when the repository's HEAD or config changed, which is where
// git keeps all three, and after repoFactsFor in any case, for what those two
// files don't show (a config they include).
type repoFactsCache struct {
	mu   sync.Mutex
	held map[string]heldFacts
}

type heldFacts struct {
	facts repoFacts
	stamp repoStamp
	at    time.Time
}

const repoFactsFor = time.Hour

// repoStamp says whether HEAD and the config are the files they were: git
// replaces them whole, so a change is a new time or size.
type repoStamp struct {
	head, config         time.Time
	headSize, configSize int64
}

// stampOf is root's stamp, and false when its .git isn't a plain folder (a
// worktree, a submodule, no repository): those are read each time.
func stampOf(root string) (repoStamp, bool) {
	dir := filepath.Join(root, ".git")
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return repoStamp{}, false
	}
	head, err := os.Lstat(filepath.Join(dir, "HEAD"))
	if err != nil {
		return repoStamp{}, false
	}
	config, err := os.Lstat(filepath.Join(dir, "config"))
	if err != nil {
		return repoStamp{}, false
	}
	return repoStamp{head.ModTime(), config.ModTime(), head.Size(), config.Size()}, true
}

func (c *repoFactsCache) read(root string) repoFacts {
	// Before git is asked, so a change while it reads is noticed next time.
	stamp, ok := stampOf(root)
	if ok {
		c.mu.Lock()
		had, held := c.held[root]
		c.mu.Unlock()
		if held && had.stamp == stamp && time.Since(had.at) < repoFactsFor {
			return had.facts
		}
	}
	facts, err := readRepoFacts(root)
	if ok && err == nil {
		c.mu.Lock()
		if c.held == nil {
			c.held = map[string]heldFacts{}
		}
		c.held[root] = heldFacts{facts: facts, stamp: stamp, at: time.Now()}
		c.mu.Unlock()
	}
	return facts
}

// readRepoFacts asks git. An error is git failing to say, with what it did.
func readRepoFacts(root string) (repoFacts, error) {
	repo, err := gitrepo.Open(root)
	if err != nil {
		return repoFacts{}, err
	}
	branch, branchErr := repo.Branch()
	f := repoFacts{branch: branch}
	has, err := repo.HasRemote()
	if err != nil {
		return f, err
	}
	f.noRemote = !has
	if has {
		gh, err := github.RepoOf(root)
		if err == nil {
			f.github = gh.String()
		} else if !errors.Is(err, github.ErrNoRepo) {
			return f, err
		}
	}
	return f, branchErr
}
