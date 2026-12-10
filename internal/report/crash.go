package report

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"agentbox/internal/api"
)

// Crash records: the daemon's own crashes, which no client sees happen. Each
// is a file in the crashes folder, kept until a daemon sends it as an error
// report, which the next one does as it starts.
//
// Three things leave one:
//   - a panic the daemon recovered from, in an API handler (Panic);
//   - a crash it couldn't recover from, an unrecovered panic or a fatal
//     runtime error, whose traceback the Go runtime also writes to crash.out
//     (CrashOutput, runtime/debug.SetCrashOutput), so it is there however the
//     daemon was started and wherever its stderr went;
//   - a daemon that went without stopping and without a traceback (killed,
//     or out of memory): its run marker, running.json, is still there for the
//     next one, on the same boot. A machine that restarted isn't a crash.

// The kinds of crash.
const (
	CrashPanic = "panic" // recovered: the daemon carried on
	CrashFatal = "fatal" // the runtime's traceback: the daemon died of it
	CrashDied  = "died"  // gone without a traceback or stopping
)

// MaxCrashes is how many crash records are kept unsent: the newest.
const MaxCrashes = 5

// maxCrashStack is how much of a traceback a record keeps: its beginning,
// where the panic and the goroutine that crashed are. With GOTRACEBACK=all
// every other goroutine follows, which a report has no room for.
const maxCrashStack = 64 << 10

// Crash is one crash of the daemon.
type Crash struct {
	Kind    string    `json:"kind"`
	At      time.Time `json:"at"`      // when it crashed, or when that was found
	Version string    `json:"version"` // of the daemon that crashed
	Started time.Time `json:"started,omitzero"`
	Value   string    `json:"value"` // the panic's value, or the first line of the traceback
	Where   string    `json:"where,omitempty"`
	Stack   string    `json:"stack,omitempty"`
	// Log and Kernel are what a CrashDied record has to go on: the end of
	// daemon.log from before the next daemon started, and the kernel's
	// out-of-memory lines.
	Log    string `json:"log,omitempty"`
	Kernel string `json:"kernel,omitempty"`
}

// Signature tells crashes apart: the same panic from the same place is one.
func (c Crash) Signature() string {
	return c.Kind + "|" + c.Value + "|" + crashFrame(c.Stack)
}

// crashFrame is the function a traceback crashed in: the first below its
// last panic, or the first that isn't the runtime's.
func crashFrame(stack string) string {
	var funcs []string
	for l := range strings.SplitSeq(stack, "\n") {
		// A traceback alternates a function's line with its file's, indented.
		if l == "" || strings.HasPrefix(l, "\t") || strings.HasPrefix(l, " ") || strings.HasPrefix(l, "goroutine ") {
			continue
		}
		funcs = append(funcs, l)
	}
	from := 0
	for i, f := range funcs {
		if strings.HasPrefix(f, "panic(") {
			from = i + 1
		}
	}
	for _, f := range funcs[from:] {
		if !strings.HasPrefix(f, "runtime.") && !strings.HasPrefix(f, "runtime/debug.") && !strings.HasPrefix(f, "panic") && !strings.HasPrefix(f, "fatal error") {
			if i := strings.LastIndex(f, "("); i > 0 {
				f = f[:i] // its arguments, pointers that differ each run
			}
			return f
		}
	}
	return ""
}

// Message is the report's one line about c.
func (c Crash) Message() string {
	switch c.Kind {
	case CrashPanic:
		return cut("The daemon panicked"+prefixed(" in ", c.Where)+": "+c.Value, 1000)
	case CrashFatal:
		return cut("The daemon crashed: "+c.Value, 1000)
	default:
		return "The daemon stopped unexpectedly, without a panic or shutting down (killed, or out of memory?)"
	}
}

