package pool

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"agentbox/internal/agentrt"
	"agentbox/internal/poolkey"
)

// An encrypted pool whose hub can't be reached says so, and is never reached
// the old way, which is in the clear.
func TestAnEncryptedPoolOutOfReachIsNeverReachedInTheClear(t *testing.T) {
	gone := httptest.NewServer(nil)
	url := gone.URL
	gone.Close()
	runner, err := poolkey.New()
	if err != nil {
		t.Fatal(err)
	}
	key, err := runner.ConnectKey("a computer")
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{Pool: Config{Name: "p", Hub: url, Token: "t", Key: key.String()}}
	for range 3 { // the first dial, the hub's gate, and after a probe
		if _, _, err := c.session(context.Background(), "x"); errors.Is(err, errNoMux) || !errors.Is(err, agentrt.ErrUnreachable) {
			t.Fatalf("session() = %v, want the hub out of reach and no old way", err)
		}
	}
}
