// Command agentbox-hub runs a hub: accounts, and the environments (machines
// running AgentBox) that connect to it.
//
// It was `agentbox server` in the AgentBox repository, and is the same command
// with the same flags; only the binary it lives in changed.
package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"agentbox/hub/internal/hub"
)

// version is the hub's version, set with -ldflags "-X main.version=…".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := newRootCmd().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	root := newServerCmd()
	root.Use = "agentbox-hub"
	root.SilenceUsage, root.SilenceErrors = true, true
	root.Version = version
	return root
}

// dataDir is where the hub keeps its SQLite database when nothing says
// otherwise: AgentBox's own data directory, so a hub run on a machine that also
// runs AgentBox keeps its files in the familiar place.
func dataDir() string {
	if v := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(v) {
		return filepath.Join(v, "agentbox")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "agentbox"
	}
	return filepath.Join(home, ".local", "share", "agentbox")
}

func newServerCmd() *cobra.Command {
	var listen, db, web, cfZone, publicURL string
	var poolMax int
	var poolCost, poolRetention, metricsListen, internalListen string
	var pools, poolsFile string
	var everyoneAdmin bool
	var connectServices string
	var trustedProxies string
	var drainTimeout, drainDelay time.Duration
	var ts tailscaleFlags
	var openSignup bool
	var agentbox bool
	var agentboxData string
	var rf runnerFlags
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Run a hub: accounts, and the environments (machines running AgentBox) that connect to it",
		Long: `Runs a hub, which puts every environment you connect in one place: the app,
the CLI (agentbox login, --env) and a browser reach any of them through it.
Environments connect out to the hub with agentbox remote connect.

With no flags it keeps its data in SQLite, in AgentBox's data directory. The
first time it starts it prints a setup link: whoever opens it first becomes
the hub's owner, and approves every other device and environment that asks
to connect. agentbox-hub link prints another.

The hub serves plain HTTP. On a public machine, keep it on 127.0.0.1 and put
a TLS proxy such as Caddy in front of it, and give it its address with --url.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			out := cmd.ErrOrStderr()
			// Listen before the database is up, so the probes get an answer (503
			// until it is) instead of a refused connection, and a Postgres that
			// starts a little later than the hub doesn't crash-loop it.
			ln, err := net.Listen("tcp", listen)
			if err != nil {
				return err
			}
			var ready atomic.Pointer[http.Handler]
			srv := &http.Server{Addr: listen, ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if h := ready.Load(); h != nil {
					(*h).ServeHTTP(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, `{"status":"starting","error":"the hub is waiting for its database"}`)
			})}
			served := make(chan error, 1)
			go func() { served <- srv.Serve(ln) }()
			defer func() { _ = srv.Close() }()
			cluster, err := clusterConfig(cmp.Or(internalListen, os.Getenv("AGENTBOX_HUB_INTERNAL_LISTEN")), hubDatabase(db))
			if err != nil {
				return err
			}
			if agentbox {
				if !agentboxBuilt {
					return errors.New("--agentbox: this build of the hub has no AgentBox in it: use the hub's server image (packaging/hub/Dockerfile, target server), or build it on Linux with -tags agentbox")
				}
				if cluster != nil {
					return errors.New("--agentbox runs one AgentBox daemon, which owns its data: the hub can't run as one of several replicas (--internal-listen) with it")
				}
				if agentboxData, err = checkAgentboxData(agentboxData); err != nil {
					return err
				}
			}
			store, err := openStoreRetry(ctx, db, out, dbWait, dbBackoff)
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			publicURL = strings.TrimRight(cmp.Or(publicURL, os.Getenv("AGENTBOX_HUB_URL")), "/")
			var files fs.FS
			if web != "" {
				if _, err := os.Stat(filepath.Join(web, "index.html")); err != nil {
					return fmt.Errorf("%s has no index.html: build the web app in an AgentBox checkout with npm --prefix desktop run build", web)
				}
				files = os.DirFS(web)
			}
			if err := rf.fromEnv(cmd.Flags().Changed); err != nil {
				return err
			}
			s := &hub.Server{Store: store, Log: cmd.ErrOrStderr(), Web: files, Version: version, URL: publicURL}
			if cluster != nil {
				s.Cluster = cluster.Cluster
			}
			if poolMax == 0 {
				if v := os.Getenv("AGENTBOX_HUB_POOL_MAX"); v != "" {
					if poolMax, err = strconv.Atoi(v); err != nil || poolMax < 0 {
						return fmt.Errorf("$AGENTBOX_HUB_POOL_MAX is %q: the most runner pods at once, a number", v)
					}
				}
			}
			s.PoolMax = poolMax
			if s.PoolMax == 0 {
				s.PoolMax = rf.max
			}
			if v := cmp.Or(poolCost, os.Getenv("AGENTBOX_HUB_POOL_COST")); v != "" {
				if s.PoolCost, err = hub.ParsePoolCost(v); err != nil {
					return err
				}
			}
			if s.Pools, err = poolsConfig(pools, poolsFile); err != nil {
				return err
			}
			if s.PoolRetention, err = parseRetention(cmp.Or(poolRetention, os.Getenv("AGENTBOX_HUB_POOL_RETENTION"))); err != nil {
				return err
			}
			if s.Cloudflare, s.Tailscale, err = transportConfig(ts, cfZone); err != nil {
				return err
			}
			if s.Entra, err = entraConfig(); err != nil {
				return err
			}
			if s.GitHub, err = githubConfig(); err != nil {
				return err
			}
			if v := os.Getenv("AGENTBOX_HUB_EVERYONE_ADMIN"); v != "" && !cmd.Flags().Changed("everyone-admin") {
				if everyoneAdmin, err = strconv.ParseBool(v); err != nil {
					return fmt.Errorf("$AGENTBOX_HUB_EVERYONE_ADMIN is %q: true or false", v)
				}
			}
			if s.TrustedProxies, err = hub.ParseTrustedProxies(cmp.Or(trustedProxies, os.Getenv("AGENTBOX_HUB_TRUSTED_PROXIES"))); err != nil {
				return err
			}
			if s.AccountServices, err = hub.ParseAccountServices(cmp.Or(connectServices, os.Getenv("AGENTBOX_HUB_CONNECT_SERVICES"))); err != nil {
				return err
			}
			if s.EveryoneAdmin = everyoneAdmin; everyoneAdmin {
				_, _ = fmt.Fprintln(out, "Every signed-in user is an admin, with the owner's rights over the agent pool and the users")
			}
			if s.GitHub != nil && publicURL == "" {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Sign in with GitHub is on, but the hub has no public URL (--url or $AGENTBOX_HUB_URL): its callback URL is taken from each request's Host, which must match the one registered on GitHub")
			}
			if s.Entra != nil && publicURL == "" {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Sign in with Microsoft is on, but the hub has no public URL (--url or $AGENTBOX_HUB_URL): its redirect URI is taken from each request's Host, which must match the one registered in Entra ID")
			}
			if s.Cloudflare != nil || s.Tailscale != nil {
				go s.CleanTunnelsEvery(ctx, time.Hour)
			}
			if v := os.Getenv("AGENTBOX_HUB_DRAIN_TIMEOUT"); v != "" && !cmd.Flags().Changed("drain-timeout") {
				if drainTimeout, err = time.ParseDuration(v); err != nil {
					return fmt.Errorf("$AGENTBOX_HUB_DRAIN_TIMEOUT is %q: a duration, like 90s", v)
				}
			}
			if v := os.Getenv("AGENTBOX_HUB_DRAIN_DELAY"); v != "" && !cmd.Flags().Changed("drain-delay") {
				if drainDelay, err = time.ParseDuration(v); err != nil {
					return fmt.Errorf("$AGENTBOX_HUB_DRAIN_DELAY is %q: a duration, like 5s", v)
				}
			}
			s.DrainDelay = drainDelay
			// The heartbeat goes on while the replica drains: the others
			// still pass it requests for the tunnels it hasn't handed over.
			// Before it serves: until it has asked, it takes no token of an
			// account's computer.
			s.WatchAccounts(ctx)
			clusterCtx, stopCluster := context.WithCancel(context.WithoutCancel(ctx))
			defer stopCluster()
			var isrv *http.Server
			if cluster != nil {
				if err := s.Register(ctx); err != nil {
					return fmt.Errorf("recording this replica: %w", err)
				}
				go s.RunCluster(clusterCtx)
				iln, err := net.Listen("tcp", cluster.Listen)
				if err != nil {
					return fmt.Errorf("the internal address: %w", err)
				}
				isrv = &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: s.InternalHandler()}
				go func() { _ = isrv.Serve(iln) }()
				defer func() { _ = isrv.Close() }()
				_, _ = fmt.Fprintf(out, "Replica %s of the hub, reached by the others at %s\n", cluster.ID, cluster.Address)
			}
			// SIGTERM: stop being ready, hand the tunnels over to the other
			// replicas, finish what is in flight, then go.
			// The hub's AgentBox stops first: it reaches the pool through
			// this hub as it stops (rolling its jobs back), so the hub
			// serves on until it has. Its agents go on, on their runners.
			agentboxStopped := make(chan struct{})
			if !agentbox {
				close(agentboxStopped)
			}
			drained := make(chan struct{})
			go func() {
				defer close(drained)
				<-ctx.Done()
				start := time.Now()
				// Unready at once, while the hub's AgentBox stops
				// through it: the Service stops sending it new requests.
				s.StopReady()
				select {
				case <-agentboxStopped:
				case <-time.After(agentboxStopWait):
					_, _ = fmt.Fprintln(out, "the hub's AgentBox didn't stop in time")
				}
				_, _ = fmt.Fprintf(out, "Going away: draining for up to %s\n", drainTimeout)
				drain, cancel := context.WithTimeout(context.Background(), drainTimeout)
				defer cancel()
				// It goes on serving meanwhile, unready: a load balancer
				// slow to notice still gets answers.
				s.Drain(drain)
				_ = srv.Shutdown(drain)
				if isrv != nil {
					_ = isrv.Shutdown(drain)
				}
				s.Close()
				stopCluster()
				bye, cancelBye := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancelBye()
				if err := s.Deregister(bye); err != nil {
					_, _ = fmt.Fprintf(out, "forgetting this replica: %v\n", err)
				}
				_, _ = fmt.Fprintf(out, "Drained in %s\n", time.Since(start).Round(time.Millisecond))
			}()
			_, _ = fmt.Fprintf(out, "AgentBox hub %s listening on http://%s, with its data in %s\n", version, listen, databaseKind(hubDatabase(db)))
			switch {
			case s.Tailscale != nil:
				how := "the auth key in $AGENTBOX_HUB_TAILSCALE_AUTHKEY"
				if s.Tailscale.ClientID != "" {
					how = "keys from the OAuth client " + s.Tailscale.ClientID
				}
				_, _ = fmt.Fprintf(out, "Environments join the tailnet %s as %s, with %s: only its devices reach them\n", cmp.Or(s.Tailscale.Tailnet, "-"), cmp.Or(s.Tailscale.Tag, hub.DefaultTailscaleTag), how)
			case s.Cloudflare != nil:
				_, _ = fmt.Fprintf(out, "Environments' phones get addresses in the Cloudflare zone %s\n", s.Cloudflare.ZoneID)
			default:
				_, _ = fmt.Fprintln(out, "Environments' phones get no addresses from this hub: see --cloudflare-zone")
			}
			base := cmp.Or(publicURL, addressOf(listen))
			_, _ = fmt.Fprintf(out, "Open %s/hub/ to see its environments and devices\n", base)
			if n, err := store.CountUsers(ctx); err == nil && n == 0 {
				link, _, err := hub.NewSetupLink(ctx, store, base)
				if err != nil {
					return err
				}
				printSetupLink(out, link, true)
			}
			if addr := cmp.Or(metricsListen, os.Getenv("AGENTBOX_HUB_METRICS_LISTEN")); addr != "" {
				mln, err := net.Listen("tcp", addr)
				if err != nil {
					return fmt.Errorf("the metrics' address: %w", err)
				}
				msrv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: s.MetricsHandler()}
				go func() { _ = msrv.Serve(mln) }()
				defer func() { _ = msrv.Close() }()
				_, _ = fmt.Fprintf(out, "Prometheus metrics on %s/metrics\n", addressOf(addr))
			}
			local, err := rf.runners(ctx, s, cluster != nil)
			if err != nil {
				return err
			}
			h := s.Handler()
			ready.Store(&h)
			if local != nil {
				runnersDone := make(chan struct{})
				go func() { defer close(runnersDone); local.Run(ctx) }()
				defer func() { <-runnersDone }() // deleting an agent's files
			}
			var agentboxDone chan error
			if agentbox {
				agentboxDone = make(chan error, 1)
				go func() {
					defer close(agentboxStopped)
					agentboxDone <- runAgentbox(ctx, agentboxConfig{
						dir: agentboxData, store: store, srv: s, log: out, every: agentboxEvery,
						hubURL: loopbackURL(ln), phoneURL: base + hub.PathPhone,
					})
				}()
			}
			select {
			case err := <-served:
				if err != nil && !errors.Is(err, http.ErrServerClosed) {
					return err
				}
			case err := <-agentboxDone:
				// The daemon stopped by itself: the hub goes too, for
				// whatever runs it to start both again.
				if ctx.Err() == nil {
					return fmt.Errorf("the hub's AgentBox stopped: %v", cmp.Or(errOrNil(err), "it was asked to"))
				}
			}
			// Serve returns as Shutdown begins, which is after the daemon
			// stopped (or was given up on): wait for the drain.
			<-drained
			return nil
		},
	}
	f := cmd.PersistentFlags()
	f.StringVar(&db, "db", "", "the hub's database: postgres://… or sqlite:<path> (default: $AGENTBOX_HUB_DB, or SQLite in AgentBox's data directory)")
	cmd.Flags().StringVar(&listen, "listen", "127.0.0.1:8080", "the address to serve on")
	cmd.Flags().StringVar(&poolCost, "pool-cost", "", "what the agent pool's machines cost, as JSON (the Helm chart's hub.cost), which the console estimates the pool's cost from (default: $AGENTBOX_HUB_POOL_COST; none: not shown)")
	cmd.Flags().IntVar(&poolMax, "pool-max", 0, "the most runner pods the agent pool runs at once (KEDA's maxReplicaCount), which the console shows the pool against (default: $AGENTBOX_HUB_POOL_MAX; none: not shown)")
	cmd.Flags().StringVar(&pools, "pools", "", `the agent pools the hub serves, as a JSON list of {"name", "default" (true on the one that placements and runners naming no pool use; else the first), "description", "arch" (amd64, arm64), "isolation" (runc, kata), "spot", "nodeSize", "maxRunners", "encrypted" (true when its runners have a runner key), "cost"}, each with its own queue (default: $AGENTBOX_HUB_POOLS; none: one pool, called default)`)
	cmd.Flags().StringVar(&poolsFile, "pools-file", "", "a file holding --pools' JSON, such as one mounted from a ConfigMap (default: $AGENTBOX_HUB_POOLS_FILE)")
	cmd.Flags().StringVar(&poolRetention, "pool-retention", "", "how long the hub keeps an agent pool placement after it ended, for the console's history and report, like 90d or 720h; at least 1d (default: $AGENTBOX_HUB_POOL_RETENTION; none or 0: for ever)")
	cmd.Flags().StringVar(&metricsListen, "metrics-listen", "", "an address to serve the agent pool's Prometheus metrics on, at /metrics, apart from the hub's own, like 0.0.0.0:9090 (default: $AGENTBOX_HUB_METRICS_LISTEN; none: not served)")
	cmd.Flags().StringVar(&internalListen, "internal-listen", "", "run as one of several replicas on one Postgres database, serving the others on this address, like 0.0.0.0:8081: with $AGENTBOX_HUB_INTERNAL_SECRET (or the file $AGENTBOX_HUB_INTERNAL_SECRET_FILE), the same on each, $AGENTBOX_HUB_REPLICA_ID (default: the hostname) and $AGENTBOX_HUB_REPLICA_HOST, where the others reach this one, on the same port (default: the hostname; or all of it in $AGENTBOX_HUB_REPLICA_ADDRESS, host:port) (default: $AGENTBOX_HUB_INTERNAL_LISTEN; none: the only replica)")
	cmd.Flags().DurationVar(&drainTimeout, "drain-timeout", 90*time.Second, "how long the hub takes, when it is told to stop, to hand its tunnels over to the other replicas and finish the requests in flight (default: $AGENTBOX_HUB_DRAIN_TIMEOUT, or 90s)")
	cmd.Flags().DurationVar(&drainDelay, "drain-delay", 0, "how long the hub, told to stop, goes on serving as before but unready (/readyz answers 503), for its load balancer to stop sending it anything new, before it hands its tunnels over: part of --drain-timeout (default: $AGENTBOX_HUB_DRAIN_DELAY, or none)")
	cmd.Flags().StringVar(&trustedProxies, "trusted-proxies", "", "the addresses or ranges (10.0.0.0/8), separated by commas, of the proxies in front of the hub, such as an Ingress controller, whose X-Forwarded-For says who a request is from: the limits on failed sign-ins and phones' pairing codes count each client by it, not all of them as the proxy (default: $AGENTBOX_HUB_TRUSTED_PROXIES; none: every request is from the address it came from)")
	cmd.Flags().StringVar(&connectServices, "connect-services", "", "the AgentBox Connect services whose accounts the hub's admins may put it on, separated by commas (default: $AGENTBOX_HUB_CONNECT_SERVICES, or https://connect.useagentbox.dev)")
	cmd.Flags().BoolVar(&everyoneAdmin, "everyone-admin", false, "give every signed-in user the owner's rights, for a team's hub: the agent pool (its tokens, agents, graph, history and report) and adding and removing users; only the owner can't be removed and is signed in by a setup link (default: $AGENTBOX_HUB_EVERYONE_ADMIN, or false)")
	cmd.Flags().BoolVar(&agentbox, "agentbox", false, "also run an AgentBox in the hub's process, an environment of the hub's owner with every agent on the hub's pool, reached through the hub by the app, a browser and phones (at /phone/); it waits for the hub's owner and its pool's runner secret")
	cmd.Flags().StringVar(&agentboxData, "agentbox-data", "/var/lib/agentbox", "with --agentbox, the directory the AgentBox keeps its configuration, data and projects in")
	rf.add(cmd.Flags())
	cmd.Flags().StringVar(&web, "web", "", "a directory with the web app to serve at /")
	f.StringVar(&publicURL, "url", "", "the hub's address as others reach it, like https://hub.example.com, for the links it prints and makes (default: $AGENTBOX_HUB_URL, or the address it listens on)")
	cmd.Flags().BoolVar(&openSignup, "open-signup", false, "")
	_ = cmd.Flags().MarkDeprecated("open-signup", "there are no sign-ups: devices connect by being approved, and the flag does nothing")
	cmd.Flags().StringVar(&cfZone, "cloudflare-zone", "", "the ID of the Cloudflare zone environments' phone addresses are made in, with an API token in $AGENTBOX_HUB_CLOUDFLARE_TOKEN or the file $AGENTBOX_HUB_CLOUDFLARE_TOKEN_FILE (default: $AGENTBOX_HUB_CLOUDFLARE_ZONE; none: no addresses)")
	cmd.Flags().StringVar(&ts.transport, "transport", "", "how environments' devices reach them directly: cloudflare, a tunnel in --cloudflare-zone, or tailscale, a node in --tailscale-tailnet (default: $AGENTBOX_HUB_TRANSPORT, or cloudflare)")
	cmd.Flags().StringVar(&ts.tailnet, "tailscale-tailnet", "", "with --transport tailscale, the tailnet environments join, as its admin console names it (default: $AGENTBOX_HUB_TAILSCALE_TAILNET, or \"-\", the key's own)")
	cmd.Flags().StringVar(&ts.tag, "tailscale-tag", "", "with --transport tailscale, the tag environments' nodes get (default: $AGENTBOX_HUB_TAILSCALE_TAG, or "+hub.DefaultTailscaleTag+")")
	cmd.Flags().StringVar(&ts.clientID, "tailscale-oauth-client", "", "with --transport tailscale, the ID of an OAuth client that makes each environment a key, with its secret in $AGENTBOX_HUB_TAILSCALE_OAUTH_SECRET or the file $AGENTBOX_HUB_TAILSCALE_OAUTH_SECRET_FILE (default: $AGENTBOX_HUB_TAILSCALE_OAUTH_CLIENT; none: the auth key in $AGENTBOX_HUB_TAILSCALE_AUTHKEY or the file $AGENTBOX_HUB_TAILSCALE_AUTHKEY_FILE)")
	cmd.AddCommand(newServerUserCmd(&db), newLinkCmd(&db, &publicURL), newPoolCmd(&db, &publicURL), newInstallCmd(), newUninstallCmd(), newDiskCmd())
	return cmd
}

// Waiting for the database: Postgres in the same Helm release often starts a
// little after the hub.
var (
	dbWait    = 5 * time.Minute
	dbBackoff = time.Second
)

// openStoreRetry is openStore, but a Postgres that isn't answering yet is retried
// with a growing pause (up to 15 s), one log line per attempt, for up to wait.
func openStoreRetry(ctx context.Context, db string, out io.Writer, wait, backoff time.Duration) (*hub.SQLStore, error) {
	deadline := time.Now().Add(wait)
	for attempt := 1; ; attempt++ {
		store, err := openStore(ctx, db)
		if err == nil || !strings.HasPrefix(hubDatabase(db), "postg") {
			return store, err
		}
		if ctx.Err() != nil || time.Now().Add(backoff).After(deadline) {
			return nil, fmt.Errorf("the database didn't come up in %s: %w", wait, err)
		}
		_, _ = fmt.Fprintf(out, "database not ready (attempt %d): %s; retrying in %s\n", attempt, strings.Join(strings.Fields(err.Error()), " "), backoff)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 15*time.Second)
	}
}

func openStore(ctx context.Context, db string) (*hub.SQLStore, error) {
	dsn := hubDatabase(db)
	if path, ok := strings.CutPrefix(dsn, "sqlite:"); ok {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
	}
	return hub.OpenStore(ctx, dsn)
}

// newLinkCmd prints a setup link, for a hub whose first one was lost, or
// whose owner lost every device.
func newLinkCmd(db, publicURL *string) *cobra.Command {
	return &cobra.Command{
		Use:   "link",
		Short: "Print a one-time setup link: it claims a hub with no owner, or signs its owner in once",
		Long: `Prints a one-time setup link, and makes the earlier ones stop working.

On a hub with no owner, whoever opens it first becomes the owner. On a hub
with one, it signs the owner in once, within 15 minutes: for when every
device they had is gone. Run it on the hub's machine, with the hub's --db.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := openStore(cmd.Context(), *db)
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			base := cmp.Or(*publicURL, os.Getenv("AGENTBOX_HUB_URL"), "http://localhost:8080")
			link, claim, err := hub.NewSetupLink(cmd.Context(), store, base)
			if err != nil {
				return err
			}
			printSetupLink(cmd.OutOrStdout(), link, claim)
			if *publicURL == "" && os.Getenv("AGENTBOX_HUB_URL") == "" {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "(Not at localhost:8080? Give the hub's address with --url, or change it in the link: everything after # is what counts.)")
			}
			return nil
		},
	}
}

