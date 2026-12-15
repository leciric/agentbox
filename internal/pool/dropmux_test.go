//go:build linux

package pool

// DropMux closes the placement's mux, as a daemon's connection dying for
// good does, for the tests outside the package.
func DropMux(c *Client, id string) { c.dropMux(id) }
