//go:build !unix

package cli

import "agentbox/internal/runnerapi"

// watchResize has nothing to watch where there is no SIGWINCH: the terminal
// keeps the size it started with.
func watchResize(int, chan<- runnerapi.Resize) (stop func()) { return func() {} }
