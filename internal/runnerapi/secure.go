package runnerapi

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// PathSecure is a WebSocket on which the daemon speaks TLS 1.3 with the
// runner, each showing a certificate of the pool's (internal/poolkey): it is
// all that a runner with the pool's key serves, and what is inside is one of
// the Secure protocols, chosen by the handshake (ALPN). The hub sees the
// WebSocket, its times and sizes, and nothing of what it is for.
//
// Once the handshake is done the runner writes one line, empty when it takes
// the daemon, or why it doesn't; the daemon needn't wait for it, since it
// knows whom it is talking to already.
//
// A runner older than it, or with no key, serves everything else instead, and
// answers it 404 or StatusNoKey. One with a key answers everything else
// StatusSecureOnly.
const PathSecure = "/v1/runner/secure"

// SecureKeyEnv is where a runner finds its identity, or its pool's runner key,
// and SecureKeyFileEnv names a file that holds it instead.
const (
	SecureKeyEnv     = "AGENTBOX_RUNNER_KEY"
	SecureKeyFileEnv = "AGENTBOX_RUNNER_KEY_FILE"
)

const (
	// SecureMux is a mux, as on PathMux.
	SecureMux = "agentbox-mux/1"
	// SecureListen is what PathListen carries, after a line with a
	// ListenOpen.
	SecureListen = "agentbox-listen/1"
)

const (
	// StatusSecureOnly (426 Upgrade Required) is a runner with a key asked
	// for anything but PathSecure.
	StatusSecureOnly = 426
	// StatusNoKey (501 Not Implemented) is a runner with no key asked for
	// PathSecure.
	StatusNoKey = 501
)

// ListenOpen is the first line of a SecureListen connection: PathListen's
// path, which the hub needn't see.
type ListenOpen struct {
	Path string `json:"path"`
}

// WriteListenOpen writes o as the connection's first line.
func WriteListenOpen(w io.Writer, o ListenOpen) error {
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// ReadListenOpen reads the first line of a SecureListen connection.
func ReadListenOpen(r *bufio.Reader) (ListenOpen, error) {
	line, err := readLine(r)
	if err != nil {
		return ListenOpen{}, err
	}
	var o ListenOpen
	return o, json.Unmarshal([]byte(line), &o)
}

// readLine reads a line that fits r's buffer, without its end.
func readLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return "", errors.New("the first line is too long")
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(line), "\n"), nil
}