func printSetupLink(out io.Writer, link string, claim bool) {
	if claim {
		_, _ = fmt.Fprintf(out, "\nThis hub has no owner yet. Whoever opens this link first becomes its owner:\n\n  %s\n\n", link)
	} else {
		_, _ = fmt.Fprintf(out, "\nThis link signs the hub's owner in, once, in the next 15 minutes:\n\n  %s\n\n", link)
	}
	if rows, err := hub.QR(link); err == nil {
		_, _ = fmt.Fprint(out, hub.TerminalQR(rows))
	}
	_, _ = fmt.Fprintln(out, "\nIt works once, and a newer one replaces it. Paste it into the AgentBox app's “Connect to a hub”, or open it in a browser.")
}

// addressOf is where a hub listening on listen is reached from: the address
// itself, or this machine's LAN address when it listens on all of them.
func addressOf(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "http://" + listen
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "localhost"
		if ip := lanAddress(); ip != "" {
			host = ip
		}
	case "127.0.0.1", "::1":
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// lanAddress is this machine's first private IPv4 address, or "".
func lanAddress() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			return n.IP.String()
		}
	}
	return ""
}

// tailscaleFlags are --transport and the --tailscale-* flags.
type tailscaleFlags struct {
	transport, tailnet, tag, clientID string
}

