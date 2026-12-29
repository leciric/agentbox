// Package runnerapi is the API a pool's runner (agentbox runner) serves on its
// tunnel, and the daemon speaks to it through the hub (hubapi.PoolRunnerAPI).
// The hub only passes it through, which is why it isn't in hubapi: the hub
// never reads it, and can't in a pool with a key, where all of it is inside
// TLS between the two (PathSecure).
//
// Plain requests are JSON. What streams — a command's input and output, a
// connection to a port in the pod, the agent's socket back to the daemon — is
// a WebSocket of binary messages, so it goes through the hub's proxy and any
// ingress in front of it unchanged.
package runnerapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// The runner's endpoints.
const (
	// PathInfo answers Info.
	PathInfo = "/v1/runner"
	// PathSetup takes a Setup, once: the credentials and secrets go into the
	// runner's tmpfs, and it clones the repository and checks the branch out
	// before it answers Info. A second Setup answers 409 Conflict.
	PathSetup = "/v1/runner/setup"
	// PathExec runs a command: a WebSocket whose first message is an
	// ExecRequest (text), and whose binary messages after it are frames
	// (Frame).
	PathExec = "/v1/runner/exec"
	// PathFiles reads and writes files in the pod: GET ?path=… answers the
	// file, or with &dir=1 the directory as a tar stream of what is under it;
	// PUT ?path=…&mode=0644&uid=…&gid=… writes the body to path, making its
	// directories. A missing path answers 404.
	PathFiles = "/v1/runner/files"
	// PathDial is a WebSocket carrying one TCP connection to 127.0.0.1:port in
	// the pod (?port=5900), its bytes as binary messages: the desktop's VNC
	// server, Chromium's DevTools.
	PathDial = "/v1/runner/dial"
	// PathListen is a WebSocket the daemon opens to be dialled back: the
	// runner listens on the unix socket ?path=… in the pod, and carries every
	// connection to it as a yamux stream it opens over the WebSocket (the
	// daemon is the yamux server). It is how the agent's own socket
	// (/run/agentbox.sock) reaches the daemon. The socket goes away with the
	// WebSocket.
	PathListen = "/v1/runner/listen"
	// PathPush commits what is uncommitted as a work-in-progress commit and
	// pushes it (WIPRef), answering Push.
	PathPush = "/v1/runner/push"
	// PathRelease pushes as PathPush does, answers Push, and then the runner
	// exits.
	PathRelease = "/v1/runner/release"
	// PathRestore takes a Restore: the runner fetches its commit and puts
	// the worktree back to it, as a work-in-progress commit is put back,
	// then pushes the work in progress again, answering Push. It is how a
	// pool agent is rolled back to a turn's checkpoint. A runner older than
	// it answers 404 with HeaderRunner set.
	PathRestore = "/v1/runner/restore"
	// PathUsage answers Usage: what the pod uses, from the runner's own
	// sampling of its cgroup every few seconds, so one small request a tick
	// reads it all.
	PathUsage = "/v1/runner/usage"
)

// NodeEnv names the node a runner's pod runs on: the chart sets it from
// spec.nodeName.
const NodeEnv = "AGENTBOX_RUNNER_NODE"

// HeaderRunner is on every answer the runner itself gives, with its version,
// so a client tells the runner's 404 (no such file) from the hub's (no such
// placement).
const HeaderRunner = "X-AgentBox-Runner"

// Where a runner keeps things in its pod.
const (
	// Workspace is where it clones the repository: the agent's worktree.
	Workspace = "/workspace"
	// SecretsDir is the runner's tmpfs (the pod's memory-backed emptyDir),
	// where credentials and secrets go. Files written with a mode that only
	// their owner may read go there too, linked from where they were asked
	// to be.
	SecretsDir = "/run/agentbox/secrets"
	// AgentSocket is where the agent's tools find AgentBox inside the
	// machine, as they do on Incus.
	AgentSocket = "/run/agentbox.sock"
)

// WIPRef is the ref a runner pushes its work in progress to, for branch: a
// commit of everything in the worktree, committed or not, whose first parent
// is the branch's HEAD as it was. It never touches the branch itself, so a
// pull request and its CI see only what the agent pushed. A runner starting
// on the branch again picks it up when the branch hasn't moved past it.
func WIPRef(branch string) string { return "refs/agentbox/wip/" + branch }

// RestoreRef is where a daemon pushes the checkpoint a runner of branch is to
// put its worktree back to (PathRestore), for as long as that takes.
func RestoreRef(branch string) string { return "refs/agentbox/restore/" + branch }

