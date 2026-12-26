//go:build linux

// Package runner is agentbox runner: what runs in a pool's pod and becomes one
// agent's machine. It claims a placement from its hub, opens a tunnel back to
// it, and serves the daemon the runner's API (internal/runnerapi) on the
// tunnel: setup (credentials, secrets, the clone), commands, files, ports, and
// the agent's socket back to the daemon.
//
// A pod is ephemeral: its work goes to the repository as a work-in-progress
// commit every few minutes and when it ends (runnerapi.WIPRef), and a pod
// started on the same branch later picks it up. It ends when the daemon
// releases it, when its placement ends, after IdleAfter with nothing to do,
// or on SIGTERM.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
	"agentbox/internal/poolkey"
	"agentbox/internal/runnerapi"
)

// Config is how a runner runs.
type Config struct {
	// Hub is the hub's URL, and Secret the pool's runner secret
	// (hubapi.RunnerSecretPrefix), which it claims with.
	Hub    string
	Secret string
	// Hostname is the pod's name, which the hub shows beside the placement.
	Hostname string
	// Node is the Kubernetes node it runs on: runnerapi.NodeEnv by default.
	Node string
	// Pool is the hub pool whose queue it claims from:
	// hubapi.PoolRunnerPoolEnv by default, and "" is the hub's default pool.
	Pool    string
	Version string
	// Key is the runner's identity in its pool, or the pool's runner key
	// (poolkey.ParseIdentity): with one, it serves only a daemon that
	// proves itself with a connect key of the same pool, encrypted, end to
	// end (secure.go), and nothing in the clear. "" serves in the clear, as
	// every runner did before keys: the hub can then read all of it.
	Key string
	// Workspace is where the repository is cloned (runnerapi.Workspace),
	// SecretsDir the tmpfs credentials go to (runnerapi.SecretsDir), and
	// AgentSocket where the agent's socket is served (runnerapi.AgentSocket).
	Workspace   string
	SecretsDir  string
	AgentSocket string
	// Home is the agent's user's home, where its AI tool keeps its sessions:
	// /home/<user> when empty, or $HOME for a runner that isn't root.
	Home string
	// ClaimFor is how long the runner waits for a placement to claim before
	// it exits: KEDA starts it for one that is pending, which another runner
	// may have taken first. 1 minute when zero.
	ClaimFor time.Duration
	// IdleAfter is how long it runs with no request and no byte on any
	// stream before it pushes its work and exits. 2 hours when zero.
	IdleAfter time.Duration
	// DetachedKeep is how much of a detached command's output it keeps:
	// runnerapi.DetachedKeep when zero.
	DetachedKeep int64
	// PushEvery is how often it pushes its work in progress. 10 minutes when
	// zero.
	PushEvery time.Duration
	// Prepare, when set, runs once the placement is claimed and before the
	// tunnel opens: the pod's slow start (installing the agent tools) goes
	// here, so a runner claims first. A failure is logged, not fatal: the
	// daemon sees a tool missing.
	Prepare func(ctx context.Context) error
	// ReadyFile, when set, is written once the placement is claimed and
	// removed when Run returns: the pod's readiness probe. Until it exists
	// the pod counts as pending to KEDA (scalingStrategy.pendingPodConditions
	// Ready), as its placement still does to the hub, so one queued agent
	// gets one pod however long the pod takes to start.
	ReadyFile string
	// HTTP is the client for the hub; http.DefaultClient when nil.
	HTTP *http.Client
	Log  io.Writer
}

// ErrNothingToClaim is what Run ends with when no placement was there to claim
// within ClaimFor: another runner took it. It is no failure.
var ErrNothingToClaim = errors.New("nothing to claim")

// errGone is a runner's tunnel refused for good: its placement ended.
var errGone = errors.New("the placement ended")

