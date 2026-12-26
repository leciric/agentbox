package hubapi

import "time"

// A pool is machines a hub hands out to agents: runner pods in a Kubernetes
// cluster, which a KEDA ScaledJob starts while placements are pending. The hub
// brokers everything and never calls the Kubernetes API itself.
//
//  1. A daemon with a pool token (PoolTokenPrefix) asks for a machine: POST a
//     PoolPlacementRequest to PathPoolPlacements. The placement is queued, and
//     PathPoolPending counts it, which KEDA's metrics-api scaler reads and
//     starts a runner pod for.
//  2. The runner claims it: POST a PoolClaimRequest to PathPoolClaim with the
//     pool's runner secret (RunnerSecretPrefix), which every runner pod of the
//     pool has. The claim answers the placement once, with a runner token
//     (RunnerTokenPrefix) that is good for that one placement only.
//  3. The runner dials PathPoolRunnerConnect with the runner token and serves
//     its own API (internal/runnerapi) on the tunnel, framed as the
//     environment's tunnel is (TunnelConfig): the runner is the yamux server,
//     the hub the client, and every request the hub passes through is plain
//     HTTP/1.1 on a stream of its own.
//  4. The daemon polls the placement (GET PathPoolPlacements/<id>) until it is
//     PoolConnected, then reaches the runner through the hub at
//     PoolRunnerAPI(id), with its pool token. Credentials and secrets go to
//     the runner that way, straight into its memory: the hub passes them
//     through and keeps none. In a pool whose runners have a runner key
//     (PoolDescriptor.Encrypted) all of it is inside TLS between the daemon
//     and the runner, and the hub can't read it either.
//  5. The daemon ends the placement with DELETE PathPoolPlacements/<id>: a
//     queued one leaves the queue, and a claimed one is released, which closes
//     the runner's tunnel and answers its next dial 410 Gone. The runner then
//     pushes its work and exits, and its pod with it.

// Pool tokens: who may place agents, and who may claim placements.
const (
	// PoolTokenPrefix marks a pool token, which a hub's admin generates for a
	// user: the user gives AgentBox the hub's URL and this token
	// (agentbox pool connect), and its daemon places agents on the pool with
	// it, as "Authorization: Bearer <token>". A user sees and ends only the
	// placements their own tokens made.
	PoolTokenPrefix = "abx_k_"
	// RunnerSecretPrefix marks a pool's runner secret: what every runner pod
	// of the pool claims placements with, from a Kubernetes Secret the hub's
	// admin creates. It claims and reads PathPoolPending, and does nothing
	// else: it opens no tunnel.
	RunnerSecretPrefix = "abx_q_"
	// RunnerTokenPrefix marks a runner token: the one-time token a claim
	// answers, which opens that runner's tunnel for that one placement. It
	// is shown once, in the PoolClaim, and ends with the placement.
	RunnerTokenPrefix = "abx_r_"
)