// Sections are the report's sections about c: the crash and its traceback,
// and the daemon that crashed. Clean redacts them like any.
func (c Crash) Sections() []api.ReportSection {
	var detail strings.Builder
	fmt.Fprintf(&detail, "Daemon:   %s\n", cmp.Or(c.Version, "unknown"))
	if !c.Started.IsZero() {
		fmt.Fprintf(&detail, "Started:  %s\n", c.Started.UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(&detail, "Crashed:  %s", c.At.UTC().Format(time.RFC3339))
	if !c.Started.IsZero() && c.At.After(c.Started) {
		fmt.Fprintf(&detail, " (after %s)", c.At.Sub(c.Started).Round(time.Second))
	}
	if c.Kind == CrashDied {
		detail.WriteString(" or before; found by the next daemon")
	}
	what := c.Value
	if c.Stack != "" {
		what += "\n\n" + c.Stack
	}
	out := []api.ReportSection{
		{ID: api.ReportSectionError, Title: "The crash, in the daemon", Content: what},
		{ID: "daemon", Title: "The daemon that crashed", Content: detail.String()},
	}
	if c.Log != "" {
		out = append(out, api.ReportSection{ID: api.ReportSectionDaemonLog, Title: "The end of daemon.log, before the next start", Content: c.Log})
	}
	if c.Kernel != "" {
		out = append(out, api.ReportSection{ID: "kernel", Title: "The kernel's out-of-memory lines", Content: c.Kernel})
	}
	return out
}

func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// Crashes is the crashes folder.
type Crashes struct {
	Dir string
	// LogFile is the daemon's log: "died" records keep its end. "" for none.
	LogFile string
}

// diedLogLines is how many lines of daemon.log a "died" record keeps.
const diedLogLines = 40

// Record keeps c, unless a record of the same crash is already waiting, and
// keeps no more than MaxCrashes records. r redacts it before it's written:
// nothing unredacted is left on disk for longer than a crash takes.
func (cs Crashes) Record(r Redactor, c Crash) error {
	c.Value, c.Where, c.Stack = r.Redact(c.Value), r.Redact(c.Where), r.Redact(head(c.Stack, maxCrashStack))
	c.Log, c.Kernel = r.Redact(c.Log), r.Redact(c.Kernel)
	pending, err := cs.Pending()
	if err != nil {
		return err
	}
	for _, p := range pending {
		if p.Signature() == c.Signature() {
			return nil
		}
	}
	if err := os.MkdirAll(cs.Dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	name := filepath.Join(cs.Dir, fmt.Sprintf("crash-%d.json", c.At.UnixNano()))
	if err := writeFile(name, b); err != nil {
		return err
	}
	for len(pending) >= MaxCrashes {
		_ = os.Remove(pending[0].file)
		pending = pending[1:]
	}
	return nil
}

// PendingCrash is a crash record on disk.
type PendingCrash struct {
	Crash
	file string
}

// Remove drops the record, once it was sent or won't be.
func (p PendingCrash) Remove() error { return os.Remove(p.file) }

// Pending is the crash records waiting to be sent, oldest first. A record
// that can't be read is dropped.
func (cs Crashes) Pending() ([]PendingCrash, error) {
	files, err := filepath.Glob(filepath.Join(cs.Dir, "crash-*.json"))
	if err != nil {
		return nil, err
	}
	var out []PendingCrash
	for _, f := range files {
		b, err := os.ReadFile(f)
		var c Crash
		if err == nil {
			err = json.Unmarshal(b, &c)
		}
		if err != nil {
			_ = os.Remove(f)
			continue
		}
		out = append(out, PendingCrash{c, f})
	}
	slices.SortFunc(out, func(a, b PendingCrash) int { return a.At.Compare(b.At) })
	return out, nil
}

// marker is running.json: the daemon that's running, until it stops.
type marker struct {
	Version string    `json:"version"`
	PID     int       `json:"pid"`
	Boot    string    `json:"boot"`
	Started time.Time `json:"started"`
}

func (cs Crashes) markerPath() string { return filepath.Join(cs.Dir, "running.json") }

// Unclean reports whether the last daemon didn't stop as it should (its
// running.json is still there: it crashed, was killed, or the machine went
// down under it), with when it started if that can be read. Read before
// Start, which marks this one running. Whichever process it was: a machine
// that booted again may well give the next daemon the same PID.
func (cs Crashes) Unclean() (started time.Time, unclean bool) {
	b, err := os.ReadFile(cs.markerPath())
	if err != nil {
		return time.Time{}, false
	}
	var last marker
	_ = json.Unmarshal(b, &last)
	return last.Started, true
}

// CrashOutput is where the runtime writes a fatal traceback.
func (cs Crashes) CrashOutput() string { return filepath.Join(cs.Dir, "crash.out") }

// Start is a daemon starting: it records how the last one ended, if that was
// a crash, and marks this one running. boot is the machine's boot ID ("" when
// unknown, and then a daemon that went without a trace isn't recorded). With
// output, the runtime's fatal tracebacks go to CrashOutput from now on. stop
// is the daemon stopping as it should.
func (cs Crashes) Start(r Redactor, version, boot string, output bool) (stop func(), err error) {
	if err := os.MkdirAll(cs.Dir, 0o700); err != nil {
		return nil, err
	}
	var last marker
	b, err := os.ReadFile(cs.markerPath())
	running := err == nil && json.Unmarshal(b, &last) == nil
	now := time.Now()
	if out, err := os.ReadFile(cs.CrashOutput()); err == nil && strings.TrimSpace(string(out)) != "" {
		c := Crash{Kind: CrashFatal, At: now, Value: firstLine(string(out)), Stack: string(out)}
		if running {
			c.Version, c.Started = last.Version, last.Started
		}
		if info, err := os.Stat(cs.CrashOutput()); err == nil {
			c.At = info.ModTime()
		}
		if err := cs.Record(r, c); err != nil {
			return nil, err
		}
	} else if running && boot != "" && last.Boot == boot && last.PID != os.Getpid() {
		c := Crash{Kind: CrashDied, At: now, Version: last.Version, Started: last.Started}
		if cs.LogFile != "" {
			c.Log = lastLines(cs.LogFile, diedLogLines)
		}
		c.Kernel = kernelOOM()
		if err := cs.Record(r, c); err != nil {
			return nil, err
		}
	}
	b, err = json.Marshal(marker{Version: version, PID: os.Getpid(), Boot: boot, Started: now})
	if err != nil {
		return nil, err
	}
	if err := writeFile(cs.markerPath(), b); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(cs.CrashOutput(), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if output {
		// "system" adds the runtime's own frames, which a crash on an idle
		// thread (goroutine 0, a SIGSEGV in the scheduler) is made of: without
		// them its traceback is four lines.
		debug.SetTraceback("system")
		if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	_ = f.Close() // SetCrashOutput keeps its own copy
	return func() {
		if output {
			_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		}
		_ = os.Remove(cs.markerPath())
		_ = os.Remove(cs.CrashOutput())
	}, nil
}

// BootID is this boot of the machine's ID, or "" where there's none. With
// it, when PID 1 started: WSL 2 keeps the kernel's boot ID across a distro
// restart (wsl --terminate), which is no crash of the daemon, but starts a new
// init.
func BootID() string {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(b))
	if st, err := os.ReadFile("/proc/1/stat"); err == nil {
		if t := initStart(string(st)); t != "" {
			id += "/" + t
		}
	}
	return id
}

// initStart is the start time field of a /proc/<pid>/stat line (the 22nd,
// counted after the command's closing parenthesis, which may hold spaces).
func initStart(stat string) string {
	i := strings.LastIndex(stat, ")")
	if i < 0 {
		return ""
	}
	f := strings.Fields(stat[i+1:])
	if len(f) < 20 { // state is field 3: starttime is the 20th after the command
		return ""
	}
	return f[19]
}

// lastLines is the last n lines of the file at path, "" when it can't be read.
func lastLines(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	const window = 64 << 10
	start := max(info.Size()-window, 0)
	b := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(b, start); err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if start > 0 && len(lines) > 0 {
		lines = lines[1:] // cut mid-line
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

var oomLine = regexp.MustCompile(`(?i)out of memory|oom-kill|oom_reaper|killed process`)

// kernelOOM is the out-of-memory killer's lines from the kernel log, newest
// last, best effort: "" when it can't be read or has none.
func kernelOOM() string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out []byte
	for _, argv := range [][]string{{"journalctl", "-k", "--no-pager", "-n", "2000", "-o", "short-iso"}, {"dmesg", "-T"}} {
		o, err := exec.CommandContext(ctx, argv[0], argv[1:]...).Output()
		if err == nil && len(o) > 0 {
			out = o
			break
		}
	}
	var hits []string
	for l := range strings.SplitSeq(string(out), "\n") {
		if oomLine.MatchString(l) {
			hits = append(hits, l)
		}
	}
	if len(hits) > 20 {
		hits = hits[len(hits)-20:]
	}
	return strings.Join(hits, "\n")
}

func firstLine(s string) string {
	for l := range strings.SplitSeq(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return cut(l, 500)
		}
	}
	return ""
}

// head is the beginning of s, at most limit bytes, marked as cut.
func head(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "") + "\n[… later lines left out]"
}

// writeFile writes b to name whole or not at all.
func writeFile(name string, b []byte) error {
	tmp := name + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, name); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