func (c *Config) defaults() {
	if c.ClaimFor <= 0 {
		c.ClaimFor = time.Minute
	}
	if c.IdleAfter <= 0 {
		c.IdleAfter = 2 * time.Hour
	}
	if c.PushEvery <= 0 {
		c.PushEvery = 10 * time.Minute
	}
	if c.HTTP == nil {
		c.HTTP = http.DefaultClient
	}
	if c.Workspace == "" {
		c.Workspace = runnerapi.Workspace
	}
	if c.SecretsDir == "" {
		c.SecretsDir = runnerapi.SecretsDir
	}
	if c.AgentSocket == "" {
		c.AgentSocket = runnerapi.AgentSocket
	}
	if c.Hostname == "" {
		c.Hostname, _ = os.Hostname()
	}
	if c.Node == "" {
		c.Node = os.Getenv(runnerapi.NodeEnv)
	}
	if c.Pool == "" {
		c.Pool = os.Getenv(hubapi.PoolRunnerPoolEnv)
	}
	c.Hub = strings.TrimRight(c.Hub, "/")
}

// runner is one claimed placement being served.
type runner struct {
	cfg   Config
	claim hubapi.PoolClaim
	// identity is what cfg.Key says; nil serves in the clear.
	identity *poolkey.Identity

	lastActive atomic.Int64 // unix nanoseconds

	mu       sync.Mutex
	owner    []byte           // the public key of the one daemon it serves (secure.go)
	setup    *runnerapi.Setup // once set up
	head     string           // what was checked out
	restored bool
	// sessionRestored is set when the setup's session came back from the
	// hub (session.go).
	sessionRestored bool
	sessions        *sessions
	pushed          wipState // what was last pushed
	pushMu          sync.Mutex
	listens         map[string]func() // stops the listener on each socket path
	// resumes are the daemon's streams (its mux, its sockets) that carry on
	// when their connection through the hub drops and the daemon dials again.
	resumes hubapi.ResumeServer

	usage *usageSampler // the pod's latest Usage

	detached map[string]*detached // detached commands by id (detach.go), under mu

	released chan struct{} // closed when the daemon releases it
	release  sync.Once
}