// A hub's pool endpoints.
const (
	// PathPoolPlacements is where a daemon asks for a machine: POST a
	// PoolPlacementRequest, with its pool token, and get the PoolPlacement
	// (201 Created; 200 OK with the placement the same IdempotencyKey made
	// before). GET PathPoolPlacements/<id> is its PoolPlacement now, and
	// DELETE PathPoolPlacements/<id> cancels or releases it, answering the
	// PoolPlacement it ended as. Another token's placement is 404 Not Found.
	PathPoolPlacements = "/v1/pool/placements"
	// PathPoolClaim is where a runner claims the oldest queued placement:
	// POST a PoolClaimRequest with the pool's runner secret, and get a
	// PoolClaim, or 204 No Content when nothing was queued within its Wait.
	PathPoolClaim = "/v1/pool/claim"
	// PathPoolRunnerConnect is the WebSocket a runner dials to open its
	// tunnel, with its runner token. A placement that has ended answers 410
	// Gone, which tells the runner to push its work and exit; a token the
	// hub doesn't know answers 401.
	PathPoolRunnerConnect = "/v1/pool/runner/connect"
	// PathPoolPending answers PoolPending: how many placements wait for a
	// runner of one pool, for KEDA's metrics-api scaler (valueLocation
	// "pending"), which sends the pool's runner secret as its bearer token.
	// Its query names the pool, ?pool=<name>; with none it is the hub's
	// default pool (PoolInfo.Default), so a ScaledJob set up before a hub had
	// several pools reads the queue an older daemon places in.
	PathPoolPending = "/v1/pool/pending"
	// PathPoolPools lists the pools a hub serves (GET, []PoolInfo), to a
	// daemon with a pool token: their descriptors, and how busy each is now.
	// A hub older than its pools answers 404: it has one, PoolDefault.
	PathPoolPools = "/v1/pool/pools"
	// PathPoolRunnerLeaving is where a runner says, with its runner token,
	// that it is going away on its own: POST a PoolRunnerLeaving as it starts
	// to stop (SIGTERM, or idle), and again once it has pushed its work. The
	// placement's Left says so, and its daemon acts on it as soon as the
	// tunnel is down, rather than waiting to see whether a runner that
	// vanished dials again. A hub without it answers 404, which the runner
	// ignores.
	PathPoolRunnerLeaving = "/v1/pool/runner/leaving"
	// PathPoolRunnerLoad is where a connected runner reports, with its
	// runner token, how busy its Kubernetes node and its own pod are: POST a
	// PoolRunnerLoad every PoolRunnerLoadEvery. The hub keeps one sample per
	// node a minute, for the report's node load (PoolReport.NodeLoad), and
	// answers 204. A hub without it answers 404, and the runner stops.
	PathPoolRunnerLoad = "/v1/pool/runner/load"
	// PathPoolRunnerSessions keeps the AI tool's sessions of a placement's
	// agent, for the next runner of the same agent to resume: its runner
	// token's placement says whose (its pool token's, for its repository
	// and branch), so a runner reaches only its own agent's. See
	// PoolRunnerSession.
	PathPoolRunnerSessions = "/v1/pool/runner/sessions"
)

// PoolDefault is the name of the one pool a hub given no pools serves, as
// every hub did before pools had names. A placement or a claim that names
// no pool (as every daemon and runner older than named pools sends) is for
// the hub's default pool, PoolInfo.Default: this one, or on a hub given
// several, the one its admin marked "default", else the first listed.
const PoolDefault = "default"

// PoolRunnerPoolEnv names, on a runner pod, the hub pool it serves
// (PoolClaimRequest.Pool); unset is the hub's default pool.
const PoolRunnerPoolEnv = "AGENTBOX_RUNNER_POOL"

// The isolation a pool's runner pods have (PoolDescriptor.Isolation).
const (
	PoolIsolationRunc = "runc" // plain containers
	PoolIsolationKata = "kata" // Kata Containers: a lightweight VM per pod
)

// PoolDescriptor says what a hub pool's machines are, as its admin
// configured the hub (its AGENTBOX_HUB_POOLS): each field is "" or 0 when the
// admin didn't say.
type PoolDescriptor struct {
	// Description is the admin's free-text note: what the pool is for.
	Description string `json:"description,omitempty"`
	// Arch is its runners' architecture, amd64 or arm64.
	Arch string `json:"arch,omitempty"`
	// Isolation is PoolIsolationRunc or PoolIsolationKata.
	Isolation string `json:"isolation,omitempty"`
	// Spot says its nodes are Spot (preemptible) machines.
	Spot bool `json:"spot"`
	// NodeSize is its nodes' size, like Standard_E4pds_v6.
	NodeSize string `json:"nodeSize,omitempty"`
	// MaxRunners is the most runner pods it runs at once (its ScaledJob's
	// maxReplicaCount); 0 when not known.
	MaxRunners int `json:"maxRunners,omitempty"`
	// Encrypted says its runners have the pool's runner key, and take only
	// daemons that speak to them encrypted, end to end, past the hub
	// (PoolPlacementRequest.Encrypted). It is the hub's word, for telling a
	// user what a pool needs before an agent waits for a machine: a daemon
	// and a runner each hold to their own key, whatever a hub says.
	Encrypted bool `json:"encrypted,omitempty"`
}

