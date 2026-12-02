package agentrt

import (
	"io"

	"agentbox/internal/incus"
)

// Incus is the Runtime of machines that are Incus instances on this host, with
// every capability: Devices, Snapshots and Storage. Its methods are
// incus.Client's, but for UserStart and UserArgs, which only translate.
type Incus struct {
	incus.Client
}

var (
	_ Runtime   = Incus{}
	_ Devices   = Incus{}
	_ Snapshots = Incus{}
	_ Storage   = Incus{}
)

// UserStart is incus.Client.UserStart, which streams through Incus' API.
func (i Incus) UserStart(name, user, command string, stderr io.Writer) (*Proc, error) {
	p, err := i.Client.UserStart(name, user, command, stderr)
	if err != nil {
		return nil, err
	}
	return &Proc{Stdin: p.Stdin, Stdout: p.Stdout, Running: p}, nil
}

// UserArgs is `incus exec name -t|-T -- runuser -l user -c command`.
func (i Incus) UserArgs(name, user, command string, tty bool) []string {
	terminal := "-T"
	if tty {
		terminal = "-t"
	}
	return []string{i.Path(), "exec", name, terminal, "--", "runuser", "-l", user, "-c", command}
}

// RootArgs is `incus exec name -T -- bash -c command`.
func (i Incus) RootArgs(name, command string) []string {
	return []string{i.Path(), "exec", name, "-T", "--", "bash", "-c", command}
}

// IncusOf is the Incus client behind rt, for what only machines that are
// Incus instances have, such as the base image they are copied from
// (internal/image), or behind a Placed runtime's Local; ok is false for any
// other runtime.
func IncusOf(rt Runtime) (c incus.Client, ok bool) {
	switch i := rt.(type) {
	case Placed:
		return IncusOf(i.Local)
	case Incus:
		return i.Client, true
	case *Incus:
		if i != nil {
			return i.Client, true
		}
	}
	return incus.Client{}, false
}
