//go:build unix

package cli

import (
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"

	"agentbox/internal/runnerapi"
)

// watchResize sends the terminal fd's size to resize each time it changes,
// until stop.
func watchResize(fd int, resize chan<- runnerapi.Resize) (stop func()) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGWINCH)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-sig:
				if cols, rows, err := term.GetSize(fd); err == nil {
					select {
					case resize <- runnerapi.Resize{Rows: rows, Cols: cols}:
					default:
					}
				}
			}
		}
	}()
	return func() { signal.Stop(sig); close(done) }
}