// PoolInfo is one of a hub's pools (PathPoolPools): its name, what it is,
// and how busy it is now.
type PoolInfo struct {
	Name string `json:"name"`
	// Default marks the pool a placement or a claim that names none goes
	// to: exactly one of a hub's pools.
	Default bool `json:"default,omitempty"`
	PoolDescriptor
	// Running counts its placements that a runner claimed (starting or
	// connected), Queued those waiting for one.
	Running int `json:"running"`
	Queued  int `json:"queued"`
}

// PoolRunnerSession is where a runner keeps one session of its agent's AI
// tool, with its runner token: PUT the session, as claudesession.Pack makes
// it, after each turn and as it stops (204 No Content; 413 past
// PoolSessionMax), and GET it back on the agent's next runner (404 when the
// hub has none). A pod's disk goes with it, so a session kept only there
// can't be resumed on the pod that replaces it (Spot preemption, eviction).
// The hub keeps an agent's PoolSessionsKept latest sessions. A hub without
// it answers 404 to both, and the agent starts a new session.
//
// A session is encrypted by its runner, with a key the hub never has
// (internal/poolkey), and starts with PoolSessionSealed: the hub keeps no
// other, and answers 404 to one in the clear, as a runner older than sealing
// sends, which it takes for a hub that keeps none.
//
// The id is the session's, a file name (claudesession.ValidID).
func PoolRunnerSession(id string) string {
	return PathPoolRunnerSessions + "/" + id
}

// PoolSessionSealed starts every session a hub keeps: what follows is
// encrypted.
const PoolSessionSealed = "agentbox-sealed-session-1\n"

// PoolSessionMax is the largest session, packed, a hub keeps.
const PoolSessionMax = 64 << 20

// PoolSessionsKept is how many sessions a hub keeps of one agent (one pool
// token's repository and branch), the latest saved.
const PoolSessionsKept = 8

// PoolRunnerLoadEvery is how often a runner reports its load.
const PoolRunnerLoadEvery = time.Minute

// PoolRunnerLoad is a runner's report of how busy its node and its pod are.
// The node's figures come from the pod's /proc, which a container shares
// with its node: every runner on a node reports the same, and the hub keeps
// one of them. The node is the one the runner claimed with.
type PoolRunnerLoad struct {
	// NodeCPU is the node's CPU in use, 0 to 100 % of all its cores, since
	// the runner's previous report; NodeMemory its memory in use (MemTotal
	// less MemAvailable), 0 to 100 %.
	NodeCPU    float64 `json:"nodeCPU"`
	NodeMemory float64 `json:"nodeMemory"`
	// NodeCores and NodeMemoryBytes are the node's size.
	NodeCores       int   `json:"nodeCores,omitempty"`
	NodeMemoryBytes int64 `json:"nodeMemoryBytes,omitempty"`
	// PodCPU is the runner pod's own CPU, in % of one core, and PodMemory
	// its memory in bytes without the page cache (its cgroup's).
	PodCPU    float64 `json:"podCPU"`
	PodMemory int64   `json:"podMemory"`
}

// PoolRunnerAPI is the prefix under which a hub passes a daemon's requests
// through to the runner of one of its placements, with the daemon's pool
// token: below it, the daemon speaks the runner's own API (internal/runnerapi)
// exactly as it would on the tunnel. Until the placement is PoolConnected it
// answers 503 Service Unavailable.
//
// The id is the placement's, and must already be escaped for a path.
func PoolRunnerAPI(id string) string {
	return PathPoolPlacements + "/" + id + "/runner"
}