// transportConfig is how environments' devices reach them: Cloudflare
// Tunnels (the default), or the hub's tailnet with --transport tailscale. A
// hub on Tailscale keeps its Cloudflare zone, when it still has one, only to
// remove the tunnels it made before.
func transportConfig(f tailscaleFlags, cfZone string) (*hub.Cloudflare, *hub.Tailscale, error) {
	transport := strings.ToLower(cmp.Or(f.transport, os.Getenv("AGENTBOX_HUB_TRANSPORT"), "cloudflare"))
	if transport != "cloudflare" && transport != "tailscale" {
		return nil, nil, fmt.Errorf("--transport %s isn't one: use cloudflare or tailscale", transport)
	}
	cf, err := cloudflareConfig(cfZone)
	if err != nil || transport == "cloudflare" {
		return cf, nil, err
	}
	ts, err := tailscaleConfig(f)
	if err != nil {
		return nil, nil, err
	}
	return cf, ts, nil
}

// tailscaleConfig is the tailnet the hub puts environments in. Its secrets,
// an auth key or an OAuth client's secret, come from the environment or a
// file, never from a flag, and are never printed.
func tailscaleConfig(f tailscaleFlags) (*hub.Tailscale, error) {
	ts := &hub.Tailscale{
		Tailnet:  cmp.Or(f.tailnet, os.Getenv("AGENTBOX_HUB_TAILSCALE_TAILNET")),
		Tag:      cmp.Or(f.tag, os.Getenv("AGENTBOX_HUB_TAILSCALE_TAG")),
		ClientID: cmp.Or(f.clientID, os.Getenv("AGENTBOX_HUB_TAILSCALE_OAUTH_CLIENT")),
	}
	var err error
	if ts.AuthKey, err = secret("AGENTBOX_HUB_TAILSCALE_AUTHKEY", "the Tailscale auth key"); err != nil {
		return nil, err
	}
	if ts.ClientSecret, err = secret("AGENTBOX_HUB_TAILSCALE_OAUTH_SECRET", "the Tailscale OAuth client's secret"); err != nil {
		return nil, err
	}
	if ts.Tag != "" && !strings.HasPrefix(ts.Tag, "tag:") {
		return nil, fmt.Errorf("--tailscale-tag %s isn't a tag: tags start with tag:, like %s", ts.Tag, hub.DefaultTailscaleTag)
	}
	switch {
	case ts.ClientID != "" && ts.ClientSecret == "":
		return nil, errors.New("a Tailscale OAuth client, but not its secret: set $AGENTBOX_HUB_TAILSCALE_OAUTH_SECRET or $AGENTBOX_HUB_TAILSCALE_OAUTH_SECRET_FILE")
	case ts.ClientID == "" && ts.ClientSecret != "":
		return nil, errors.New("a Tailscale OAuth client's secret, but not its ID: set --tailscale-oauth-client or $AGENTBOX_HUB_TAILSCALE_OAUTH_CLIENT")
	case ts.ClientID != "" && ts.AuthKey != "":
		return nil, errors.New("both a Tailscale auth key and an OAuth client: give the hub one of them")
	case ts.ClientID == "" && ts.AuthKey == "":
		return nil, errors.New("--transport tailscale needs a way to put environments in the tailnet: an auth key in $AGENTBOX_HUB_TAILSCALE_AUTHKEY, or an OAuth client (--tailscale-oauth-client, with its secret in $AGENTBOX_HUB_TAILSCALE_OAUTH_SECRET)")
	case ts.AuthKey != "" && !strings.HasPrefix(ts.AuthKey, "tskey-auth-"):
		return nil, errors.New("$AGENTBOX_HUB_TAILSCALE_AUTHKEY isn't an auth key: those start with tskey-auth-")
	}
	return ts, nil
}