// Run claims a placement and serves it until it ends. It returns nil when the
// placement was released, went idle or ctx ended (SIGTERM), each after pushing
// what there is to push.
func Run(ctx context.Context, cfg Config) error {
	cfg.defaults()
	if !strings.HasPrefix(cfg.Secret, hubapi.RunnerSecretPrefix) {
		return errors.New("the runner needs its pool's runner secret (abx_q_…)")
	}
	// Before it claims anything: a runner that was meant to be encrypted and
	// has a key it can't read must not take a placement, let alone serve it
	// in the clear.
	var identity *poolkey.Identity
	if cfg.Key != "" {
		var err error
		if identity, err = poolkey.ParseIdentity(cfg.Key); err != nil {
			return fmt.Errorf("the runner's key: %w", err)
		}
		cfg.Key = "" // in identity from here on
	}
	claim, err := claimPlacement(ctx, cfg)
	if err != nil {
		return err
	}
	r := &runner{cfg: cfg, claim: claim, identity: identity, released: make(chan struct{}), listens: map[string]func(){}, sessions: newSessions(), usage: newUsageSampler(cfg.Workspace)}
	r.touch()
	uctx, stopUsage := context.WithCancel(context.Background())
	defer stopUsage()
	if os.Geteuid() == 0 {
		// Under test, a runner that isn't root has no pod to guard.
		r.usage.guard = newOOMGuard()
		go r.usage.guard.run(uctx, r.logf)
	}
	go r.usage.run(uctx)
	go r.reportLoad(uctx)
	r.logf("claimed %s (%s), for %s on %s", claim.Placement.ID, claim.Placement.Label, claim.Request.Branch, claim.Request.Repo)
	if identity != nil {
		r.logf("serving its daemon encrypted, end to end (pool key %s)", identity.Fingerprint())
	} else {
		r.logf("warning: no pool key ($%s): the hub can read what its daemon sends it", runnerapi.SecureKeyEnv)
	}
	if cfg.ReadyFile != "" {
		if err := os.WriteFile(cfg.ReadyFile, []byte(claim.Placement.ID+"\n"), 0o644); err != nil {
			r.logf("warning: writing the ready file %s: %v", cfg.ReadyFile, err)
		}
		defer func() { _ = os.Remove(cfg.ReadyFile) }()
	}
	if cfg.Prepare != nil {
		r.logf("preparing the machine")
		if err := cfg.Prepare(ctx); err != nil {
			r.logf("warning: preparing the machine: %v", err)
		}
		r.touch()
	}
	if !onTmpfs(cfg.SecretsDir) {
		r.logf("warning: %s isn't a tmpfs: mount a memory-backed emptyDir there, or credentials land on the node's disk", cfg.SecretsDir)
	}

	if ctx.Err() != nil {
		// SIGTERM while preparing: no tunnel yet, nothing to push.
		r.logf("stopping (SIGTERM) before connecting: handing %s back", claim.Placement.ID)
		handBack(cfg, claim)
		r.stopListens()
		return nil
	}
	tctx, stopTunnel := context.WithCancel(context.Background())
	defer stopTunnel()
	gone := make(chan error, 1)
	go func() { gone <- r.tunnel(tctx) }()
	sctx, stopSessions := context.WithCancel(ctx)
	defer stopSessions()
	go r.keepSessions(sctx)

	push := time.NewTicker(cfg.PushEvery)
	defer push.Stop()
	idle := time.NewTicker(min(time.Minute, cfg.IdleAfter/4))
	defer idle.Stop()
	why, leaving := "", ""
	for why == "" {
		select {
		case <-ctx.Done():
			why, leaving = "stopping (SIGTERM)", hubapi.PoolLeftDraining
		case <-r.released:
			why = "released"
		case err := <-gone:
			why = fmt.Sprintf("its placement ended (%v)", err)
		case <-push.C:
			if _, err := r.pushWIP(ctx); err != nil {
				r.logf("pushing the work in progress: %v", err)
			}
			if err := r.saveSessions(ctx); err != nil {
				r.logf("keeping the AI tool's session on the hub: %v", err)
			}
		case <-idle.C:
			// A turn running in a detached chat is work, with nobody
			// attached and nothing said for a while: a long build, a
			// daemon that is away. One waiting on the user's answer isn't.
			if r.turning() {
				r.touch()
			}
			if since := time.Since(time.Unix(0, r.lastActive.Load())); since >= cfg.IdleAfter {
				why, leaving = fmt.Sprintf("idle for %s", since.Round(time.Minute)), hubapi.PoolLeftIdle
			}
		}
	}
	stopSessions()
	r.logf("%s: pushing the work in progress and exiting", why)
	// Going on its own, it says so before and after pushing, while its tunnel
	// is still up: its daemon then places the agent again as soon as the
	// tunnel drops, rather than waiting to see whether it dials again.
	r.leaving(leaving, false)
	pctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// The session goes to the hub while the work goes to the repository: a
	// preempted pod has seconds, and the two don't wait on each other.
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		if err := r.saveSessions(pctx); err != nil {
			r.logf("keeping the AI tool's session on the hub: %v", err)
		}
	}()
	res, err := r.pushWIP(pctx)
	if err != nil {
		r.logf("pushing the work in progress: %v", err)
	}
	<-saved
	// Pushed only when work is on the hub's ref: by this push, or by an
	// earlier one that nothing has changed since. A runner that never cloned
	// has nothing to push.
	r.leaving(leaving, err == nil && (res.Pushed || r.everPushed()))
	if why == "released" {
		// Its daemon ends the placement as soon as it has the answer, which
		// closes the tunnel. It said it was released before answering, so
		// going first doesn't look like vanishing; waiting lets the daemon's
		// end close the tunnel, rather than the hub hearing it drop.
		select {
		case <-gone:
		case <-time.After(releaseWait):
		}
	}
	r.stopListens()
	r.killDetached()
	// The daemon's streams end now, rather than waiting to resume.
	r.resumes.CloseAll(time.Second)
	return nil
}

