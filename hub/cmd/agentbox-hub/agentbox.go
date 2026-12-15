package main

// agentbox-hub --agentbox: the hub also runs an AgentBox daemon in its own
// process (an "AgentBox server"), with every agent on the hub's own pool, and
// serves it as one of its owner's environments (hub.ServeLocal). The daemon
// itself is in agentbox_daemon.go, the one file of the hub that imports the
// rest of AgentBox (TestHubImportsOnlyHubapi lets it), and only on Linux
// with -tags agentbox: without it, the hub builds from hub/ and hubapi/ alone,
// at half the size, as its image and npm packages do.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"agentbox/hub/internal/hub"
)

// agentboxEvery is how often --agentbox looks again for the hub's owner and
// pool, while it waits for them; a variable for tests.
var agentboxEvery = 10 * time.Second

// agentboxConfig is what --agentbox needs from the rest of the hub.
type agentboxConfig struct {
	dir   string // --agentbox-data
	store hub.Store
	srv   *hub.Server
	// hubURL is where the daemon reaches the hub's pool: its own listener,
	// on the loopback.
	hubURL string
	// phoneURL is where phones reach the daemon: the hub's /phone/.
	phoneURL string
	log      io.Writer
	// every is how often it looks again for the owner and the pool.
	every time.Duration
}

// checkAgentboxData is --agentbox-data made absolute and created: the
// daemon's agents' and leads' sockets go under it, whose paths are limited
// to 107 bytes, which daemon.Serve checks.
func checkAgentboxData(dir string) (string, error) {
	if dir == "" {
		return "", errors.New("--agentbox needs --agentbox-data, the directory the daemon keeps its data in")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return "", fmt.Errorf("--agentbox-data: %w", err)
	}
	return abs, nil
}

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

// loopbackURL is where this process reaches its own listener ln.
func loopbackURL(ln net.Listener) string {
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return "http://" + ln.Addr().String()
	}
	host := "127.0.0.1"
	if !addr.IP.IsUnspecified() && addr.IP != nil {
		host = addr.IP.String()
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(addr.Port))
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

// errOrNil is err's message, or "" for none.
func errOrNil(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