// secret is the value of the variable name, or of the file its _FILE
// variable names (a mounted secret, say).
func secret(name, what string) (string, error) {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v, nil
	}
	file := os.Getenv(name + "_FILE")
	if file == "" {
		return "", nil
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("%s: %w", what, err)
	}
	return strings.TrimSpace(string(b)), nil
}

// replicaCluster is the hub's Cluster, and where it listens for the others.
type replicaCluster struct {
	*hub.Cluster
	Listen string
}

// clusterConfig makes the hub one replica of several, when it is given an
// internal address to listen on; nil otherwise.
func clusterConfig(listen, dsn string) (*replicaCluster, error) {
	if listen == "" {
		return nil, nil
	}
	if !strings.HasPrefix(dsn, "postgres") {
		return nil, errors.New("several replicas of the hub (--internal-listen) share a Postgres database: SQLite is one process's")
	}
	sec, err := secret("AGENTBOX_HUB_INTERNAL_SECRET", "the replicas' shared secret")
	if err != nil {
		return nil, err
	}
	if len(sec) < 16 {
		return nil, errors.New("several replicas of the hub (--internal-listen) need a shared secret of 16 characters or more in $AGENTBOX_HUB_INTERNAL_SECRET or the file $AGENTBOX_HUB_INTERNAL_SECRET_FILE")
	}
	host, _ := os.Hostname()
	id := cmp.Or(strings.TrimSpace(os.Getenv("AGENTBOX_HUB_REPLICA_ID")), host)
	if id == "" {
		return nil, errors.New("set $AGENTBOX_HUB_REPLICA_ID: this replica's name, unique among them")
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, fmt.Errorf("--internal-listen %q: %w", listen, err)
	}
	// Its pod's IP, as the downward API gives it: v4 or v6, joined here.
	address := cmp.Or(strings.TrimSpace(os.Getenv("AGENTBOX_HUB_REPLICA_ADDRESS")),
		net.JoinHostPort(cmp.Or(strings.TrimSpace(os.Getenv("AGENTBOX_HUB_REPLICA_HOST")), host), port))
	if _, _, err := net.SplitHostPort(address); err != nil {
		return nil, fmt.Errorf("$AGENTBOX_HUB_REPLICA_ADDRESS %q: host:port, where the other replicas reach this one: %w", address, err)
	}
	return &replicaCluster{Cluster: &hub.Cluster{ID: id, Address: address, Secret: sec}, Listen: listen}, nil
}

