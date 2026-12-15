//go:build !linux || noagentbox

package main

import (
	"context"
	"errors"
	"time"
)

// agentboxBuilt says this hub can run an AgentBox (--agentbox): this build
// has no daemon in it.
const agentboxBuilt = false

const agentboxStopWait = 30 * time.Second

func runAgentbox(context.Context, agentboxConfig) error {
	return errors.New("this build of the hub has no AgentBox in it")
}
