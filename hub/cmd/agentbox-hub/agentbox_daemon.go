//go:build linux && agentbox

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agentbox/hub/internal/hub"
	"agentbox/hubapi"
	"agentbox/internal/daemon"
	"agentbox/internal/image"
	"agentbox/internal/leadsandbox"
	"agentbox/internal/paths"
	"agentbox/internal/pool"
)

// agentboxBuilt says this hub can run an AgentBox (--agentbox).
const agentboxBuilt = true

const (
	// agentboxPool is the name the daemon knows the hub's pool by.
	agentboxPool = "hub"
	// agentboxEnvironment is the name of the environment the first time.
	agentboxEnvironment = "server"
	// agentboxTokenLabel labels the pool token the hub makes its daemon.
	agentboxTokenLabel = "AgentBox server (this hub)"
	// poolKeyEnv is the pool's connect key, for a pool whose runners have a
	// runner key. The daemon runs in the hub's own process, so this is for
	// reaching those runners, and past the proxies between: it hides nothing
	// from this hub.
	poolKeyEnv = "AGENTBOX_POOL_KEY"
	// environmentFile keeps the environment's ID in the data directory, so
	// it is the same one after a restart, for as long as the data is.
	environmentFile = "hub-environment"
)

// runAgentbox waits until the hub has an owner and a pool, then runs the
// daemon until ctx ends. It returns when the daemon stopped, with why.
func runAgentbox(ctx context.Context, c agentboxConfig) error {
	if err := waitForOwnerAndPool(ctx, c); err != nil {
		return err
	}
	p := paths.In(c.dir)
	poolsFile := pool.File(p.Config)
	token, made, err := agentboxToken(ctx, c.store, poolsFile)
	if err != nil {
		return err
	}
	// A token made for this start that the daemon never saved (it failed
	// before it could) would be left on the hub, valid and nobody's: the
	// next start makes another.
	defer func() {
		if made == "" {
			return
		}
		if saved, err := pool.Find(poolsFile, agentboxPool); err == nil && saved.Token == token {
			return
		}
		if _, _, err := hub.RevokePoolToken(context.WithoutCancel(ctx), c.store, made); err != nil && !errors.Is(err, hub.ErrNotFound) {
			_, _ = fmt.Fprintf(c.log, "AgentBox server: revoking the pool token of a start that failed: %v\n", err)
		}
	}()
	u, err := currentUser()
	if err != nil {
		return err
	}
	if daemon.Version == "dev" {
		daemon.Version = version
	}
	binary, _ := exec.LookPath("agentbox")
	logw := prefixed(c.log, "agentbox: ")
	d, err := daemon.New(daemon.Config{
		Paths:     p,
		User:      u,
		Binary:    binary,
		Log:       logw,
		TraceDir:  p.Data,
		PoolOnly:  agentboxPool,
		PoolHub:   c.hubURL,
		PoolToken: token,
		PoolKey:   os.Getenv(poolKeyEnv),
		PhoneURL:  c.phoneURL,
		// Where its leads run: a container of their own (the chart's
		// "leads"), not this one, whose environment and files hold the
		// hub's secrets. Unset, they run here, as the hub.
		LeadSandbox: os.Getenv(leadsandbox.SocketEnv),
		// Pointed elsewhere to try it against a local server, as the
		// agentbox daemon's are; empty is the real one.
		UpdateURL:   os.Getenv("AGENTBOX_UPDATE_URL"),
		ReleasesURL: os.Getenv("AGENTBOX_RELEASES_URL"),
	})
	if err != nil {
		return fmt.Errorf("starting the hub's AgentBox: %w", err)
	}
	host, _ := os.Hostname()
	idFile := filepath.Join(c.dir, environmentFile)
	saved, _ := os.ReadFile(idFile)
	ln, env, err := c.srv.ServeLocal(ctx, hub.LocalEnvironment{
		ID: strings.TrimSpace(string(saved)), Name: agentboxEnvironment, Version: daemon.Version, Hostname: host,
	})
	if err != nil {
		return fmt.Errorf("serving the hub's AgentBox: %w", err)
	}
	if env.ID != strings.TrimSpace(string(saved)) {
		if err := os.WriteFile(idFile, []byte(env.ID+"\n"), 0o600); err != nil {
			return err
		}
	}
	_, _ = fmt.Fprintf(c.log, "AgentBox server: the environment %s (%s), its agents on this hub's pool, its data in %s; phones pair at %s\n", env.Name, env.ID, c.dir, c.phoneURL)
	return d.Serve(ctx, ln)
}

// agentboxToken is the pool token the daemon places agents with: the one it
// kept from before (in its pools.json), as each token sees only the
// placements it made, or a new one the hub makes itself when that one is
// gone, with its ID (made). It is never printed.
func agentboxToken(ctx context.Context, store hub.Store, poolsFile string) (secret, made string, err error) {
	if c, err := pool.Find(poolsFile, agentboxPool); err == nil && c.Token != "" {
		if _, err := hub.UserPoolToken(ctx, store, c.Token); err == nil {
			return c.Token, "", nil
		} else if !errors.Is(err, hub.ErrNotFound) {
			return "", "", err
		}
	}
	t, secret, err := hub.NewPoolToken(ctx, store, hubapi.PoolTokenUser, agentboxTokenLabel, "")
	return secret, t.ID, err
}

// currentUser is the user the hub runs as, which the daemon runs its leads
// as. In a container it may be in no /etc/passwd: then its IDs, named by
// $USER.
func currentUser() (image.User, error) {
	u := image.User{UID: os.Getuid(), GID: os.Getgid(), Name: os.Getenv("USER")}
	if cur, err := user.Current(); err == nil {
		u.Name = cur.Username
		if uid, err := strconv.Atoi(cur.Uid); err == nil {
			u.UID = uid
		}
		if gid, err := strconv.Atoi(cur.Gid); err == nil {
			u.GID = gid
		}
	}
	if u.Name == "" {
		u.Name = "agentbox"
	}
	return u, nil
}

// agentboxStopWait is how long the hub waits for its daemon to stop.
const agentboxStopWait = daemon.StopWait

// waitForOwnerAndPool waits for what the daemon needs of the hub: an owner,
// whose environment it is, and a pool, a runner secret for the runner pods.
// A fresh hub has neither until its setup link is opened and the runner
// secret made, which needs the hub running: so it says what's missing, and
// looks again, rather than stopping the hub.
func waitForOwnerAndPool(ctx context.Context, c agentboxConfig) error {
	said := ""
	for {
		why := ""
		if _, err := c.store.Owner(ctx); errors.Is(err, hub.ErrNotFound) {
			why = "the hub has no owner yet: open its setup link"
		} else if err != nil {
			why = "reading the hub's owner: " + err.Error()
		} else if ok, err := hub.HasRunners(ctx, c.store); err != nil {
			why = "reading the hub's pool: " + err.Error()
		} else if !ok {
			why = "the hub has no agent pool yet: make its runner secret (agentbox-hub pool runner-secret, or Pool on the hub's page) and give it to the runner pods"
		}
		if why == "" {
			return nil
		}
		if why != said {
			_, _ = fmt.Fprintf(c.log, "AgentBox server: waiting, as %s\n", why)
			said = why
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.every):
		}
	}
}

// prefixed writes each line to w with prefix before it, so the daemon's log
// reads apart from the hub's in the one stream.
func prefixed(w io.Writer, prefix string) io.Writer {
	pr, pw := io.Pipe()
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			_, _ = fmt.Fprintf(w, "%s%s\n", prefix, sc.Text())
		}
		_, _ = io.Copy(io.Discard, pr)
	}()
	return pw
}