// entraConfig is the hub's Entra ID app registration, for Sign in with
// Microsoft, or nil when none is set. The client secret, like the other
// secrets, comes from the environment or a file, never a flag.
func entraConfig() (*hub.Entra, error) {
	tenant := strings.TrimSpace(os.Getenv("AGENTBOX_HUB_ENTRA_TENANT"))
	clientID := strings.TrimSpace(os.Getenv("AGENTBOX_HUB_ENTRA_CLIENT_ID"))
	clientSecret, err := secret("AGENTBOX_HUB_ENTRA_CLIENT_SECRET", "the Entra client secret")
	if err != nil {
		return nil, err
	}
	if tenant == "" && clientID == "" && clientSecret == "" {
		return nil, nil
	}
	if tenant == "" {
		return nil, errors.New("an Entra client ID or secret, but no tenant: set $AGENTBOX_HUB_ENTRA_TENANT to the directory (tenant) ID")
	}
	e, err := hub.NewEntra(tenant, clientID, clientSecret)
	if err != nil {
		return nil, fmt.Errorf("%w (set $AGENTBOX_HUB_ENTRA_TENANT, $AGENTBOX_HUB_ENTRA_CLIENT_ID and $AGENTBOX_HUB_ENTRA_CLIENT_SECRET or $AGENTBOX_HUB_ENTRA_CLIENT_SECRET_FILE)", err)
	}
	return e, nil
}

