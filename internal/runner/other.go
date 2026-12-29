//go:build !linux

// Package runner is agentbox runner, which runs in a pool's pod: on Linux only.
package runner

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

// Config is how a runner runs (see runner.go, on Linux).
type Config struct {
	Hub, Secret, Hostname, Version, Key string
	Workspace, SecretsDir, AgentSocket  string
	ClaimFor, IdleAfter, PushEvery      time.Duration
	Prepare                             func(context.Context) error
	ReadyFile                           string
	HTTP                                *http.Client
	Log                                 io.Writer
}

// ErrNothingToClaim is what Run ends with when nothing was there to claim.
var ErrNothingToClaim = errors.New("nothing to claim")

// Run fails: a runner runs in a Linux pod.
func Run(context.Context, Config) error {
	return errors.New("agentbox runner runs on Linux, in a pool's pod")
}
