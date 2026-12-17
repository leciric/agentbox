package chv

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPrefixWriterSaysARepeatedLineOnceInAWhile: Cloud Hypervisor's "vsock:
// error reading from backing stream" line, one every 2 s for a week (363,000
// lines, 106 MB of vm.log), is written the first time and then once every
// noisyEvery with how many there were; every other line is written as it
// comes.
func TestPrefixWriterSaysARepeatedLineOnceInAWhile(t *testing.T) {
	var out bytes.Buffer
	now := time.Unix(1_764_600_000, 0)
	w := &prefixWriter{prefix: "cloud-hypervisor: ", w: &out, now: func() time.Time { return now }}
	const reset = "cloud-hypervisor: 12.3s: <vmm> WARN:virtio-devices/src/vsock/unix/muxer.rs:411 -- vsock: error reading from backing stream: lp=1025, rp=7777: Os { code: 104, kind: ConnectionReset }"
	for i := range 30 * 60 { // an hour of one every 2 s
		_, _ = fmt.Fprintf(w, "%s\n", strings.TrimPrefix(reset, "cloud-hypervisor: "))
		if i == 100 {
			_, _ = fmt.Fprint(w, "something else\nand half a ")
			_, _ = fmt.Fprint(w, "line\n")
		}
		now = now.Add(2 * time.Second)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var resets, others []string
	for _, l := range lines {
		if strings.Contains(l, "backing stream") {
			resets = append(resets, l)
		} else {
			others = append(others, l)
		}
	}
	if len(resets) != 6 || resets[0] != reset || !strings.HasSuffix(resets[1], "ConnectionReset } (300 like it in the last 10m0s)") {
		t.Errorf("an hour of resets wrote %d lines, want the first and one every ten minutes with its count:\n%s", len(resets), strings.Join(resets, "\n"))
	}
	if strings.Join(others, "|") != "cloud-hypervisor: something else|cloud-hypervisor: and half a line" {
		t.Errorf("other lines: %q", others)
	}
}