// githubConfig is the hub's GitHub OAuth app, for Sign in with GitHub, or nil
// when none is set. Its callback URL is the hub's URL followed by
// /hub/auth/github/callback.
func githubConfig() (*hub.GitHub, error) {
	clientID := strings.TrimSpace(os.Getenv("AGENTBOX_HUB_GITHUB_CLIENT_ID"))
	clientSecret, err := secret("AGENTBOX_HUB_GITHUB_CLIENT_SECRET", "the GitHub client secret")
	if err != nil {
		return nil, err
	}
	if clientID == "" && clientSecret == "" {
		return nil, nil
	}
	g, err := hub.NewGitHub(clientID, clientSecret)
	if err != nil {
		return nil, fmt.Errorf("%w (set $AGENTBOX_HUB_GITHUB_CLIENT_ID and $AGENTBOX_HUB_GITHUB_CLIENT_SECRET or $AGENTBOX_HUB_GITHUB_CLIENT_SECRET_FILE)", err)
	}
	return g, nil
}

// cloudflareConfig is where the hub makes environments' addresses for phones,
// or nil for none. The API token comes from the environment, or a file such
// as a mounted secret, never from a flag, which other users of the machine
// could read.
func cloudflareConfig(zoneFlag string) (*hub.Cloudflare, error) {
	zone := cmp.Or(zoneFlag, os.Getenv("AGENTBOX_HUB_CLOUDFLARE_ZONE"))
	token := os.Getenv("AGENTBOX_HUB_CLOUDFLARE_TOKEN")
	if file := os.Getenv("AGENTBOX_HUB_CLOUDFLARE_TOKEN_FILE"); file != "" && token == "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("the Cloudflare API token: %w", err)
		}
		token = strings.TrimSpace(string(b))
	}
	switch {
	case zone == "" && token == "":
		return nil, nil
	case zone == "":
		return nil, errors.New("a Cloudflare API token, but no zone to make addresses in: set --cloudflare-zone or $AGENTBOX_HUB_CLOUDFLARE_ZONE to the zone's ID")
	case token == "":
		return nil, errors.New("a Cloudflare zone, but no API token: set $AGENTBOX_HUB_CLOUDFLARE_TOKEN or $AGENTBOX_HUB_CLOUDFLARE_TOKEN_FILE")
	}
	return &hub.Cloudflare{Token: token, ZoneID: zone}, nil
}

