package runners

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Docker runs the docker command and answers what it printed; stdin is what
// it reads, if anything.
type Docker func(ctx context.Context, stdin string, args ...string) (string, error)

func dockerCommand(ctx context.Context, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("there is no docker command on this machine: install Docker")
	}
	if args[0] == "logs" { // a container's log is on both
		out.Write(errs.Bytes())
	}
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		said := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(errs.String()), "error: "))
		if len(said) > 2000 {
			said = "…" + said[len(said)-2000:]
		}
		return out.String(), &commandError{args[0], err, said}
	}
	return out.String(), nil
}

// commandError is a docker command that failed, and what it said.
type commandError struct {
	command string
	err     error
	said    string
}

func (e *commandError) Error() string {
	return strings.TrimSuffix(fmt.Sprintf("docker %s: %v: %s", e.command, e.err, e.said), ": ")
}

func (e *commandError) Unwrap() error { return e.err }