// PoolWaitingAfter is how long a placement waits in the queue before its
// status says so (PoolPlacement.Waiting): long enough for KEDA to start a pod
// on a node that is up, so what it says is that the cluster has no room for
// one and is adding a node, or can't.
const PoolWaitingAfter = 2 * time.Minute

// PoolIdempotencyHeader carries a placement request's idempotency key too, for
// a client that prefers the header to the field. Both, when sent, must agree.
const PoolIdempotencyHeader = "Idempotency-Key"

// PoolPlacementRequest asks a pool for a machine for one agent.
type PoolPlacementRequest struct {
	// IdempotencyKey makes asking again safe: a second request with the same
	// key, from the same pool token, answers the placement the first made,
	// whatever state it is in, instead of queuing another. A daemon sends
	// one per start of an agent's machine, so a retry after a timeout doesn't
	// start a second pod.
	IdempotencyKey string `json:"idempotencyKey"`
	// Label says what the placement is for, like "agentbox/agent-12": the hub
	// shows it to its admin, beside the runner that has it.
	Label string `json:"label"`
	// Repo is the GitHub repository the runner clones, as an https URL like
	// https://github.com/owner/name.git.
	Repo string `json:"repo"`
	// Branch is the agent's branch, which the runner checks out, or makes from
	// Ref when the repository doesn't have it yet.
	Branch string `json:"branch"`
	// Ref is what the branch starts from when the repository doesn't have it:
	// a ref the daemon pushed the agent's starting commit to (like
	// refs/agentbox/tmp/<key>), or a branch that is there already.
	Ref string `json:"ref,omitempty"`
	// Commit is the commit Ref pointed at when the daemon asked, which the
	// runner checks it still does.
	Commit string `json:"commit,omitempty"`
	// Pool is the hub pool the placement is for (PathPoolPools); "" is
	// the hub's default pool (PoolInfo.Default). A hub that doesn't serve it answers 400. A hub older
	// than named pools ignores it and queues the placement in its one pool.
	Pool string `json:"pool,omitempty"`
	// Encrypted says the daemon has the pool's connect key, and will reach
	// the runner only encrypted, end to end. A pool that is
	// (PoolDescriptor.Encrypted) refuses a placement without it, as an
	// older daemon or one with no key sends: 400, rather than a machine
	// that refuses the daemon later.
	Encrypted bool `json:"encrypted,omitempty"`
}

// What a placement can be: queued until a runner claims it, claimed until the
// runner's tunnel is up, connected while it is, and then released (the daemon
// ended it, or its runner went away), cancelled (ended before a runner had
// it) or failed (Error says why).
const (
	PoolQueued    = "queued"
	PoolClaimed   = "claimed"
	PoolConnected = "connected"
	PoolReleased  = "released"
	PoolCancelled = "cancelled"
	PoolFailed    = "failed"
)

// PoolEnded reports whether a placement in status is over for good: nothing
// will ever claim it or reach its runner again.
func PoolEnded(status string) bool {
	return status == PoolReleased || status == PoolCancelled || status == PoolFailed
}

// Why the runner of a claimed placement left it (PoolPlacement.Left).
const (
	// PoolLeftReleased: the placement ended while a runner had it — its
	// daemon, or the hub's admin, ended it. A runner its daemon released
	// says so too, before it answers the release, so that its tunnel
	// dropping before the daemon ends the placement isn't taken for it
	// vanishing.
	PoolLeftReleased = "released"
	// PoolLeftDraining: the runner said it is stopping because its pod was
	// told to (SIGTERM: a spot preemption, an eviction, a node drain or
	// scale-down), and pushes its work in progress before its tunnel drops.
	PoolLeftDraining = "draining"
	// PoolLeftIdle: the runner said it exits because nothing used it for
	// its idle time, after pushing its work.
	PoolLeftIdle = "idle"
	// PoolLeftVanished: its tunnel dropped without a word, as a pod killed
	// with its node does. It may also dial again, after a network blip.
	PoolLeftVanished = "vanished"
)