func hubDatabase(flag string) string {
	if flag != "" {
		return flag
	}
	if env := os.Getenv("AGENTBOX_HUB_DB"); env != "" {
		return env
	}
	return "sqlite:" + filepath.Join(dataDir(), "hub.db")
}

func databaseKind(dsn string) string {
	if strings.HasPrefix(dsn, "sqlite:") {
		return "SQLite (" + strings.TrimPrefix(dsn, "sqlite:") + ")"
	}
	return "Postgres"
}

func newServerUserCmd(db *string) *cobra.Command {
	cmd := &cobra.Command{Use: "user", Short: "Manage the accounts made before pairing, which sign in with a password"}
	add := &cobra.Command{
		Use:    "add",
		Short:  "Gone: accounts aren't made with a password any more",
		Hidden: true,
		RunE: func(*cobra.Command, []string) error {
			return errors.New("accounts aren't made with a password any more: the hub's owner is whoever opens its setup link first (agentbox-hub link prints one), and every other device is approved from one already connected")
		},
		DisableFlagParsing: true,
	}

	var resetEmail string
	var resetStdin bool
	password := &cobra.Command{
		Use:   "password",
		Short: "Set an account's password, and sign it out everywhere",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := openStore(cmd.Context(), *db)
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			pw, err := readPassword(cmd, resetStdin, true)
			if err != nil {
				return err
			}
			u, err := hub.ResetPassword(cmd.Context(), store, resetEmail, pw)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Set a new password for %s, and ended its sessions: sign in again everywhere\n", u.Email)
			return nil
		},
	}
	password.Flags().StringVar(&resetEmail, "email", "", "the account's email")
	password.Flags().BoolVar(&resetStdin, "password-stdin", false, "read the new password from stdin")
	_ = password.MarkFlagRequired("email")
	cmd.AddCommand(add, password)
	return cmd
}

