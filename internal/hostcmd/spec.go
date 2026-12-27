// Package hostcmd runs a connector's command on the user's own computer: a
// stdio MCP server, like Roblox Studio's, that has to run where the user's
// programs do rather than in AgentBox's VM.
//
// It has two ends. Host is the computer's: the VM's supervisor runs it
// (internal/hostvm/chv), or the daemon itself where it runs on the computer
// or, on Windows, in AgentBox's WSL distro, which starts Windows programs too
// (windows.go).
// Link is the daemon's. The host dials the daemon, never the other way round,
// as it does to report its load or to serve phones: nothing in the VM is
// given a port that reaches the computer.
//
//	agent ─ relay ─ daemon (internal/connectors) ─ Link ═ vsock ═ Host ─ stdio ─ command
//
// The host runs only what the user approved on the host. The daemon says
// which connector to start, by its ID, and can't say what that runs: the
// command, its arguments and its variables' names come from the approval the
// host keeps (approvals.go), and the variables' values, which the daemon
// holds sealed and sends along, have to be the ones that were approved.
//
// What this doesn't protect against is who can already write the user's
// files: the approvals are one, in the user's home, which the VM mounts, as
// are the approved programs themselves and the user's shell profile. A
// project's chat has a shell in the VM as the user, so it is trusted this
// far; an agent's machine doesn't have the mount. On Windows the approvals are
// in the distro, where that shell is the daemon's own user.
package hostcmd

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// Spec is what a connector runs: an argv, never a shell's command line, and
// the names of the variables it is given.
type Spec struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []string `json:"env"`
	// Revision changes with the variables' values, which aren't here.
	Revision string `json:"revision,omitempty"`
}

// Fingerprint is the same for two specs that run the same thing: a changed
// command, argument or variable, name or value, needs approving again.
func (s Spec) Fingerprint() string {
	env := slices.Sorted(slices.Values(s.Env))
	b, _ := json.Marshal([]any{s.Command, append([]string{}, s.Args...), append([]string{}, env...), s.Revision})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Validate refuses what couldn't be run, or shown to the user as it is.
func (s Spec) Validate() error {
	switch {
	case strings.TrimSpace(s.Command) == "":
		return errors.New("say what to run: a program, like npx or /usr/bin/npx")
	case s.Command != strings.TrimSpace(s.Command):
		return errors.New("the command starts or ends with a space")
	case strings.Contains(s.Command, "/") && !strings.HasPrefix(s.Command, "/") && !strings.HasPrefix(s.Command, "~/") &&
		!driveCommand.MatchString(s.Command): // C:/x, which only a Host in WSL finds
		return fmt.Errorf("give %s's full path, or only its name when it is on your PATH", s.Command)
	case len(s.Args) > 200:
		return errors.New("more than 200 arguments")
	}
	size := 0
	for _, a := range append([]string{s.Command}, s.Args...) {
		if size += len(a); size > 32<<10 {
			return errors.New("the command line is longer than 32 KB")
		}
		// A line break or an escape would show the user another command than
		// the one it runs.
		if strings.ContainsFunc(a, func(r rune) bool { return r < ' ' || r == 0x7f || bidi(r) }) {
			return errors.New("the command and its arguments can't have line breaks or control characters")
		}
	}
	for i, n := range s.Env {
		if !envName.MatchString(n) {
			return fmt.Errorf("%q isn't an environment variable's name", n)
		}
		if slices.Contains(s.Env[:i], n) {
			return fmt.Errorf("%s is given twice", n)
		}
	}
	return nil
}

// bidi are the characters that reorder the text around them.
func bidi(r rune) bool {
	return r == 0x061c || r >= 0x200e && r <= 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}

// Line is the spec as a command line the user can read, and paste in a shell:
// what needs quotes has them.
func (s Spec) Line() string {
	parts := []string{quote(s.Command)}
	for _, a := range s.Args {
		parts = append(parts, quote(a))
	}
	return strings.Join(parts, " ")
}

var plain = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./~-]+$`)

func quote(s string) string {
	if plain.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Supported says whether commands can run on a computer with this OS yet.
func Supported() bool { return runtime.GOOS == "linux" }

// digestRounds makes a guess at a short value from its digest slow, and a
// start none the slower for the user.
const digestRounds = 100_000

// digest is of the variables' values, to tell on the host that the daemon
// sends the approved ones without the host keeping them.
func digest(values map[string]string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	return hex.EncodeToString(salt) + ":" + hex.EncodeToString(derive(values, salt))
}

func sameDigest(want string, values map[string]string) bool {
	salted, sum, _ := strings.Cut(want, ":")
	salt, err := hex.DecodeString(salted)
	if err != nil || len(salt) == 0 {
		return false
	}
	have, err := hex.DecodeString(sum)
	return err == nil && subtle.ConstantTimeCompare(have, derive(values, salt)) == 1
}

func derive(values map[string]string, salt []byte) []byte {
	b, _ := json.Marshal(values) // keys sorted
	out, err := pbkdf2.Key(sha256.New, string(b), salt, digestRounds, sha256.Size)
	if err != nil {
		panic(err) // only a key length no hash has
	}
	return out
}

// sameNames says whether values has exactly the variables names lists.
func sameNames(names []string, values map[string]string) bool {
	return slices.Equal(slices.Sorted(slices.Values(names)), slices.Sorted(maps.Keys(values)))
}