// PoolRunnerLeaving is a runner saying it is going away (PathPoolRunnerLeaving).
type PoolRunnerLeaving struct {
	// Reason is PoolLeftDraining, PoolLeftIdle or PoolLeftReleased.
	Reason string `json:"reason"`
	// Pushed is set once its work in progress is pushed.
	Pushed bool `json:"pushed,omitempty"`
}

// PoolPlacement is a placement as it stands.
type PoolPlacement struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Label  string `json:"label,omitempty"`
	// Pool is the hub pool it is in; "" from a hub older than named pools.
	Pool string `json:"pool,omitempty"`
	// QueuePosition is where a queued placement is in its pool's queue, 1
	// being the next a runner of the pool claims; 0 once it is claimed.
	QueuePosition int `json:"queuePosition,omitempty"`
	// Waiting is set while a placement has been queued for longer than
	// PoolWaitingAfter: the pool is waiting for a machine.
	Waiting bool `json:"waiting,omitempty"`
	// Runner is the runner that claimed it: its pod's hostname.
	Runner      string    `json:"runner,omitempty"`
	Error       string    `json:"error,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	ClaimedAt   time.Time `json:"claimedAt,omitzero"`
	ConnectedAt time.Time `json:"connectedAt,omitzero"`
	EndedAt     time.Time `json:"endedAt,omitzero"`
	// Left is why the runner that connected for it left (PoolLeftDraining,
	// PoolLeftIdle, PoolLeftVanished, PoolLeftReleased); "" while it is
	// there, or none ever connected. A runner that is draining is still
	// connected while it pushes. LeftPushed is set once a leaving runner said
	// its work in progress is pushed, and LeftAt is when it left.
	Left       string    `json:"left,omitempty"`
	LeftPushed bool      `json:"leftPushed,omitempty"`
	LeftAt     time.Time `json:"leftAt,omitzero"`
}

// PoolClaimRequest is a runner asking for work.
type PoolClaimRequest struct {
	// Hostname is the runner pod's name, which the placement shows.
	Hostname string `json:"hostname"`
	// Version is the runner's AgentBox version, and Arch its architecture
	// (amd64, arm64).
	Version string `json:"version,omitempty"`
	Arch    string `json:"arch,omitempty"`
	// Node is the Kubernetes node the runner's pod is on (the downward API's
	// spec.nodeName). Optional: an older runner sends none, and an older hub
	// ignores it.
	Node string `json:"node,omitempty"`
	// Wait is how long, in seconds, the hub may hold the request open for a
	// placement to be queued before answering 204; 0 answers at once. A hub
	// may wait less than asked.
	Wait int `json:"wait,omitempty"`
	// Pool is the hub pool whose queue the runner serves
	// (PoolRunnerPoolEnv); "" is the hub's default pool (PoolInfo.Default). A hub that doesn't serve it
	// answers 400. A hub older than named pools ignores it.
	Pool string `json:"pool,omitempty"`
}

// PoolClaim answers a claim: the placement, what it asked for, and the runner
// token that opens its tunnel.
type PoolClaim struct {
	Placement   PoolPlacement        `json:"placement"`
	Request     PoolPlacementRequest `json:"request"`
	RunnerToken string               `json:"runnerToken"`
}

// PoolPending answers PathPoolPending.
type PoolPending struct {
	// Pending is how many of the pool's placements are queued and unclaimed.
	Pending int `json:"pending"`
}

// A hub's admin manages its pool with a session (the hub's owner only): the
// pool tokens it gives users, the runner secrets its pods claim with, and
// every placement, whoever made it.
const (
	// PathPoolTokens lists the pool tokens and runner secrets (GET,
	// []PoolToken), makes one (POST a PoolTokenRequest, answering a
	// PoolTokenCreated: the only time its secret is shown) and revokes one
	// (DELETE PathPoolTokens/<id>), which ends every placement a pool token
	// made.
	PathPoolTokens = "/v1/pool/tokens"
	// PathPoolQueue is every placement that hasn't ended, and those that
	// ended in the last day (GET, []PoolQueueEntry), oldest first; DELETE
	// PathPoolQueue/<id> ends one, as its daemon would.
	PathPoolQueue = "/v1/pool/queue"
	// PathPoolStats is the pool at a glance (GET, PoolStats).
	PathPoolStats = "/v1/pool/stats"
	// PathPoolHistory is the placements that ended, newest first (GET,
	// PoolHistory), as long as the hub keeps them. Its query narrows them:
	// status (released, cancelled or failed), q (words in the label,
	// repository, branch, runner pod, ID or pool token's label), and limit
	// (at most PoolHistoryMaxLimit) and offset to page through them.
	PathPoolHistory = "/v1/pool/history"
)

// PoolHistoryMaxLimit is the most placements one page of PathPoolHistory
// answers, and PoolHistoryDefaultLimit how many it answers when not asked.
const (
	PoolHistoryMaxLimit     = 200
	PoolHistoryDefaultLimit = 50
)

// PoolStats is the pool at a glance: what is queued, starting and running
// now, and what ended in the last day.
type PoolStats struct {
	// Queued counts the placements no runner has claimed yet, Waiting those
	// of them queued for longer than PoolWaitingAfter.
	Queued  int `json:"queued"`
	Waiting int `json:"waiting"`
	// Starting counts the claimed placements whose runner hasn't connected,
	// and Running those whose runner has: its tunnel is up.
	Starting int `json:"starting"`
	Running  int `json:"running"`
	// Max is the most runner pods the pool runs at once, as the hub was
	// told (KEDA's maxReplicaCount); 0 when it wasn't.
	Max int `json:"max,omitempty"`
	// Released, Cancelled and Failed count the placements that ended so in
	// the last day.
	Released  int `json:"released"`
	Cancelled int `json:"cancelled"`
	Failed    int `json:"failed"`
	// Cost is what the pool costs, estimated from the prices the hub was
	// given; nil when it was given none.
	Cost *PoolCostEstimate `json:"cost,omitempty"`
	// Nodes is how many distinct Kubernetes nodes the connected runners
	// report being on, and NodeRunners lists them with their runner counts.
	// Only what runners said: a node with no runner, or whose runner is
	// older than the field, isn't counted. 0 when no runner reported one.
	Nodes       int               `json:"nodes,omitempty"`
	NodeRunners []PoolNodeRunners `json:"nodeRunners,omitempty"`
	// Pools splits the figures above by hub pool, in the order the hub was
	// given them; a placement in a pool the hub no longer serves is counted
	// above only. Max is then the pools' MaxRunners added up (when each is
	// known), and Cost the fixed part once plus each pool's nodes.
	Pools []PoolStatsPool `json:"pools,omitempty"`
}

// PoolStatsPool is one hub pool's share of PoolStats: its descriptor, and its
// own queue, runners, nodes and cost (whose FixedPerHour is 0: the hub's
// fixed part is the whole pool's).
type PoolStatsPool struct {
	Name string `json:"name"`
	PoolDescriptor
	Queued      int               `json:"queued"`
	Waiting     int               `json:"waiting"`
	Starting    int               `json:"starting"`
	Running     int               `json:"running"`
	Nodes       int               `json:"nodes,omitempty"`
	NodeRunners []PoolNodeRunners `json:"nodeRunners,omitempty"`
	Cost        *PoolCostEstimate `json:"cost,omitempty"`
}

// PoolNodeRunners is a node and how many connected runners report being on it.
type PoolNodeRunners struct {
	Node    string `json:"node"`
	Runners int    `json:"runners"`
}

// PoolCostEstimate is the pool's cost, in dollars, as estimated from prices
// the hub was given (its --pool-cost): never a bill. The fixed part is the
// hub's node, its disk and the database; runners cost their nodes, priced per
// node, not per pod. A month is 730 hours.
type PoolCostEstimate struct {
	// FixedPerHour is the hub's node, its disk and the database.
	FixedPerHour float64 `json:"fixedPerHour"`
	// NodeSize is the runners' node size, like Standard_E4pds_v6;
	// RunnersPerNode how many runners' requests fit on one.
	NodeSize       string `json:"nodeSize,omitempty"`
	RunnersPerNode int    `json:"runnersPerNode"`
	MinNodes       int    `json:"minNodes"`
	MaxNodes       int    `json:"maxNodes"`
	// Now is the runner pods there are (running and starting) on Spot
	// nodes, Full the pool's Max of them, and Worst every node at its
	// pay-as-you-go price.
	Now   PoolCostCase `json:"now"`
	Full  PoolCostCase `json:"full"`
	Worst PoolCostCase `json:"worst"`
	// BudgetPerMonth is what the pool may cost in a month; 0 when none was
	// given.
	BudgetPerMonth float64 `json:"budgetPerMonth,omitempty"`
}

// PoolCostCase is one case of PoolCostEstimate: so many runner pods on so
// many nodes, and what that costs with the fixed part.
type PoolCostCase struct {
	Runners int `json:"runners"`
	Nodes   int `json:"nodes"`
	// Reported says Nodes is the count the runners reported (PoolStats.Nodes),
	// not estimated from the pod count.
	Reported bool    `json:"reported,omitempty"`
	PerHour  float64 `json:"perHour"`
	PerMonth float64 `json:"perMonth"`
}

// PoolHistory is one page of PathPoolHistory.
type PoolHistory struct {
	Placements []PoolQueueEntry `json:"placements"`
	// Total is how many placements match the query, on every page.
	Total int `json:"total"`
	// KeptDays is how many days the hub keeps an ended placement, 0 for
	// ever.
	KeptDays int `json:"keptDays,omitempty"`
}

// The kinds of PoolToken.
const (
	PoolTokenUser   = "pool"   // a pool token (PoolTokenPrefix), which places agents
	PoolTokenRunner = "runner" // a runner secret (RunnerSecretPrefix), which claims them
)

// PoolToken is a pool token or a runner secret, as its admin sees it: never
// the secret itself, which the hub doesn't keep.
type PoolToken struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // PoolTokenUser or PoolTokenRunner
	// Label says who or what has it: "Ana's laptop", "aks-arm64".
	Label      string    `json:"label"`
	CreatedAt  time.Time `json:"createdAt"`
	LastUsedAt time.Time `json:"lastUsedAt,omitzero"`
}

// PoolTokenRequest asks for a new pool token or runner secret.
type PoolTokenRequest struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// PoolTokenCreated answers a PoolTokenRequest, with the secret, once.
type PoolTokenCreated struct {
	PoolToken
	Secret string `json:"secret"`
}

// PoolQueueEntry is a placement as the hub's admin sees it: what its daemon
// sees, and whose it is and what it asked for.
type PoolQueueEntry struct {
	PoolPlacement
	// TokenID is the pool token that made it, and Token its label: two
	// tokens may share a label, and a revoked token's is empty.
	TokenID string `json:"tokenId"`
	Token   string `json:"token"`
	Repo    string `json:"repo"`
	Branch  string `json:"branch"`
	// RunnerVersion and RunnerArch are what its runner claimed it with.
	RunnerVersion string `json:"runnerVersion,omitempty"`
	RunnerArch    string `json:"runnerArch,omitempty"`
	// LastActiveAt is when its daemon last reached the runner through the
	// hub, or the runner's tunnel came up: zero when neither happened since
	// the hub started.
	LastActiveAt time.Time `json:"lastActiveAt,omitzero"`
}