// TempRefPrefix is where a daemon pushes an agent's starting commit when the
// repository doesn't have it (hubapi.PoolPlacementRequest.Ref).
const TempRefPrefix = "refs/agentbox/tmp/"

// WIPMarker is the subject of a work-in-progress commit.
const WIPMarker = "agentbox: work in progress"

// Info is a runner as it stands.
type Info struct {
	Version  string `json:"version"`
	Hostname string `json:"hostname"`
	Arch     string `json:"arch"`
	// Node is the Kubernetes node the pod runs on (NodeEnv); "" when the
	// pod wasn't told.
	Node string `json:"node,omitempty"`
	// Ready is set once a Setup has cloned the repository.
	Ready     bool   `json:"ready"`
	Workspace string `json:"workspace"`
	Branch    string `json:"branch,omitempty"`
	// Head is the commit checked out once ready.
	Head string `json:"head,omitempty"`
	// Restored is set when the runner picked up a work-in-progress commit
	// (WIPRef) and put its changes back in the worktree.
	Restored bool `json:"restored,omitempty"`
	// SessionRestored is set when the setup's Session was brought back from
	// the hub (hubapi.PoolRunnerSession).
	SessionRestored bool `json:"sessionRestored,omitempty"`
	// IdleSince is when the runner last saw a request or a byte on a stream.
	IdleSince string `json:"idleSince,omitempty"`
	// Detach says the runner runs detached commands (ExecRequest.Detach,
	// MuxAttach): one older than them doesn't.
	Detach bool `json:"detach,omitempty"`
	// Encrypted says it has its pool's key, and serves daemons only on
	// PathSecure.
	Encrypted bool `json:"encrypted,omitempty"`
}

// Setup is what a runner needs before it can work: what to clone, who the
// agent's user is, and the credentials, files and secrets it gets. It goes
// to the runner once, through the hub, which keeps none of it, and in a pool
// with a key (PathSecure) can't read it.
type Setup struct {
	// Repo, Branch, Ref and Commit are the placement's (hubapi.PoolPlacementRequest).
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	Ref    string `json:"ref,omitempty"`
	Commit string `json:"commit,omitempty"`
	// User is the agent's user, which the runner makes when its pod has
	// none, and which owns the worktree.
	User User `json:"user"`
	// GitToken is the GitHub token the runner clones and pushes with, kept in
	// its tmpfs.
	GitToken string `json:"gitToken,omitempty"`
	// GitName and GitEmail are who the agent commits as, set in the
	// clone's config, and sign the work-in-progress commits.
	GitName  string `json:"gitName,omitempty"`
	GitEmail string `json:"gitEmail,omitempty"`
	// Files are written before the clone: the AI tools' logins, the
	// secrets' env file. Those whose Mode only their owner may read go to
	// the tmpfs, linked from Path.
	Files []File `json:"files,omitempty"`
	// Session is the Claude Code session the agent's chat resumes, which
	// the runner brings back from the hub, where the runner before it kept
	// it (hubapi.PoolRunnerSession), into its User's home: a pod's disk
	// goes with the pod. "" for none, or another AI tool.
	Session string `json:"session,omitempty"`
	// SessionKey is what the runner seals its agent's sessions with before
	// the hub keeps them, and opens the one it brings back with
	// (poolkey.SealSession): the daemon's, the same for each of the agent's
	// runners. With none, from an older daemon, the runner keeps no session.
	SessionKey []byte `json:"sessionKey,omitempty"`
}

// User is the agent's user in the pod.
type User struct {
	Name string `json:"name"`
	UID  int    `json:"uid"`
	GID  int    `json:"gid"`
}

// File is one file a Setup writes.
type File struct {
	Path    string `json:"path"`
	Content []byte `json:"content"`
	Mode    uint32 `json:"mode"`
}

// Push answers PathPush and PathRelease.
type Push struct {
	// Pushed is set when there was something to push, and it went.
	Pushed bool `json:"pushed"`
	// Ref and Commit are where it went (WIPRef) and what.
	Ref    string `json:"ref,omitempty"`
	Commit string `json:"commit,omitempty"`
	// Head is the branch's HEAD in the pod, the commit's first parent.
	Head string `json:"head,omitempty"`
}

// Restore asks a runner to put its worktree back to Commit, which is at Ref on
// the repository (RestoreRef): a commit of a worktree whose first parent is
// the branch's HEAD then, as a checkpoint or a work-in-progress commit is.
// The branch returns to that parent, and the files to the commit's, changes
// uncommitted and new files untracked; ignored files stay.
type Restore struct {
	Ref    string `json:"ref"`
	Commit string `json:"commit"`
}

