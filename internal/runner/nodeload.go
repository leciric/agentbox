//go:build linux

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"agentbox/hubapi"
)

// The node's load: a container's /proc/stat and /proc/meminfo are its node's
// (the kernel doesn't namespace them, and the chart mounts no lxcfs), so
// every runner can say how busy its node is, and the hub's report shows the
// nodes that ran hot without ever asking Kubernetes. The runner reports it
// with its pod's own use every hubapi.PoolRunnerLoadEvery.

// cpuTimes is /proc/stat's first line: the node's CPU time, all of it and
// the idle part, in clock ticks.
type cpuTimes struct{ total, idle uint64 }

// parseCPUTimes reads the "cpu" line of /proc/stat: user nice system idle
// iowait irq softirq steal (guest time is in user already). Waiting on IO
// counts as idle.
func parseCPUTimes(stat string) (cpuTimes, bool) {
	line, _, _ := strings.Cut(stat, "\n")
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return cpuTimes{}, false
	}
	var t cpuTimes
	for i, v := range f[1:min(len(f), 9)] {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return cpuTimes{}, false
		}
		t.total += n
		if i == 3 || i == 4 { // idle, iowait
			t.idle += n
		}
	}
	return t, true
}

// busy is the part of the CPU time between a and b that wasn't idle, 0 to 100.
func busy(a, b cpuTimes) float64 {
	if b.total <= a.total || b.idle < a.idle {
		return 0
	}
	total, idle := float64(b.total-a.total), float64(b.idle-a.idle)
	return min(100, max(0, (total-idle)/total*100))
}

// memoryUsed is the node's memory in use, 0 to 100 %, and its size, from
// /proc/meminfo: MemTotal less MemAvailable, what the kernel can't hand out
// without swapping. ok is false when meminfo doesn't say.
func memoryUsed(meminfo string) (pct float64, total int64, ok bool) {
	kb := map[string]int64{}
	for _, line := range strings.Split(meminfo, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if f := strings.Fields(v); len(f) > 0 {
			n, _ := strconv.ParseInt(f[0], 10, 64)
			kb[k] = n
		}
	}
	avail, ok := kb["MemAvailable"]
	if kb["MemTotal"] <= 0 || !ok {
		return 0, 0, false
	}
	return min(100, max(0, float64(kb["MemTotal"]-avail)/float64(kb["MemTotal"])*100)), kb["MemTotal"] * 1024, true
}

// nodeLoad samples the node's CPU between two calls.
type nodeLoad struct {
	proc string // /proc
	prev cpuTimes
	ok   bool
}

// sample is the node's load since the last call, with the pod's latest use.
// The first call has no CPU to measure against, and answers ok false.
func (n *nodeLoad) sample(u *usageSampler) (hubapi.PoolRunnerLoad, bool) {
	cur, ok := parseCPUTimes(readFile(filepath.Join(n.proc, "stat")))
	if !ok {
		return hubapi.PoolRunnerLoad{}, false
	}
	prev, had := n.prev, n.ok
	n.prev, n.ok = cur, true
	if !had {
		return hubapi.PoolRunnerLoad{}, false
	}
	// Memory it can't read isn't 0 % used: no sample this time.
	mem, total, ok := memoryUsed(readFile(filepath.Join(n.proc, "meminfo")))
	if !ok {
		return hubapi.PoolRunnerLoad{}, false
	}
	out := hubapi.PoolRunnerLoad{NodeCPU: busy(prev, cur), NodeMemory: mem, NodeCores: runtime.NumCPU(), NodeMemoryBytes: total}
	if u != nil {
		pod := u.usage()
		out.PodCPU, out.PodMemory = max(0, pod.CPU), max(0, pod.Memory)
	}
	return out, true
}

// errNoLoad is a hub that doesn't take load reports: an older one.
var errNoLoad = errors.New("the hub doesn't take load reports")

// noLoadWait is how long a runner holds its reports after a hub answered it
// doesn't take them: during a rolling upgrade, an older replica may answer
// one and a newer the next.
const noLoadWait = 15 * time.Minute

// reportLoad sends the node's and the pod's load until ctx ends. A report
// that fails is dropped: the next is a minute away, and the load is no
// reason to keep a pod busy. A hub that doesn't take them is asked again
// after noLoadWait.
func (r *runner) reportLoad(ctx context.Context) {
	n := &nodeLoad{proc: "/proc"}
	n.sample(nil)
	t := time.NewTicker(hubapi.PoolRunnerLoadEvery)
	defer t.Stop()
	var holdUntil time.Time
	said := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		load, ok := n.sample(r.usage)
		if !ok || time.Now().Before(holdUntil) {
			continue
		}
		if err := sendLoad(ctx, r.cfg, r.claim.RunnerToken, load); errors.Is(err, errNoLoad) {
			holdUntil = time.Now().Add(noLoadWait)
			if !said {
				r.logf("the hub doesn't take load reports: asking again every %s", noLoadWait)
				said = true
			}
		} else if err != nil && ctx.Err() == nil {
			r.logf("reporting the node's load: %v", err)
		}
	}
}

func sendLoad(ctx context.Context, cfg Config, token string, load hubapi.PoolRunnerLoad) error {
	body, _ := json.Marshal(load)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.Hub+hubapi.PathPoolRunnerLoad, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := cfg.HTTP.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		return errNoLoad
	case resp.StatusCode >= 300:
		return fmt.Errorf("the hub answered %s", resp.Status)
	}
	return nil
}