// readPassword reads a password from stdin, or asks for it (twice when confirm is set).
func readPassword(cmd *cobra.Command, fromStdin, confirm bool) (string, error) {
	if fromStdin {
		line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	password, err := readSecret("Password: ")
	if err != nil {
		return "", err
	}
	if confirm {
		again, err := readSecret("Password again: ")
		if err != nil {
			return "", err
		}
		if again != password {
			return "", errors.New("the passwords differ")
		}
	}
	return password, nil
}

// readSecret asks for something that shouldn't echo.
func readSecret(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("stdin is not a terminal: use --password-stdin")
	}
	fmt.Fprint(os.Stderr, prompt)
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return string(b), err
}

// poolsConfig reads the hub's pools: --pools or $AGENTBOX_HUB_POOLS, or the
// file --pools-file or $AGENTBOX_HUB_POOLS_FILE names; none is nil, one
// pool called default.
func poolsConfig(inline, file string) ([]hub.HubPool, error) {
	inline = cmp.Or(inline, os.Getenv("AGENTBOX_HUB_POOLS"))
	file = cmp.Or(file, os.Getenv("AGENTBOX_HUB_POOLS_FILE"))
	switch {
	case strings.TrimSpace(inline) != "" && file != "":
		return nil, errors.New("the hub's pools are given twice, inline ($AGENTBOX_HUB_POOLS, --pools) and in a file ($AGENTBOX_HUB_POOLS_FILE, --pools-file): give one")
	case file != "":
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("the hub's pools: %w", err)
		}
		return hub.ParsePools(string(data))
	case strings.TrimSpace(inline) != "":
		return hub.ParsePools(inline)
	}
	return nil, nil
}

// parseRetention reads --pool-retention: a Go duration (720h) or whole days
// (90d); "" or 0 keeps placements for ever.
func parseRetention(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if v == "" || v == "0" {
		return 0, nil
	}
	var d time.Duration
	var err error
	if days, ok := strings.CutSuffix(v, "d"); ok {
		var n int
		n, err = strconv.Atoi(days)
		d = time.Duration(n) * 24 * time.Hour
	} else {
		d, err = time.ParseDuration(v)
	}
	if err != nil || d < 0 {
		return 0, fmt.Errorf("the pool's retention is %q: a number of days (90d) or a duration (720h), or 0 for ever", v)
	}
	if d > 0 && d < hub.MinPoolRetention {
		return 0, fmt.Errorf("the pool's retention is %q: at least 1d, so that a daemon's retry still finds its placement", v)
	}
	return d, nil
}