// ExecRequest starts a command (PathExec).
type ExecRequest struct {
	// Command is the argv, run as root when User is empty. With User, it is
	// one shell command, run in a login shell of User (as runuser -l does).
	Command []string `json:"command"`
	User    string   `json:"user,omitempty"`
	// TTY runs it on a terminal of Rows×Cols, whose output is all Stdout.
	TTY  bool `json:"tty,omitempty"`
	Rows int  `json:"rows,omitempty"`
	Cols int  `json:"cols,omitempty"`
	// Detach makes the command outlive its stream: a pool agent's chat (its
	// ACP adapter), which goes on working while its daemon is away. The
	// runner answers FrameStarted first, with the id to reattach to it by
	// (MuxAttach); when the stream drops, the command runs on, its stdout
	// kept (up to DetachedKeep bytes, in memory and then on disk) and its
	// stderr dropped. Only FrameKill, or its input closing, ends it. Not with
	// TTY. A runner older than it ignores it, and sends no FrameStarted.
	Detach bool `json:"detach,omitempty"`
}

// DetachedKeep is how much of a detached command's stdout a runner keeps for
// a client to replay: the latest this many bytes. A client that reattaches
// from further back gets what is kept, from FrameAttached's offset.
const DetachedKeep = 256 << 20

// Started is FrameStarted's payload: the id a detached command is reattached
// by.
type Started struct {
	ID string `json:"id"`
}

// Attach reattaches to a detached command (MuxAttach): its stdout from byte
// Offset on — what the client hasn't read yet — and then live, its input
// going to it as it would have.
type Attach struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
	// Pending asks first for the requests the command wrote before Offset
	// that haven't been answered on its input since (FramePending): a
	// JSON-RPC request is a line with an id and a method, its answer a line
	// on the input with that id and none. A client that read them before it
	// went away, and that no longer remembers them — a daemon starting
	// afresh — answers them that way.
	Pending bool `json:"pending,omitempty"`
}

// Attached is FrameAttached's payload: the offset the replay starts at,
// which is Attach's unless the runner no longer keeps that far back.
type Attached struct {
	Offset int64 `json:"offset"`
}

// ErrNoDetached is what a runner answers an attach to a command it doesn't
// have: it never started, or ended and was reattached to since.
const ErrNoDetached = "no such detached command"

// A frame is one binary message on an exec WebSocket: its first byte says
// what it is, and the rest is its payload.
const (
	FrameStdin  byte = 0 // client → runner: input
	FrameStdout byte = 1 // runner → client
	FrameStderr byte = 2 // runner → client
	// FrameExit is the last frame the runner sends: an Exit, in JSON.
	FrameExit byte = 3
	// FrameResize is a Resize, in JSON, for a command on a terminal.
	FrameResize byte = 4
	// FrameCloseStdin says there is no more input.
	FrameCloseStdin byte = 5
	// FrameKill kills the command and what it started.
	FrameKill byte = 6
	// FrameStarted is the first frame of a detached command (Detach): a
	// Started, in JSON.
	FrameStarted byte = 7
	// FrameAttached is the first frame on a MuxAttach stream: an Attached,
	// in JSON. The FrameStdout frames after it carry the command's stdout
	// from that offset on, without gaps.
	FrameAttached byte = 8
	// FramePending is one request the command is still waiting on an answer
	// to (Attach.Pending): a whole line of its stdout, from before the
	// replay's offset, not counted in it. They come right after
	// FrameAttached, before any FrameStdout.
	FramePending byte = 9
)

// Exit is how a command ended: its exit code, or, when it couldn't run,
// Error.
type Exit struct {
	Code  int    `json:"code"`
	Error string `json:"error,omitempty"`
}

// Resize is a terminal's new size.
type Resize struct {
	Rows int `json:"rows"`
	Cols int `json:"cols"`
}

// Frame is one exec frame of kind with payload.
func Frame(kind byte, payload []byte) []byte {
	out := make([]byte, 1+len(payload))
	out[0] = kind
	copy(out[1:], payload)
	return out
}

// JSONFrame is a frame whose payload is v in JSON.
func JSONFrame(kind byte, v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("runnerapi: %v", err)) // only ever our own types
	}
	return Frame(kind, b)
}

