//go:build linux

package cli

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestPrepareCommandRunsElsewhereWithoutCoreDumps(t *testing.T) {
	wd, _ := os.Getwd()
	out, err := prepareCommand(context.Background(), `pwd; ulimit -c`).Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(out))
	if len(lines) != 2 || lines[1] != "0" {
		t.Fatalf("output %q: want a directory and a core limit of 0", out)
	}
	if lines[0] == wd {
		t.Errorf("ran in the working directory %s", wd)
	}
}