// everPushed reports whether work is on the hub's ref, pushed by this runner.
func (r *runner) everPushed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pushed != (wipState{})
}

// releaseWait is how long a released runner waits for its daemon to end the
// placement before it exits anyway.
const releaseWait = 5 * time.Second

// leaving tells the hub the runner is going away for reason
// (hubapi.PathPoolRunnerLeaving), with whether it pushed its work; nothing
// for no reason. A hub that doesn't know the call, or doesn't answer within
// seconds, isn't waited on: the pod has little time left.
func (r *runner) leaving(reason string, pushed bool) {
	if reason == "" {
		return
	}
	if err := sayLeaving(r.cfg, r.claim.RunnerToken, reason, pushed); err != nil {
		r.logf("telling the hub it is leaving: %v", err)
	}
}

// handBack tells the hub a runner that is stopping won't serve the placement
// it just claimed: before its tunnel is up, the hub queues it again at once.
func handBack(cfg Config, claim hubapi.PoolClaim) {
	if err := sayLeaving(cfg, claim.RunnerToken, hubapi.PoolLeftDraining, false); err != nil && cfg.Log != nil {
		_, _ = fmt.Fprintf(cfg.Log, "handing %s back: %v\n", claim.Placement.ID, err)
	}
}

func sayLeaving(cfg Config, token, reason string, pushed bool) error {
	body, _ := json.Marshal(hubapi.PoolRunnerLeaving{Reason: reason, Pushed: pushed})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.Hub+hubapi.PathPoolRunnerLeaving, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := cfg.HTTP.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

func (r *runner) logf(format string, args ...any) {
	if r.cfg.Log != nil {
		_, _ = fmt.Fprintf(r.cfg.Log, time.Now().UTC().Format(time.DateTime)+" "+format+"\n", args...)
	}
}

// touch marks the runner active now: a request, or a byte on a stream.
func (r *runner) touch() { r.lastActive.Store(time.Now().UnixNano()) }

func (r *runner) stopListens() {
	r.mu.Lock()
	stops := r.listens
	r.listens = map[string]func(){}
	r.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
}

// claimPlacement asks the hub for a placement until one comes or ClaimFor
// passes.
func claimPlacement(ctx context.Context, cfg Config) (hubapi.PoolClaim, error) {
	deadline := time.Now().Add(cfg.ClaimFor)
	backoff := time.Second
	for {
		wait := min(30*time.Second, time.Until(deadline))
		if wait <= 0 {
			return hubapi.PoolClaim{}, ErrNothingToClaim
		}
		if ctx.Err() != nil { // SIGTERM: a stopping runner claims nothing
			return hubapi.PoolClaim{}, ctx.Err()
		}
		claim, ok, err := claimOnce(ctx, cfg, wait)
		switch {
		case ok && ctx.Err() != nil:
			// The claim raced with SIGTERM and won: the hub holds this
			// placement for us. Hand it back now, not after its lease.
			handBack(cfg, claim)
			return hubapi.PoolClaim{}, ctx.Err()
		case ctx.Err() != nil:
			return hubapi.PoolClaim{}, ctx.Err()
		case errors.Is(err, errUnauthorized):
			return hubapi.PoolClaim{}, err
		case err != nil:
			if cfg.Log != nil {
				_, _ = fmt.Fprintf(cfg.Log, "claiming: %v\n", err)
			}
			select {
			case <-ctx.Done():
				return hubapi.PoolClaim{}, ctx.Err()
			case <-time.After(backoff/2 + rand.N(backoff/2+1)):
			}
			backoff = min(2*backoff, 30*time.Second)
		case ok:
			return claim, nil
		default:
			backoff = time.Second
		}
	}
}

var errUnauthorized = errors.New("the hub doesn't know this pool's runner secret")

func claimOnce(ctx context.Context, cfg Config, wait time.Duration) (hubapi.PoolClaim, bool, error) {
	body, _ := json.Marshal(hubapi.PoolClaimRequest{
		Hostname: cfg.Hostname, Version: cfg.Version, Arch: runtime.GOARCH, Node: cfg.Node, Wait: int(wait / time.Second), Pool: cfg.Pool,
	})
	rctx, cancel := context.WithTimeout(ctx, wait+30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodPost, cfg.Hub+hubapi.PathPoolClaim, bytes.NewReader(body))
	if err != nil {
		return hubapi.PoolClaim{}, false, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := cfg.HTTP.Do(req)
	if err != nil {
		return hubapi.PoolClaim{}, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return hubapi.PoolClaim{}, false, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return hubapi.PoolClaim{}, false, errUnauthorized
	case http.StatusOK:
	default:
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return hubapi.PoolClaim{}, false, fmt.Errorf("the hub answered %s: %s", resp.Status, strings.TrimSpace(string(text)))
	}
	var claim hubapi.PoolClaim
	if err := json.NewDecoder(resp.Body).Decode(&claim); err != nil {
		return hubapi.PoolClaim{}, false, fmt.Errorf("the hub's claim: %w", err)
	}
	if !strings.HasPrefix(claim.RunnerToken, hubapi.RunnerTokenPrefix) || claim.Placement.ID == "" {
		return hubapi.PoolClaim{}, false, errors.New("the hub's claim has no placement or runner token")
	}
	return claim, true, nil
}

// tunnel keeps the runner's tunnel up, dialling again when it drops, until
// ctx ends or the hub says the placement is over (errGone).
func (r *runner) tunnel(ctx context.Context) error {
	backoff := time.Second
	for {
		started := time.Now()
		err := r.connect(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errGone) {
			return err
		}
		if errors.Is(err, hubapi.ErrTunnelRedial) {
			// The hub replica holding the tunnel is going away: the next
			// lands on another, while this one finishes what it carries.
			r.logf("tunnel: %v", err)
			backoff = time.Second
			continue
		}
		r.logf("tunnel: %v", err)
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff/2 + rand.N(backoff/2+1)):
		}
		backoff = min(2*backoff, 30*time.Second)
	}
}