// ParseFrame splits a frame into its kind and payload.
func ParseFrame(msg []byte) (kind byte, payload []byte, err error) {
	if len(msg) == 0 {
		return 0, nil, errors.New("an empty exec frame")
	}
	return msg[0], msg[1:], nil
}

// Usage answers PathUsage: what the runner's pod uses, as its cgroup (cgroup
// v2, the pod's own with a cgroup namespace) says, at its latest sample.
// Counters are cumulative, so a client measures a rate between any two
// answers however far apart; the rest is as of At.
type Usage struct {
	// At is when the runner took the sample, and Every how often it takes one.
	At           time.Time `json:"at"`
	EverySeconds int       `json:"everySeconds"`
	// CPUUsec is cpu.stat's usage_usec, and CPU the pod's use over the last
	// interval, in percent of one core (100 is a whole core).
	CPUUsec int64   `json:"cpuUsec"`
	CPU     float64 `json:"cpu"`
	// Memory is what the pod holds without the caches the kernel frees when
	// it needs memory; MemoryCurrent is memory.current, MemoryPeak
	// memory.peak (the most it has held since it started).
	Memory        int64 `json:"memory"`
	MemoryCurrent int64 `json:"memoryCurrent"`
	MemoryPeak    int64 `json:"memoryPeak"`
	// Processes is pids.current.
	Processes int64 `json:"processes"`
	// DiskRead and DiskWrite are io.stat's bytes, summed over its devices.
	DiskRead  int64 `json:"diskRead"`
	DiskWrite int64 `json:"diskWrite"`
	// Workspace and Docker are the bytes in the workspace and in
	// /var/lib/docker (0 without Docker), measured less often than the rest.
	Workspace int64 `json:"workspace"`
	Docker    int64 `json:"docker"`
	// Limits are what the pod was given (Limits).
	Limits Limits `json:"limits"`
	// Top are the pod's busiest processes, by memory and CPU, at most a few.
	Top []Process `json:"top,omitempty"`
	// OOMKills is memory.events' oom_kill: how many of the pod's processes
	// the kernel's OOM killer has killed, whether the pod's limit or the
	// node ran out. OOMVictim is the likeliest victim of the latest, as the
	// runner saw its processes; nil when it saw none go.
	OOMKills  int64      `json:"oomKills,omitempty"`
	OOMVictim *OOMVictim `json:"oomVictim,omitempty"`
}

// OOMVictim is the process the runner takes for the OOM killer's victim: of
// those that ended as oom_kill rose, the one the kernel weighed heaviest.
type OOMVictim struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
	// Memory is its resident memory when last seen, and Raised whether it
	// was the agent's work, which the runner raises to oom_score_adj 1000.
	Memory int64 `json:"memory"`
	Raised bool  `json:"raised,omitempty"`
	// At is when the runner saw the kill, and Kills oom_kill then.
	At    time.Time `json:"at"`
	Kills int64     `json:"kills"`
}

// Limits is what a pod was given, from the Downward API (resourceFieldRef)
// and its cgroup. Kubernetes answers a limit the container has none of with
// the node's allocatable, which is why Limited says which it is.
type Limits struct {
	Pod  string `json:"pod,omitempty"`
	Node string `json:"node,omitempty"`
	// CPURequest and CPULimit are millicores, MemoryRequest and MemoryLimit
	// bytes; 0 when the runner wasn't told.
	CPURequest    int64 `json:"cpuRequest,omitempty"`
	CPULimit      int64 `json:"cpuLimit,omitempty"`
	MemoryRequest int64 `json:"memoryRequest,omitempty"`
	MemoryLimit   int64 `json:"memoryLimit,omitempty"`
	// CPULimited and MemoryLimited say whether the cgroup enforces a limit
	// (cpu.max, memory.max): without one, CPULimit and MemoryLimit are the
	// node's allocatable.
	CPULimited    bool `json:"cpuLimited,omitempty"`
	MemoryLimited bool `json:"memoryLimited,omitempty"`
	// NodeCores and NodeMemory are what the node has, as the pod sees it
	// (its CPUs, /proc/meminfo's total).
	NodeCores  int   `json:"nodeCores,omitempty"`
	NodeMemory int64 `json:"nodeMemory,omitempty"`
}

// Process is one of a pod's busiest processes.
type Process struct {
	PID     int    `json:"pid"`
	Name    string `json:"name"`
	Command string `json:"command"`
	// CPU is its use over the last interval, in percent of one core, and
	// Memory its resident memory.
	CPU    float64 `json:"cpu"`
	Memory int64   `json:"memory"`
}