func (r *runner) connect(ctx context.Context) error {
	conn, resp, err := websocket.Dial(ctx, hubapi.WebSocketURL(r.cfg.Hub)+hubapi.PathPoolRunnerConnect, &websocket.DialOptions{
		HTTPClient: r.cfg.HTTP,
		HTTPHeader: http.Header{
			"Authorization":       {"Bearer " + r.claim.RunnerToken},
			hubapi.HeaderVersion:  {r.cfg.Version},
			hubapi.HeaderHostname: {r.cfg.Hostname},
		},
	})
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusUnauthorized) {
			return fmt.Errorf("%w: the hub answered %s", errGone, resp.Status)
		}
		return fmt.Errorf("connecting: %w", err)
	}
	conn.SetReadLimit(-1)
	session, err := yamux.Server(websocket.NetConn(ctx, conn, websocket.MessageBinary), hubapi.TunnelConfig())
	if err != nil {
		_ = conn.CloseNow()
		return err
	}
	r.logf("tunnel up")
	// ctx ending closes it, whether it is still the tunnel or one left to
	// finish its streams after the hub asked for a new one.
	stop := context.AfterFunc(ctx, func() { _ = session.Close() })
	err = hubapi.ServeTunnel(session, r.tunnelHandler())
	if errors.Is(err, hubapi.ErrTunnelRedial) {
		return err
	}
	stop()
	_ = session.Close()
	return err
}
