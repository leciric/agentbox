// Package daemon is the long-running AgentBox control plane. It owns every
// agent operation, runs the slow ones as jobs, and serves the HTTP API from
// package api on a unix socket, plus one scoped socket per agent for the
// in-agent API.
package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"agentbox/internal/acp"
	"agentbox/internal/agent"
	"agentbox/internal/agentrt"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/connectors"
	"agentbox/internal/credentials"
	"agentbox/internal/cursor"
	"agentbox/internal/customize"
	"agentbox/internal/dockerfw"
	"agentbox/internal/forge"
	"agentbox/internal/github"
	"agentbox/internal/gitrepo"
	"agentbox/internal/homehost"
	"agentbox/internal/hostcmd"
	"agentbox/internal/hostos"
	"agentbox/internal/image"
	"agentbox/internal/imagecache"
	"agentbox/internal/incus"
	"agentbox/internal/memory"
	"agentbox/internal/meter"
	"agentbox/internal/nodemods"
	"agentbox/internal/omarchy"
	"agentbox/internal/paths"
	"agentbox/internal/pkgcache"
	"agentbox/internal/pool"
	"agentbox/internal/pressure"
	"agentbox/internal/remote"
	"agentbox/internal/runnerapi"
	"agentbox/internal/secretproxy"
	"agentbox/internal/secrets"
	"agentbox/internal/speech"
	"agentbox/internal/state"
)

var Version = "dev"

type Config struct {
	Paths  paths.Paths
	Incus  incus.Client
	User   image.User
	Binary string    // copied into agents for the in-agent API; empty skips the copy
	Log    io.Writer // the daemon's own log; nil discards it
	// SkillHomes are where the user's AI tools' own skills are looked for
	// (skills.Discover); nil is the host's home, when shared, and this one.
	SkillHomes []string
	// UpdateURL is where the daily install ping asks; empty is
	// update.DefaultURL.
	UpdateURL string
	// ReleasesURL is where the nightly channel looks for nightlies; empty is
	// update.DefaultReleasesURL.
	ReleasesURL string
	// NPMRegistry is where "Keep Claude Code up to date" asks for the newest
	// versions; empty is defaultNPMRegistry.
	NPMRegistry string
	// UpdateStartDelay is how long after start the first update check waits:
	// update.StartDelay when zero, none when negative (tests).
	UpdateStartDelay time.Duration
	// UpdateInterval is how often the update check goes out after the
	// first: update.Interval when zero (tests shorten it).
	UpdateInterval time.Duration
	// PreviewAddr is where the preview proxy listens: empty is
	// defaultPreviewAddr, and "off" turns the proxy off.
	PreviewAddr string
	// ConnectorsLoopback lets connectors reach servers on this machine's
	// loopback, where only tests' fake MCP servers listen
	// (connectors.OAuth.Loopback).
	ConnectorsLoopback bool
	// GitHubAPI is the GitHub API root; empty is github.Client's own, which
	// AGENTBOX_GITHUB_API can move.
	GitHubAPI string
	// GitLabAPI is the API root of every GitLab host; empty is each host's
	// own https://<host>/api/v4, which AGENTBOX_GITLAB_API can move. Tests
	// point it at a fake GitLab.
	GitLabAPI string
	// TraceDir is where the span and stall files go (diagnostics.go): next
	// to state.db for the real daemon, empty for none (tests).
	TraceDir string
	// FetchImage starts the first base image's download (or build) as the
	// daemon starts, when there is none, instead of when Setup's button is
	// pressed or an agent needs it: true in AgentBox's VM.
	FetchImage bool
	// CrashOutput sends the Go runtime's fatal tracebacks to the crashes
	// folder (crashes.go), for the next daemon to report: process-wide, so
	// only for the real daemon.
	CrashOutput bool
	// PoolOnly, when set, makes this the daemon of an AgentBox server
	// (serverpool.go): there is no Incus, no VM and no base image, every
	// project's agents run on the pool of this name, and what needs Incus
	// is refused. The pool must be connected (pools.json), or given by
	// PoolHub and PoolToken.
	PoolOnly string
	// PoolHub and PoolToken, with PoolOnly, are that pool's hub and token:
	// saved as the pool as the daemon starts, replacing one of that name.
	PoolHub, PoolToken string
	// PoolKey is that pool's connect key (pool.Config.Key), when it is
	// encrypted end to end, or PoolKeyNone for one said not to be
	// (PoolKeyFromEnv).
	PoolKey string
	// LeadSandbox, when set, is the socket of `agentbox lead-sandbox serve`
	// (package leadsandbox), where whatever a lead controls runs rather
	// than in this process's container: its chat, its schedules' prechecks.
	// An AgentBox server's hub sets it, so its leads can't read the hub's
	// secrets; it needs Binary.
	LeadSandbox string
	// PhoneURL is where phones reach this daemon through the program that
	// embeds it (the hub of an AgentBox server, at its /phone/), which
	// passes their requests on to hubapi.EnvironmentPhonePath on the
	// daemon's own listener, saying in X-Forwarded-For, -Host and -Proto
	// who asked and where. It is then the address phones pair with, in
	// place of a port of the daemon's own. Empty: none.
	PhoneURL string
}

type Server struct {
	cfg Config
	// guest is why this daemon isn't the one of the VM it runs in, "" when it
	// is or there is no VM (vmowner.go).
	guest string
	// poolInfos are what each pool's hub last said of its hub pool
	// (poolinfo.go).
	poolInfos poolInfoCache
	// placeLoads are what the other computers last said of their load
	// (places.go).
	placeLoads placeLoads
	// accountHubs are the hubs on this machine's Connect account
	// (accounthubs.go).
	accountHubs accountHubs
	// identityLearning is the GitHub accounts being asked who they commit
	// as (gitidentity.go).
	identityMu       sync.Mutex
	identityLearning map[string]bool
	// repoFacts are the projects' repositories as the list shows them.
	repoFacts repoFactsCache
	// computerIDMu makes the computer's ID once (computer.go).
	computerIDMu sync.Mutex
	// lostResumed is when each agent's lost turn was last resumed by itself
	// (stallwatch.go, resumeLost).
	lostMu      sync.Mutex
	lostResumed map[string]time.Time
	// poolTurnsLost is when each pool agent's turn was lost with its
	// machine, for the machine's replacement to carry on (poolreplace.go).
	poolTurnsLost map[string]time.Time
	// probe is how the doctor asks whether a URL answers (doctor.go); nil is
	// probeURL, a test's stub otherwise.
	probe func(ctx context.Context, url string) error
	// poolRemote is agent.Manager.PoolRemote: nil for GitHub, a test's
	// stand-in repository otherwise.
	poolRemote func(github.Repo) string
	// doctorFixes is the job fixing each check the doctor was asked to,
	// under mu.
	doctorFixes map[string]string
	// toolInstallJobs is the job installing each AI tool (toolinstall.go),
	// and toolInstallerFor stands in for the Manager's installs in tests;
	// both under mu.
	toolInstallJobs  map[string]string
	toolInstallerFor toolInstaller
	// crashSend is held while crash records are sent, crashesSent how many
	// this daemon sent (crashes.go).
	crashSend   sync.Mutex
	crashesSent int
	// codexReads is when each Codex account's /status was last read, so a
	// busy day of short turns asks it once a minute (limits.go).
	codexReads struct {
		sync.Mutex
		at map[string]time.Time
	}
	// timeline holds a *sync.Mutex per agent ref, taken by its checkpoints
	// and rollbacks (timeline.go).
	timeline sync.Map
	// tails are the agents' terminal tails last read (terminaltail.go).
	tails tailCache
	// picks are the element pickers showing, one per agent (browser.go).
	picks elementPicks
	// iosSim is the Mac's iOS Simulator helper, and each agent's simulator (ios.go).
	iosSim iosState
	// imageCache is the image cache agents' Docker shares (imagecache.go),
	// and imageCacheUp whether its socket is being served.
	imageCache   *imagecache.Cache
	imageCacheUp atomic.Bool
	store        *state.Store
	events       *broker
	keepalive    time.Duration // how often a quiet event stream says it's there; 15s unless a test sets it
	jobs         *jobs
	chat         *chat.Manager // the agents' conversations in the app's Chat tab
	pulls        *pullsCache   // what GitHub said about each repository, served stale
	pullFiles    pullFiles     // the files of the pull requests the app opened, for their diffs
	pullDetails  pullDetails   // the pull requests the app opened, for a moment (pulldetail.go)
	forgeLinks   forgeLinks    // the pull requests and issues links were pointed at (forgelink.go)
	prWatch      *prWatcher    // the agents' pull requests being watched (prwatch.go)
	presence     *viewLeases   // what the clients are looking at (presence.go)
	meter        *meter.Meter  // where agents' time goes (resourcetime.go)
	meterTicked  time.Time     // the usage loop's last sample for it
	agentSamples *agentSampler // watched agents' live resources (agentresources.go)
	issues       issuesCache   // projects' open GitHub issues (issues.go)
	issuePickup  *issuePicker  // wakes the loop that picks labelled issues up (issues.go)

	// processes reads what agents have running, and kills it (processes.go);
	// processTell tells an agent the user killed one of its processes:
	// tellUnlessRetired, or a test's recorder.
	processes   *processSampler
	processTell func(ctx context.Context, a state.Agent, text string) (told, error)
	// prTell sends an agent a message from the pull request watch, waking it
	// first, and says what that took: tellAgent, or a test's recorder.
	prTell func(ctx context.Context, a state.Agent, text string) (told, error)
	// prSteer hands an agent a comment on its pull request that steers it
	// (prsteer.go), waking it as prTell does: prSendAgent, or a test's.
	prSteer func(ctx context.Context, a state.Agent, msg api.ChatMessageRequest) (told, error)
	// fetchPull is fetchPullRequest (forkpulls.go), or a test's.
	fetchPull func(ctx context.Context, p state.Project, kind forge.Kind, number int) error
	// prLead puts the watch's notice in front of a project's chat: tellLead,
	// or a test's recorder.
	prLead func(ctx context.Context, project, session, notice string, act bool)
	// restacked are the merged pull requests ("owner/repo#n") whose stack
	// was moved onto where they merged, so the merge and the watch don't
	// both move it (stack.go).
	restacked   sync.Map
	files       *filesCache      // each agent's worktree file listing, served briefly stale
	fileWatches *fileWatches     // the folders the app's file trees have open, watched
	disks       *agentDiskCache  // each agent's machine and worktree sizes, for its info card
	themes      *omarchy.Watcher // the desktop theme this machine is running, if any
	updates     updates          // what the hourly update check last found
	toolUpdates *toolUpdates     // keeping Claude Code up to date (toolupdates.go)
	// claudeModels reads Claude Code's model menu, and claudeMenuVersion says
	// which versions it would be read with, "" for not at all: fields so tests
	// need no Claude Code (claudemenu.go).
	claudeModels      func(ctx context.Context) ([]api.ChatOptionChoice, error)
	claudeMenuVersion func(ctx context.Context) string
	claudeMenuAsked   atomic.Int32 // refreshes asked for since the one running began, itself included
	claudeNoticeMu    sync.Mutex   // the models seen and announced: held for the store alone, never while Claude Code answers
	claudeEditMu      sync.Mutex   // one change to the added and hidden models at a time
	stop              context.CancelFunc
	incus             *incusWatch   // whether Incus answers, and what to do when it doesn't
	disk              *diskWatch    // the disk guard: a floor of free space on every disk AgentBox writes to
	icons             *projectIcons // projects' icons, looked for in their repositories (projecticons.go)

	// customization is the user's changes to the app's look (customization.go).
	customization *customize.Store
	// speech runs dictation and read aloud (speech.go).
	speech    *speech.Manager
	speechCtx context.Context

	runCtx context.Context // Run's, for connections that outlive a request
	// follow moves chats to their projects' accounts after a profile or
	// assignment changed, in the background (accountprofiles.go).
	follow accountFollower

	// threadMu holds the check that a reply may be sent together with
	// storing it, so two replies can't both find the other side spoke last
	// (projectmessages.go).
	threadMu sync.Mutex

	// askLead runs a hidden prompt on a project chat's session and answers
	// with what it said: the one thing a distillation (D76) needs that isn't
	// a SQL statement. It is a field rather than a call so a test can put a
	// predictable model behind it; New points it at the real session.
	askLead func(ctx context.Context, a state.Agent, ask string) (string, error)
	// askAside is the same prompt in a session of its own, on the model the
	// project chose to consolidate with (D78), answering also with the model
	// that really ran. askLead is what it falls back to. A field for the same
	// reason, and for one more: the real one starts an AI tool, which a test
	// must never do by forgetting to say otherwise.
	askAside func(ctx context.Context, a state.Agent, model, ask string) (answer, ranOn string, err error)
	// askHeadline is askAside for a review's title and description, booked
	// as review (reviewheadline.go); nil makes none, which is what a test
	// that isn't about them wants.
	askHeadline func(ctx context.Context, a state.Agent, model, ask string) (string, error)
	// poolWIP is a pool agent's worktree as its runner has it now
	// (agent.Manager.PoolWorkInProgress), which a finish measures what it
	// hasn't pushed from (latefinish.go).
	poolWIP func(ctx context.Context, a state.Agent) (commit, head string, err error)
	// lateTried is the open pull request (agent ref → number and head) a
	// late finish was last tried for, so the PR watch tries each once.
	lateTried sync.Map
	// lateFinishing is the agents a late finish is being worked out for.
	lateFinishing sync.Map
	// askReview is the review of an agent's finished work (finishreview.go):
	// a prompt with images in a session of its own, on the review's model.
	// Nil skips the review, which is what a test's daemon does unless it is
	// about the review.
	askReview func(ctx context.Context, a state.Agent, model string, prompt []acp.ContentBlock) (answer, ranOn string, err error)
	// commentPR puts a comment on an agent's pull request, as the account
	// the agent pushes with: where a finish review's verdict goes for
	// whoever reviews the pull request next (commentReview).
	commentPR func(ctx context.Context, a state.Agent, number int, body string) error
	// askAdversarial is the model half of the adversarial review
	// (adversarial.go): a prompt in a session of its own that may run the
	// commands reviewCommandAllowed allows, answering with the commands it
	// ran besides. Nil skips the review, as askReview's does.
	askAdversarial func(ctx context.Context, a state.Agent, model string, prompt []acp.ContentBlock) (answer, ranOn string, ran []string, err error)
	// idleAfter schedules a lead's cache card: time.AfterFunc when nil, a test's
	// clock otherwise.
	idleAfter func(d time.Duration, f func()) interface{ Stop() bool }
	// cacheGate, leadKeepalive and projectWorking are the rest of the cache
	// card's world (cachecard.go): whether the lead has a cache worth saving,
	// sending it a keepalive, and whether the project's agents are working.
	// Nil is the real thing; a test puts its own in.
	cacheGate      func(ref string) (lead state.Agent, used int64, ok bool)
	leadKeepalive  func(ctx context.Context, a state.Agent) error
	projectWorking func(ref string) bool
	// dockerPruneTimeout bounds freeing an agent's Docker space as it stops
	// (dockerprune.go): agent.DockerPruneTimeout, or a test's shorter one.
	dockerPruneTimeout time.Duration

	waiting *waiters // agents waiting for an answer to a question

	// packageCache is the package managers' caches agents share
	// (pkgcache.go), and packageCacheKick asks for a trim now.
	packageCache     *pkgcache.Cache
	packageCacheKick chan struct{}
	// trim gives the host back the VM's freed disk space (fstrim.go).
	trim *trimmer
	// worktreeTrash says a destroyed agent's worktree is in the trash
	// (emptyWorktreeTrash).
	worktreeTrash chan struct{}
	// reviewReads shares a project's review reads (projectReviewItems).
	reviewReads sharedReads[[]api.ReviewItem]
	// nodeModules is agents' node_modules on the VM's disk (nodemodules.go),
	// and sharedWorktrees whether each worktrees directory is in a shared
	// folder, found once a directory.
	nodeModules     *nodemods.Store
	sharedWorktrees sync.Map // directory: bool

	// connectors are the remote MCP servers agents use, signed in to here
	// (connectors.go, internal/connectors).
	connectors *connectors.Service
	// commandHost runs connectors' commands where the daemon is on the
	// user's computer itself, or in its WSL distro (startCommandHost).
	commandHost *hostcmd.Host
	// pageLinks are the links to the HTML of the Hatch artifacts last
	// previewed (artifacts.go).
	pageLinks pageLinks
	// hatchHost is the host:port a test's Hatch is at; "" for Hatch's own.
	hatchHost string
	// hookCall replaces the connectors' CallTool for lifecycle hooks, in a
	// test (hooks.go); hookRuns counts after_retire hooks still running.
	hookCall hookToolCall
	hookRuns sync.WaitGroup

	// firstSweeps is done once the sweeps Run starts have each made their
	// first pass, dropOldLimits its one, and the turns to carry on were read:
	// what a test waits for, so that what the daemon does at startup
	// can't land in the middle of what it is checking.
	firstSweeps sync.WaitGroup

	// bgChecks tracks the background Claude account checks refreshClaudeTokens
	// starts, so Run doesn't return - and a test doesn't tear its temp dir down
	// - while one is still about to write its answer beside the token. Other
	// work that ends with Run's context and uses the store is in it too, as are
	// the readings of a GitHub account's repositories (repoLists).
	bgChecks sync.WaitGroup
	// skillSyncs tracks the skill installs syncSkills starts in the
	// background, for the same reason: one may still be writing an agent's
	// skill files.
	skillSyncs sync.WaitGroup
	// connectorSyncs tracks the rewrites of agents' MCP servers a change to
	// connectors starts in the background (connectors.go), for the same
	// reason, and so a test can wait for one to have marked the chats.
	connectorSyncs sync.WaitGroup
	// briefRewrites tracks the rewrites of chat briefs sessionsChanged starts
	// in the background, for the same reason; briefsAgain, under mu, is the
	// projects one runs for, true when another change came in meanwhile.
	briefRewrites sync.WaitGroup
	briefsAgain   map[string]bool
	// everyBrief has rewriteEveryBrief's passes run one after another.
	everyBrief sync.Mutex
	// mergeFrees tracks the agents a merge through the app frees after it
	// has answered (mergePullRequest), for the same reason: one may still be
	// deleting a machine and a worktree.
	mergeFrees sync.WaitGroup
	// finishReviews tracks the reviews of finishes running in the background
	// (finishreview.go), for the same reason: one may still be recording
	// what it found.
	finishReviews sync.WaitGroup
	// vgpu is the readying of a Mac's VM's GPU (vgpu.go), which Run waits
	// for too.
	vgpu vgpuSetup

	// removingStopped runs one removal of stopped machines at a time, the
	// sweep's or the user's (removestopped.go).
	removingStopped sync.Mutex

	mu        sync.Mutex
	agentAPIs map[string]*http.Server // in-agent API servers, by instance
	// secretProxy adds agents' mapped secrets to their HTTPS requests, nil
	// when its CA couldn't be made; secretProxies are its listeners, by
	// instance (secretproxy.go).
	secretProxy   *secretproxy.Proxy
	secretProxies map[string]net.Listener
	retired       map[string]bool          // agents a stop-retire stopped, by ref (markRetired)
	stopping      map[string]bool          // agents being stopped on purpose, by ref (expectStop)
	moving        map[string]bool          // agents moving to another machine, by ref (move.go)
	movedChats    map[string]bool          // moved agents whose next chat starts a new session told the conversation (move.go)
	arrivals      arrivals                 // agents arriving from paired AgentBoxes (movepeer.go)
	stopWaits     map[string]chan struct{} // agents whose machine is stopping, by ref, closed when it has (stopAgent)
	groupsDone    map[string]bool          // groups whose lead was told every agent finished (groupMaybeDone)
	freeWhenIdle  map[string]bool          // reviewed agents still at work, whose machine goes when the turn ends (reviewfree.go)
	machineKept   map[string]bool          // reviewed agents whose machine was kept for unpushed work (reviewfree.go)
	reviewHeld    map[string]bool          // projects whose review list waits for the startup look at GitHub (prreconcile.go)
	reviewKnown   map[string]knownReview   // each finished agent's review item as last read in full, by ref (review.go)
	cases         caseCache                // each agent's case as last built, and what moves it (reviewcase.go)
	leadAPIs      map[string]*http.Server  // per-project lead API servers

	// groupFor is the groups made here for another AgentBox's lead, by ID,
	// until that lead is told they finished (groupOrigin). Under mu.
	groupFor map[string]state.PeerAgent
	// homeHost is the desktop app's helper on the user's computer, which the
	// Home chat runs through when it is there, and homePlace where its adapter
	// last started, by session (homehost.go). homePlace is under mu.
	homeHost   homehost.Hub
	homePlace  map[string]string // by session ref
	lastStates map[string]api.AgentChange
	// queue is the agent queue's state (queue.go).
	queue          runQueue
	previewAddr    string                     // where the preview proxy listens; empty when it's off
	previewIPs     map[string]previewTarget   // agents' addresses, cached for the preview proxy
	previewLookups singleflight.Group         // lookups of previewIPs' entries, one at a time each
	previewPools   map[string]*http.Transport // the preview proxy's connections to pool machines, by machine name
	claudeLogins   map[string]*claudeLogin    // in-app Claude Code logins, by job
	codexLogins    map[string]*codexLogin     // in-app Codex logins, by job
	githubLogins   map[string]*githubLogin    // GitHub sign-ins through gh, by job
	githubGH       github.GHLogin             // the gh they sign in with (githublogin.go)
	installGH      bool                       // whether a sign-in installs a missing gh: in AgentBox's own VM
	geminiLogins   map[string]*claudeLogin    // Gemini CLI's Google sign-ins, by job
	distilling     map[string]bool            // projects with a distillation running, by name
	leadCaches     map[string]*leadCache      // leads' prompt caches and their cards, by project (cachecard.go)
	snaps          snapStore                  // SnapShots waiting for the app's composer (snaps.go)
	leadWaits      map[string]bool            // agents their project's chat asked for something and hasn't heard back from, by ref (D87)
	toldWaiting    map[string]bool            // agents whose chat has been told they wait on background work, until they finish, by ref
	reviews        map[string]*reviewRound    // agents whose finish is being reviewed, or was sent back by its review, by ref (finishreview.go)
	// adversarial is the agents whose finish is under adversarial review, or
	// was sent back by it, by ref; adversarialSent the agents sent back since
	// the lead last asked them for work (adversarial.go).
	adversarial     map[string]*adversarialRound
	adversarialSent map[string]bool
	// finishOwners is each agent's latest finish generation, which a review
	// claims before it acts (finishgen.go).
	finishOwners map[string]*finishOwner
	// finishActs is each agent's action lock: held from a review's claim to
	// the end of its action, and by accepting a finish (finishgen.go).
	finishActs keyedMutex
	// beforeReviewAct and afterReviewClaim, when set (by a test), run
	// between a review's checks and its claim, and between its claim and its
	// action, to hold it there.
	beforeReviewAct  func(kind string)
	afterReviewClaim func(kind string)
	// peerEventSent, when set (by a test), takes what sendPeerEvent would
	// send to another machine, instead of sending it.
	peerEventSent func(peerID string, ev peerEvent)
	// peerOutbox sends each machine's peer events in order (sendPeerEvent).
	peerOutbox outbox
	// peerPost, when set (by a test), posts a peer event in place of the
	// hub, through the outbox.
	peerPost         func(peerID string, ev peerEvent) error
	overviewDeadline time.Duration // overviewWait when zero; tests shorten it
	// watched is the use of every agent as watch last measured it (watch.go).
	watched atomic.Pointer[watchedUsage]
	// refreshing and refreshAgain are refreshAgentsBehind's: one listing
	// runs at a time, and another follows when one was asked for meanwhile.
	refreshing, refreshAgain atomic.Bool
	// scheduleKick wakes the scheduled tasks' runner (schedules.go).
	scheduleKick chan struct{}
	// quotaFailed is, by project, the quota planner's last start that failed
	// (quota.go).
	quotaFailed sync.Map
	// quotaCreating is, by project, the todo of the planner's last start while
	// it is still making its agent, and quotaClock is a test's clock (quotaNow).
	quotaCreating sync.Map
	quotaClock    func() time.Time
	// quietRuns are the runs that may end without a word (schedules.go) this
	// daemon started and hasn't heard the end of, by ID.
	quietRuns sync.Map
	// connectorHints is which of a connector's tools only read
	// (connectorReads, quietruns.go).
	connectorHints sync.Map
	// archivedPRChecked is when each past agent's open pull request was last
	// read from GitHub, by ref (archive.go).
	archivedPRChecked map[string]time.Time
	// pastMeasured is how many times a past agent's changes were measured
	// with git (work.go), for tests.
	pastMeasured int
	// branchTips is each repository's branches as last read, for the Work
	// page (work.go's tipsOf).
	branchTips   map[string]tipsRead
	nudged       map[string]bool         // agents told to wait on their work inside a turn, until a turn ends otherwise, by ref (outcome.go)
	outcomes     map[string]agentOutcome // how each agent's last turn left it, by ref (outcome.go)
	outcomesRead map[string]bool         // projects whose outcomes have been read from their events since the daemon started
	naming       map[string]bool         // untitled chat sessions being named now, by their lead's ref (sessionname.go)
	headlining   map[string]time.Time    // review headlines being made, or whose making failed, by agent ref: when (reviewheadline.go)
	// skillsMu runs one installation of skills at a time (skills.go).
	skillsMu sync.Mutex
	// skillsSynced, when set (tests), is told each time one has ended.
	skillsSynced func()
	// approve asks the user to approve what a project's lead asked for, and
	// waits for the answer: approveInChat, or the test's (leadskills.go).
	approve func(ctx context.Context, project string, req api.ChatPermission) (bool, error)
	// sessionPRs, when set, stands in for the pull request cache in what a
	// session made (sessionOutput), for tests.
	sessionPRs func(p state.Project, agents []state.Agent) (map[string]*api.PullRequest, bool)

	// leadPermissions carries agents' permission requests to their leads'
	// chats (leadpermissions.go).
	leadPermissions leadPermissions

	// sessionStatus pushes where each chat session stands (sessionstatus.go).
	sessionStatus sessionStatusWatch

	baseSyncErrs  map[string]string // why each project's last base sync failed, by project, so a remote that stays down is logged once (basesync.go)
	image         imageWork         // what the daemon is doing to the base image (imagetools.go)
	imageWaiters  int               // jobs waiting for the base image to be built (imagebuild.go)
	agentsOnImage map[string]bool   // agents, by ref, being made once the base image is ready (imagebuild.go)
	remote        *remote.Connector // the connection to a hub, when this machine is an environment
	// pools are the machines of agents placed on pools, which every
	// manager shares: where each is, and the sockets kept to them.
	pools    *pool.Runtime
	lan      *lanState     // phones chatting from the local network or a tunnel (lan.go)
	mcpLocal mcpLocalState // other apps on this computer, over MCP without a hub (remotemcplocal.go)
	// firstImage is how fetchFirstImage checks the user mapping and starts
	// the build: image.CheckHost and startImageBuild, unless a test says.
	firstImage struct {
		checkHost func(image.User) error
		start     func(context.Context) (api.Job, error)
	}
	share     shareState     // virtiofsd's open files, from the VM's supervisor (share.go)
	peering   *peeringState  // projects shared with other AgentBoxes, and theirs here (sharepeers.go, shareremote.go)
	syncs     syncState      // the sync with paired AgentBoxes waiting for the user's choices (sync.go)
	health    healthStats    // what the next health event counts (healthevent.go)
	phonePush phonePushState // push notifications to the phones' app (phonepush.go)
	connect   *connectState  // AgentBox Connect, the hosted sign-in (connect.go)
	// connectList is the account's other Connect computers, for their leads (connectlead.go).
	connectList connectComputers
	// mounts are the other Connect computers' agents and sessions shown in
	// this one's projects (connectview.go).
	mounts mounts
	// reach is which other computers can be reached (reach.go).
	reach reachState
	// connectorsGiven is whether each connector was last given to agents,
	// by scope and name, so only a change to that rewrites their MCP
	// servers (connectors.go).
	connectorsGiven map[string]bool
	remoteStop      context.CancelFunc
	// peerState is the account's other machines, for leads directing
	// agents on them (peers.go).
	peerState peerState
	// projectSync is computer sync's (projectsync.go).
	projectSync projectSyncState
	// A test replaces agent.Manager.Clone with cloneHook, and ~/src, where
	// projects added from a link are cloned by default, with cloneRoot
	// (clone.go).
	cloneHook func(ctx context.Context, repo, dest string) error
	cloneRoot string
	// cloning is every folder a clone is underway into, from cloneRequest
	// to the end of cloneAndAdd (clone.go).
	cloning sync.Map
	// repoLists is every repository each GitHub account reaches, as last read
	// (githubrepos.go).
	repoLists repoLists
	// remotePairing is a connection to a hub waiting for approval, and
	// remotePairStop stops waiting (remote.go).
	remotePairing  *api.RemotePairing
	remotePairStop context.CancelFunc
	// openCodeModels is the state of the background ask that fills OpenCode's
	// model menu: whether one is running, and when the last one started.
	openCodeModels struct {
		running bool
		last    time.Time
	}
	// cursorModels is the same for Cursor's menu, and cursorLogin the browser
	// sign-in under way or last finished, with what stops it.
	cursorModels struct {
		running bool
		last    time.Time
	}
	// geminiModels is the same for Gemini CLI's menu, and geminiModelsFor
	// stands in for Manager.GeminiModels in tests, which must not install
	// anything.
	geminiModels struct {
		running bool
		last    time.Time
	}
	geminiModelsFor func(context.Context) ([]acp.ConfigChoice, error)
	// copilotModels and copilotModelsFor are the same for GitHub Copilot
	// CLI's menu, and copilotUserFor stands in for asking GitHub whose a
	// token is (copilotTokenUser).
	copilotModels struct {
		running bool
		last    time.Time
	}
	copilotModelsFor func(context.Context) ([]acp.ConfigChoice, error)
	// codexModels and codexModelsFor are the same for Codex's catalog.
	codexModels struct {
		running bool
		last    time.Time
	}
	codexModelsFor    func(context.Context) ([]api.ChatOptionChoice, error)
	copilotUserFor    func(context.Context, string) (string, error)
	cursorLogin       api.CursorLogin
	cursorLoginCancel context.CancelFunc
	// cursorHelperFor, when set, stands in for Manager.CursorHelper in tests,
	// which must not install anything.
	cursorHelperFor func(context.Context) (cursor.Helper, error)

	// loginCallbackUnreachable is whether the browser can't reach this
	// machine's localhost, where a Claude Code login's callback listens: in
	// the VM a Linux host runs AgentBox in, nothing forwards it (setup.go).
	loginCallbackUnreachable bool
	// loginCallbackForwarded is whether a Codex login's callback port must be
	// passed on by the computer this VM runs on (logincallback.go): in
	// AgentBox's VM, but not WSL2's, whose localhost Windows' reaches.
	loginCallbackForwarded bool
	loginCallback          loginCallback
	// loginCallbackPort, when set, is where tests' stand-in for Codex's
	// callback listens.
	loginCallbackPort int

	terminalMu       sync.Mutex
	terminalActivity map[string]time.Time // last input typed into a terminal, by ref (autostopidle.go)

	// The usage loop (usageloop.go): usageNow is what each agent used when
	// last sampled, by ref, under mu.
	usageEvery time.Duration // usageInterval; 0 runs no loop
	usageNow   map[string]agent.AgentUsage
	// Diagnostics (diagnostics.go): the usage loop's samples for the last
	// hour, the VM's memory and CPU stalls, and what reads its CPU PSI, the
	// kernel's or a test's.
	resources       resourceHistory
	psi             psiWatch
	readCPUPressure func() (pressure.PSI, error)
	// Memory (pressure.go): the heavy commands the VM's pressure holds back,
	// and what reads and applies it, agent's and package pressure's
	// functions or a test's. oomSeen, under mu, is each machine's count of
	// processes killed for its memory.max when last looked at, and
	// loggedOnce what logOnce last logged under each key.
	heavy *heavyRuns
	// hostLoad is the user's computer's last load report (hostload.go).
	hostLoad hostLoad
	// vmCores is how many cores the agents' machines see, all of the VM's,
	// which heavy commands' worker counts split (agent.HeavyWorkers).
	vmCores func() int
	// agentRoom is what an agent's machine may still take before its own
	// memory limit (agent.AgentMemoryRoom), which counts against a heavy
	// command's workers (workers.go).
	agentRoom func(instance string) (int64, bool)
	// workerMemory is what one worker of each tool takes in each project,
	// as far as its finished runs said (workers.go).
	workerMemory *workerMemory
	// admit (admission.go) is when agents' machines boot, and those On hold.
	admit *admitState
	// resumes (restart.go) carries on, one at a time, what a restart cut
	// short, and holds it for the user after AgentBox stopped unexpectedly.
	resumes *resumeState
	// view (viewing.go) is the agent the app shows.
	view viewingState
	// machineCgroups is what the daemon reads and thaws of the agents'
	// machines' cgroups (machines.go).
	machineCgroups machineCgroups
	pressureEvery  time.Duration // pressureInterval; 0 runs no loop
	readPressure   func() (pressure.Sample, error)
	runCgroups     runCgroups
	idle           *idleState
	idleCgroups    idleCgroups
	vmMemory       func() int64
	vmMemoryNow    func() agent.VMMemory // what the VM has now, which hotplug and a balloon move, and what of it isn't the agents' (agent.ReadVMMemory)
	vmCap          func() int64          // the VM's memory cap as its front end set it (configuredCap)
	setMemoryLimit func(instance string, limit int64) error
	setIOWeight    func(instance string, weight int) error
	vmSwap         func() int64 // the VM's swap in bytes, -1 unknown
	setCaps        func(instance string, caps agent.Caps) error
	thrash         func(instance string) (agent.ThrashSample, bool)
	killLargest    func(instance string, least int64) (agent.ThrashKill, error)
	thrashing      map[string]thrashState // by instance: watchMemory's
	memoryEvents   func(instance string) (agent.MemoryCounts, bool)
	oomVictim      func(instance string) (agent.OOMVictim, bool)
	oomSeen        map[string]agent.MemoryCounts
	oomAt          map[string]time.Time // when the watch last saw a machine's kills rise
	// Pool machines' kills (poolkills.go): what their runners last reported,
	// and whether a look is under way; isPool and poolUsage are a test's
	// stand-ins for the pools.
	poolSeen     map[string]poolKills
	poolWatching atomic.Bool
	isPool       func(instance string) bool
	poolUsage    func(ctx context.Context, instance string) (runnerapi.Usage, bool)
	lastKill     map[string]killNote // by instance: AgentBox's own last kill there (chatkilled.go)
	loggedOnce   map[string]string
	// shared is the agents' and lead chats' shared memory ceilings
	// (sharedmemory.go).
	shared *sharedCgroups
	// oomScorer raises agents' processes' OOM score (vmprotect.go); nil in
	// tests.
	oomScorer *agent.OOMScorer
	// diskCaps holds agents that keep writing to a steady rate (diskcap.go).
	diskCaps *diskCaps
	// wakes makes one start of each stopped machine for a message at a time
	// (wake.go, wakeLock).
	wakes keyedMutex
	// waking, under mu, are the agents whose machines start aside for a
	// message, waiting for memory to boot (wakeAside).
	waking map[string]bool
	// making, under mu, are the agents a job of this daemon's is making, and
	// that job's ID: one marked creating that isn't was left incomplete
	// (agenttasks.go).
	making map[string]string
	// onceMade, under mu, is what waits for the job making an agent to end,
	// by the agent's ref (onceItsMade).
	onceMade map[string][]func()
	// The lead recheck (leadrecheck.go), under mu: when each project's lead
	// was last rechecked, and what it was told then, so the same state isn't
	// sent twice.
	recheckedAt   map[string]time.Time
	recheckedWhat map[string]string
	// recheckTell wakes a lead with its recheck: tellLead acting, or a
	// test's recorder.
	recheckTell func(ctx context.Context, project, note string)
	// The stall watch (stallwatch.go): each running turn's CPU readings, by
	// ref and under mu; how a machine's CPU time is read; and how the lead
	// is told of a stall — tellLead acting, or a test's recorder.
	stalls map[string]*stallTrack
	// silentTurns is how many turns the last look found silent, checkStalls' own.
	silentTurns int
	cpuTime     func(instance string) (time.Duration, bool)
	stallTell   func(ctx context.Context, a state.Agent, note string)
	// credentialTell tells a lead of an agent's credential request, waking
	// it for a lead-managed secret: tellLead, or a test's recorder.
	credentialTell func(ctx context.Context, a state.Agent, notice string, act bool)
	// lostResumeDelay is how long a lost turn waits before it is resumed
	// (resumeLost): what cut it off, a host out of memory most often, has a
	// moment to pass.
	lostResumeDelay time.Duration
}

func New(cfg Config) (*Server, error) {
	if cfg.Log == nil {
		cfg.Log = io.Discard
	}
	if cfg.Incus.Health == nil {
		cfg.Incus.Health = new(incus.Health) // incuswatch.go
	}
	if cfg.LeadSandbox != "" && cfg.Binary == "" {
		return nil, errors.New("daemon: a lead sandbox needs the agentbox binary (Config.Binary) to reach it")
	}
	if cfg.PoolOnly != "" {
		if err := setupServer(&cfg); err != nil {
			return nil, err
		}
	}
	// Before anything asks where the worktrees and media are.
	guest := vmGuest(cfg)
	if guest != "" {
		if err := enterAsGuest(cfg.Paths.Data); err != nil {
			return nil, err
		}
	}
	// Opening the database may migrate it, which isn't for a daemon to do under
	// another that's still running or, more likely, stopping (lockDaemon).
	if socket := cfg.Paths.Socket(); !WaitStopped(socket, StopWait) {
		return nil, fmt.Errorf("another AgentBox daemon%s is still running for %s", pidNote(socket), socket)
	}
	starting := newStartingNote(cfg.Paths.Data)
	defer starting.done()
	store, err := state.OpenWith(cfg.Paths.StateDB(), state.Options{Logf: logTo(cfg.Log), Starting: starting.say})
	if err != nil {
		return nil, err
	}
	s := &Server{
		guest:            guest,
		cfg:              cfg,
		store:            store,
		pools:            &pool.Runtime{PoolsFile: pool.File(cfg.Paths.Config)},
		icons:            newProjectIcons(),
		customization:    &customize.Store{Path: cfg.Paths.Customization()},
		speech:           &speech.Manager{Dir: filepath.Join(cfg.Paths.Data, "speech")},
		events:           newBroker(),
		agentAPIs:        map[string]*http.Server{},
		secretProxies:    map[string]net.Listener{},
		leadAPIs:         map[string]*http.Server{},
		waiting:          newWaiters(),
		lastStates:       map[string]api.AgentChange{},
		queue:            newRunQueue(),
		previewIPs:       map[string]previewTarget{},
		previewPools:     map[string]*http.Transport{},
		claudeLogins:     map[string]*claudeLogin{},
		codexLogins:      map[string]*codexLogin{},
		githubLogins:     map[string]*githubLogin{},
		installGH:        hostos.InVM() && guest == "",
		geminiLogins:     map[string]*claudeLogin{},
		distilling:       map[string]bool{},
		leadWaits:        map[string]bool{},
		toldWaiting:      map[string]bool{},
		reviews:          map[string]*reviewRound{},
		adversarial:      map[string]*adversarialRound{},
		adversarialSent:  map[string]bool{},
		finishOwners:     map[string]*finishOwner{},
		scheduleKick:     make(chan struct{}, 1),
		nudged:           map[string]bool{},
		outcomes:         map[string]agentOutcome{},
		outcomesRead:     map[string]bool{},
		baseSyncErrs:     map[string]string{},
		pulls:            newPullsCache(),
		prWatch:          newPRWatcher(),
		presence:         newViewLeases(),
		agentSamples:     newAgentSampler(),
		meter:            meter.New(store.RecordResources),
		processes:        newProcessSampler(),
		issuePickup:      newIssuePicker(),
		files:            newFilesCache(),
		updates:          updates{now: make(chan struct{}, 1)},
		toolUpdates:      newToolUpdates(),
		terminalActivity: map[string]time.Time{},
		lan:              newLANState(),
		connect:          newConnectState(),
		peering:          newPeeringState(),
		usageEvery:       usageInterval,
		heavy:            newHeavyRuns(),
		admit:            newAdmitState(),
		resumes:          newResumeState(),
		machineCgroups:   agentMachineCgroups{},
		pressureEvery:    pressureInterval,
		readPressure:     readSample(),
		readCPUPressure:  func() (pressure.PSI, error) { return pressure.Read(cpuPressureFile) },
		runCgroups:       agentRunCgroups{},
		idle:             newIdleState(),
		idleCgroups:      agentIdleCgroups{},
		vmMemory:         agent.HostMemory,
		vmMemoryNow:      agent.ReadVMMemory,
		vmCap:            configuredCap,
		setMemoryLimit:   agent.SetMemoryLimit,
		setIOWeight:      agent.SetIOWeight,
		vmSwap:           agent.VMSwap,
		setCaps:          agent.SetCaps,
		thrash:           agent.Thrash,
		killLargest:      agent.KillLargest,
		thrashing:        map[string]thrashState{},
		memoryEvents:     agent.MemoryEvents,
		oomVictim:        agent.LastOOMVictim,
		oomSeen:          map[string]agent.MemoryCounts{},
		oomAt:            map[string]time.Time{},
		poolSeen:         map[string]poolKills{},
		lastKill:         map[string]killNote{},
		loggedOnce:       map[string]string{},
		shared:           newSharedCgroups(),
		oomScorer:        agent.NewOOMScorer(),
		recheckedAt:      map[string]time.Time{},
		recheckedWhat:    map[string]string{},
		stalls:           map[string]*stallTrack{},
		cpuTime:          agent.CPUTime,
		vmCores:          agent.HostCores,
		agentRoom:        agent.AgentMemoryRoom,
		workerMemory:     newWorkerMemory(),
		connectorsGiven:  map[string]bool{},
	}
	store.SetLog(s.logf)
	// A pool agent whose runner is taken away comes back on a new one by
	// itself (poolreplace.go).
	s.pools.OnLost = s.poolMachineLost
	s.fileWatches = newFileWatches(func(c api.FilesChange) { s.events.publish(api.EventFiles, c) })
	// Lima on a Mac and WSL2 forward the VM's localhost ports on their own.
	s.loginCallbackUnreachable = hostos.OS() == hostos.Linux
	s.loginCallbackForwarded = hostos.InVM() && hostos.OS() != hostos.Windows
	s.recheckTell = func(ctx context.Context, project, note string) { s.tellLead(ctx, project, note, true) }
	s.stallTell = func(ctx context.Context, a state.Agent, note string) { s.tellOwner(ctx, a, note, true) }
	s.credentialTell = s.tellOwner
	s.lostResumeDelay = 10 * time.Second
	s.connectors, s.commandHost = s.newConnectors(), s.newCommandHost()
	s.startSecretProxy()
	s.agentSamples.pod = s.podUsage(podReadAge)
	s.disks = newAgentDiskCache(func(ctx context.Context, a state.Agent) agent.AgentDisk { return s.manager(nil).AgentDisk(ctx, a) })
	s.fetchPull = s.fetchPullRequest
	s.prTell, s.prSteer, s.prLead = s.prTellAgent, s.prSendAgent, s.tellSession
	s.processTell = s.tellUnlessRetired
	s.processes.workers = s.runWorkers
	s.approve = s.approveInChat
	s.homeHost.OnChange = s.homeHostChanged
	s.events.observe = s.observeSessionStatus
	s.chat = &chat.Manager{
		Store: store,
		OrgSkills: func(a state.Agent) []string {
			var names []string
			for _, sk := range s.manager(nil).AgentOrgSkills(context.Background(), a) {
				names = append(names, sk.Name)
			}
			return names
		},
		Launch:    s.launchChat,
		Prepare:   s.prepareChatModel,
		QuietLead: s.quietLead,
		ReadyLead: func(ctx context.Context, a state.Agent) error { return s.manager(s.cfg.Log).ReadyLead(ctx, a) },
		Publish: func(ev api.ChatEvent) {
			s.events.publish(api.EventChat, ev)
			s.captureLeadTurn(ev)
		},
		Finished:          s.agentFinished,
		Activity:          s.measureAgent,
		LeadIdle:          s.leadCacheIdle,
		CacheTTL:          s.chatCacheTTL,
		KeepIdle:          s.chatKeepIdle,
		Continued:         s.chatContinued,
		Idle:              s.leadIdle,
		TurnEnded:         s.checkpointTurn,
		TurnStarted:       func(a state.Agent) { s.wakeIdle(a.Ref()) },
		TurnFinished:      s.recordTurn,
		RunEnded:          s.scheduledRunEnded,
		OwnMCP:            s.leadMCPServers,
		AuthFailed:        s.claudeAuthFailed,
		Lost:              s.agentLost,
		Limits:            s.claudeLimited,
		CodexIdle:         s.codexStatus,
		LeadAccount:       s.leadAccount,
		LeadLogins:        s.leadToolLogins,
		Logf:              s.logf,
		PermissionChanged: s.agentPermission,
		StatusFacts:       s.statusFacts,
		LeadWaiting:       s.leadWaiting,
		IdleStop:          s.chatSleepAfter,
		StayUp:            s.leadDueSoon,
		AutoApprove:       s.autoApprove,
		GoalOf:            s.chatGoalOf,
		GoalChanged:       s.goalFromTool,
		Version:           Version,
		ImageDir:          cfg.Paths.ChatImages,
		ReadOutput: func(ctx context.Context, a state.Agent, path string, before, limit int64) ([]byte, int64, int64, error) {
			return s.manager(io.Discard).FileTail(ctx, a, path, before, limit)
		},
	}
	s.askLead, s.askAside = s.askLeadSession, s.askAsideSession
	s.defaultClaudeMenu(func() *agent.Manager { return s.manager(s.cfg.Log) })
	s.poolWIP = func(ctx context.Context, a state.Agent) (string, string, error) {
		return s.manager(io.Discard).PoolWorkInProgress(ctx, a)
	}
	s.askHeadline = func(ctx context.Context, a state.Agent, model, ask string) (string, error) {
		answer, _, err := s.chat.AskAsideWith(ctx, a, model, []acp.ContentBlock{{Type: "text", Text: ask}}, state.TokensReview)
		return answer, err
	}
	s.askReview = func(ctx context.Context, a state.Agent, model string, prompt []acp.ContentBlock) (string, string, error) {
		return s.chat.AskAsideWith(ctx, a, model, prompt, state.TokensReview)
	}
	s.commentPR = s.commentOnPR
	s.askAdversarial = func(ctx context.Context, a state.Agent, model string, prompt []acp.ContentBlock) (string, string, []string, error) {
		return s.chat.AskAsideAllowing(ctx, a, model, prompt, state.TokensReview, reviewCommandAllowed)
	}
	s.incus = s.newIncusWatch()
	s.disk = s.newDiskWatch()
	s.diskCaps = s.newDiskCaps()
	s.imageCache = s.newImageCache()
	s.packageCache = s.newPackageCache()
	s.nodeModules = s.newNodeModules()
	s.packageCacheKick = make(chan struct{}, 1)
	s.trim = s.newTrimmer()
	s.worktreeTrash = make(chan struct{}, 1)
	s.dockerPruneTimeout = agent.DockerPruneTimeout
	return s, nil
}

// firewall runs the commands that let Docker's firewall pass the Incus bridge;
// the tests' daemons must not change the developer's.
var firewall dockerfw.Run = dockerfw.System

// Run serves the API on the daemon's socket (Paths.Socket) until ctx ends or
// a client asks the daemon to stop.
func (s *Server) Run(ctx context.Context) error { return s.run(ctx, nil) }

// Serve is Run on a listener the caller made, rather than the daemon's own
// socket: how another program (the hub of an AgentBox server) serves the
// daemon's API in its own process. Serve owns ln from here on, and closes it
// as it returns. The daemon's lock, and its agents' and leads' sockets, are
// still under Paths.Data, so only one daemon runs on a data directory.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if ln == nil {
		return errors.New("daemon: Serve needs a listener")
	}
	return s.run(ctx, ln)
}

func (s *Server) run(ctx context.Context, ln net.Listener) error {
	if ln != nil {
		defer func() { _ = ln.Close() }()
	}
	socket := s.cfg.Paths.Socket()
	if err := checkSocketPaths(socket, s.agentSocketPath("any")); err != nil {
		return err
	}
	if err := CheckDataDir(s.cfg.Paths.Data); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return err
	}
	// Taken first, so it is let go last: after the socket is removed and the
	// store closed, when the next daemon can have both.
	unlock, err := lockDaemon(socket, StopWait)
	if err != nil {
		return err
	}
	defer unlock()
	release, err := s.claimVM()
	if err != nil {
		_ = s.store.Close()
		return err
	}
	defer release()
	if err := s.saveServerPool(); err != nil {
		_ = s.store.Close() // New opened it, and serve, which closes it, won't run
		return err
	}
	s.useAccountPools()
	// A daemon that crashed left a record for this one to report; this one
	// leaves its own, if it does (crashes.go). Not stopped when serve panics:
	// the runtime writes its traceback after the deferred calls ran.
	stopCrashes := s.startCrashes()
	err = s.serve(ctx, socket, ln)
	stopCrashes()
	return err
}

// serve is Run once it holds the daemon's lock: on ln when the caller gave
// one (Serve), on socket otherwise.
func (s *Server) serve(ctx context.Context, socket string, ln net.Listener) error {
	// An AgentBox server has no VM, and no agents' disk to move data to.
	var moved []string
	if !s.onServer() {
		moved = s.moveDataToPool(ctx)
		s.placeNodeModules()
		s.placeWorktrees()
	}
	defer s.startTracing()()
	if limit := setMemoryLimit(); limit < math.MaxInt64 {
		s.logf("soft memory limit %d MiB (GOMEMLIMIT sets another)", limit>>20)
	}

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	s.stop = stop
	s.speechCtx = ctx
	s.jobs = newJobs(ctx, s.store, s.events)
	s.learnSecrets(ctx) // before any chat resumes: what it publishes is masked
	defer func() { _ = s.store.Close() }()
	// After the chat closes, whose turns' ends the meter's own loop is gone for.
	defer s.meter.Flush()
	defer s.chat.Close() // before the store closes: it stores what the sessions haven't

	// The socket is always there, for this machine's own clients: the CLI,
	// and the agentbox the leads run (AGENTBOX_SOCKET). A listener the
	// embedding program gave (Serve) is its hub's tunnel, which is served
	// what any hub is (embeddedHandler), never the socket's API.
	hubLn := ln
	where := socket
	if err := claimSocket(socket); err != nil {
		return err
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	// Closing it would unlink the path whoever's socket it is by then.
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	defer removeOwnSocket(socket)()
	if err := os.Chmod(socket, 0o600); err != nil {
		_ = ln.Close()
		return err
	}
	if hubLn != nil {
		where += " and " + hubLn.Addr().Network() + " " + hubLn.Addr().String()
		// What tells the CLI never to start a daemon of its own here.
		if err := MarkServerData(s.cfg.Paths.Data); err != nil {
			_ = ln.Close()
			return err
		}
	}

	s.reconcile(ctx)
	s.holdReview(ctx)
	if !s.onServer() {
		// Both serve machines on this one's bridge, which a server hasn't.
		s.servePreview(ctx)
		s.serveImageCache(ctx)
	} else {
		s.placeOnServerPool(ctx)
	}
	s.applyLAN(ctx)
	s.startShareRemotes(ctx)
	s.bgChecks.Go(func() { s.sweepHere(ctx) })
	s.bgChecks.Go(func() { s.maskStoredSecrets(ctx) })
	s.bgChecks.Go(func() { s.learnGitHubIdentities(ctx) })
	s.bgChecks.Go(func() { s.shareMeter(ctx) })
	defer s.closeLAN()
	s.applyMCPLocal(ctx)
	defer s.closeMCPLocal()
	s.startConnect(ctx)
	defer s.closeConnect()
	s.startProjectSync(ctx)
	s.watchTheme(ctx)
	defer s.fileWatches.closeAll()
	// Run's own loops end with it, and it waits for them: deferred after the
	// store's Close, this runs before it, so none of them outlives the
	// database or the daemon it reports on. stop first, for a Serve that
	// failed rather than being stopped.
	var loops sync.WaitGroup
	defer func() {
		stop()
		loops.Wait()
		s.bgChecks.Wait()
		s.skillSyncs.Wait()
		s.connectorSyncs.Wait()
		s.briefRewrites.Wait()
		s.mergeFrees.Wait()
		s.finishReviews.Wait()
		s.vgpu.wg.Wait()
	}()
	if !s.onServer() {
		s.killReclaimWriters()
	}
	s.firstSweeps.Add(5)
	// Before anything lists past agents or makes one.
	s.recoverRestores(ctx)
	loops.Go(func() { s.watch(ctx) })
	loops.Go(func() { s.sampleAgentResources(ctx) })
	loops.Go(func() { s.meter.Run(ctx.Done()) })
	loops.Go(func() { s.watchAccountHubs(ctx) })
	loops.Go(func() { s.sweepMedia(ctx) })
	loops.Go(func() { s.emptyWorktreeTrash(ctx) })
	loops.Go(func() { s.sweepFinishedAgents(ctx) })
	loops.Go(func() { s.sweepStaleWorktrees(ctx) })
	if !s.onServer() {
		loops.Go(func() { s.sweepStoppedMachines(ctx) })
	}
	loops.Go(func() { s.sweepMemories(ctx) })
	loops.Go(func() { s.sweepIdleAgents(ctx) })
	loops.Go(func() { s.sweepSessions(ctx) })
	loops.Go(func() { s.runPackChats(ctx) })
	loops.Go(func() { s.runUsage(ctx) })
	// The VM's memory, disk and cgroups are an AgentBox server's pod's, which
	// Kubernetes looks after.
	if !s.onServer() {
		if s.guest == "" {
			loops.Go(func() { s.runIdleReclaim(ctx) })
			loops.Go(func() { s.runDiskCaps(ctx) })
		}
		loops.Go(func() { s.runTrim(ctx) })
		loops.Go(func() {
			s.protectVM()
			s.runPressure(ctx)
		})
	}
	loops.Go(func() { s.watchUpdates(ctx) })
	loops.Go(func() { s.watchUsage(ctx, realUsageClock()) })
	loops.Go(func() { s.watchStalls(ctx) })
	if os.Getenv("AGENTBOX_GITHUB_DEBUG") != "" {
		// Every request to GitHub, with who asked and what is left: the
		// totals are in agentbox github usage either way.
		github.DebugLog = s.logf
	}
	// Goals kept from before pr_open and ci_green were removed lose them.
	loops.Go(func() { s.dropRemovedGoalChecks(ctx) })
	loops.Go(func() { s.watchPullRequests(ctx) })
	// Scheduled tasks, starting with any that fell due while it was down.
	loops.Go(func() { s.runSchedules(ctx) })
	loops.Go(func() { s.reconcilePullRequests(ctx) })
	loops.Go(func() { s.runIssuePickup(ctx) })
	// What looks after Incus, its bridge and its machines' caches; an
	// AgentBox server has none of them (serverpool.go).
	// Projects' base branches follow their remotes: git, here as anywhere.
	loops.Go(func() { s.syncBases(ctx) })
	if s.onServer() {
		s.firstSweeps.Done() // dropOldLimits' share of the first sweeps
	} else {
		// Incus is asked only from here on: nothing before Serve may wait on it.
		loops.Go(func() { s.watchIncus(ctx) })
		loops.Go(func() { s.watchDisk(ctx) })
		loops.Go(func() { s.watchPackageCache(ctx) })
	}
	switch {
	case s.onServer():
	case s.guest != "":
		s.firstSweeps.Done()
	default:
		loops.Go(func() { s.dropOldLimits(ctx) })
		// Docker's firewall drops what the Incus bridge forwards, and a Docker
		// Desktop that starts after this daemon rebuilds the chain without our rules.
		loops.Go(func() { dockerfw.Watch(ctx, time.Minute, firewall, s.logf) })
		// Nor may its DNS, IPv6 or MTU work though the machine's do (bridgecheck).
		loops.Go(func() { s.checkBridgeOnce(ctx) })
	}
	loops.Go(func() { s.refreshConnectors(ctx) })
	loops.Go(func() { s.startCommandHost(ctx) })
	loops.Go(func() { s.dropMovedData(ctx, moved) })
	loops.Go(func() { s.sendCrashes(ctx) })
	loops.Go(func() { s.tellShareAddresses(ctx) })
	s.runCtx = ctx
	// Before anything below starts a chat, which may remember a newer menu.
	if _, err := s.seenClaudeModels(ctx); err != nil {
		s.logf("recording the Claude models there are: %v", err)
	}
	loops.Go(func() { s.resumePairedLeads(ctx) })
	// After_retire hooks a stopped daemon claimed but didn't make.
	loops.Go(func() { s.resumeHookRuns(ctx) })
	// Agents placed on pools are where they were: their sockets come back.
	if err := s.manager(s.cfg.Log).KeepPoolAgents(ctx); err != nil {
		s.logf("pool agents: %v", err)
	}
	// Their chats kept working in their runners: what they left open stays
	// open until the daemon has reattached to them (pooldetached.go).
	poolChats := s.expectPoolChats(ctx)
	// The turns the last daemon left running carry on (restart.go), once the
	// API that their chats' tools call back is up; those of the pool chats
	// reattached to are running still.
	loops.Go(func() {
		s.continueTurnsBut(ctx, s.reattachPoolChats(ctx, poolChats), sync.OnceFunc(s.firstSweeps.Done))
	})
	loops.Go(func() { s.rearmLimits(ctx) })
	loops.Go(func() { s.unloadChats(ctx) })
	// Queued agents start as running ones make room (queue.go), and what an
	// earlier daemon left queued is looked at now.
	loops.Go(func() { s.runAgentQueue(ctx) })
	s.startRemote(ctx)
	// A new AgentBox may pin newer agent tools than the base image has: they
	// are moved on in the background, while agents go on being made from it.
	if !s.onServer() && s.guest == "" {
		go s.updateBaseTools(ctx)
		// And past them, to the newest Claude Code, when you asked for that.
		loops.Go(func() { s.watchToolUpdates(ctx) })
	} else {
		loops.Go(func() { s.watchClaudeMenu(ctx) })
	}
	// A new installation's first base image is fetched at once, while you
	// finish Setup and talk to your projects' chats (imagebuild.go).
	if s.cfg.FetchImage && !s.onServer() && s.guest == "" {
		loops.Go(func() { s.fetchFirstImage(ctx) })
	}
	// Media made on the VM's own disk goes to the host's share, where the app
	// can open it; it is served from where it was until it has moved.
	loops.Go(func() {
		if s.onServer() {
			return
		}
		if n, err := s.manager(io.Discard).MoveMedia(); err != nil {
			s.logf("moving media to %s: %v (%d item(s) moved)", s.cfg.Paths.Media(), err, n)
		} else if n > 0 {
			s.logf("moved %d media item(s) to %s", n, s.cfg.Paths.Media())
		}
	})

	srv := &http.Server{Handler: s.socketHandler(), BaseContext: func(net.Listener) context.Context { return ctx }, ConnContext: withPeer}
	var hubSrv *http.Server
	if hubLn != nil {
		hubSrv = &http.Server{Handler: s.embeddedHandler(), BaseContext: func(net.Listener) context.Context { return ctx }}
	}
	shutDown := make(chan struct{})
	go func() {
		defer close(shutDown)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if hubSrv != nil {
			_ = hubSrv.Shutdown(shutdown)
		}
		_ = srv.Shutdown(shutdown)
		s.follow.Wait()
		s.closeAgentAPIs()
		s.closeLeadAPIs()
		s.connectors.Close()
	}()
	s.logf("AgentBox daemon %s listening on %s%s", Version, where, s.serverNote())
	if hubSrv != nil {
		// The embedding program's listener is the one whose end ends the
		// daemon; the socket stops with it.
		go func() {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
				s.logf("the socket %s stopped: %v", socket, err)
			}
		}()
		err = hubSrv.Serve(hubLn)
	} else {
		err = srv.Serve(ln)
	}
	// A listener that stopped on its own (the embedding program closed it)
	// stops the daemon too: its jobs are cancelled rather than waited out.
	stop()
	s.jobs.wait()
	// And its sockets are gone before the lock is, which the next daemon
	// takes to make its own at the same paths.
	<-shutDown
	s.logf("stopped")
	// A listener closed by the program that gave it (Serve) is a stop too.
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// maxSocketPath is the longest path a unix socket can have on Linux: 108 bytes,
// including the terminating NUL.
const maxSocketPath = 107

// checkSocketPaths fails early and clearly when a socket path is too long;
// otherwise listening fails with "invalid argument".
func checkSocketPaths(paths ...string) error {
	for _, p := range paths {
		if len(p) > maxSocketPath {
			return fmt.Errorf("the socket path %s is %d bytes, longer than unix sockets allow (%d): use a shorter XDG_DATA_HOME", p, len(p), maxSocketPath)
		}
	}
	return nil
}

// removeOwnSocket returns a func that removes socket as the daemon stops, if
// it is still the one it listened on: a daemon without the lock (an older
// AgentBox) may have replaced it with its own by then. The same inode isn't
// enough to say so, since a file system hands a freed one straight out again;
// the time it was made is what tells two sockets apart.
func removeOwnSocket(socket string) func() {
	mine, err := os.Stat(socket)
	return func() {
		now, nowErr := os.Stat(socket)
		if err == nil && nowErr == nil && os.SameFile(mine, now) && mine.ModTime().Equal(now.ModTime()) {
			_ = os.Remove(socket)
		}
	}
}

// claimSocket refuses to start a second daemon and removes a stale socket file.
func claimSocket(path string) error {
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
		_ = conn.Close()
		return fmt.Errorf("another AgentBox daemon is already listening on %s", path)
	}
	return os.Remove(path)
}

// reconcile brings state left by a previous daemon, or by an older AgentBox,
// up to date.
func (s *Server) reconcile(ctx context.Context) {
	if n, err := s.store.FailRunningJobs(ctx, "the daemon stopped while this job was running", time.Now()); err != nil {
		s.logf("reconcile jobs: %v", err)
	} else if n > 0 {
		s.logf("marked %d interrupted job(s) as failed", n)
	}
	// A credential request waits on its agent's call, and no call outlives
	// the daemon it was made to (D95).
	s.cancelCredentialRequests(ctx, "", "", "AgentBox restarted while it waited, which ended the agent's call. The agent asks again if it still needs it.")
	if err := s.serveLeadAPI(state.HomeProject); err != nil {
		s.logf("Home chat API socket: %v", err)
	}
	if projects, err := s.store.Projects(ctx); err == nil {
		for _, p := range projects {
			if err := s.serveLeadAPI(p.Name); err != nil {
				s.logf("lead API socket for %s: %v", p.Name, err)
			}
		}
	}
	agents, err := s.store.Agents(ctx, "")
	if err != nil {
		s.logf("reconcile agents: %v", err)
		return
	}
	// Nothing here asks Incus, which may not answer (incuswatch.go): the
	// agents' side of their in-agent API is settleMachines', once it does.
	m := s.manager(s.cfg.Log)
	for _, a := range agents {
		if err := m.LockAgentWorktree(ctx, a); err != nil {
			s.logf("lock worktree for %s: %v", a.Ref(), err)
		}
		if a.IsLead() {
			continue // no machine, so no in-agent API and nothing to bring up
		}
		if err := s.serveAgentAPI(a.Instance); err != nil {
			s.logf("in-agent API socket for %s: %v", a.Ref(), err)
		}
	}
}

// runtime is where the agents' machines run: Incus, and a pool for each
// agent placed on one. What looks at one agent's machine asks it, not Incus,
// which knows nothing of a pool agent's.
func (s *Server) runtime() agentrt.Runtime {
	return agentrt.Placed{Local: agentrt.Incus{Client: s.cfg.Incus}, Remote: s.pools}
}

func (s *Server) manager(log io.Writer) *agent.Manager {
	return &agent.Manager{
		Store:               s.store,
		Runtime:             s.runtime(),
		Pools:               s.pools,
		Paths:               s.cfg.Paths,
		Creds:               credentials.Store{Dir: s.cfg.Paths.Credentials()},
		LearnGitHubIdentity: s.learnGitHubIdentity,
		Secrets:             s.secrets(),
		User:                s.cfg.User,
		Log:                 log,
		AgentSocket:         s.agentSocketPath,
		SecretProxySocket:   s.secretProxySocket(),
		SecretProxyCA:       s.secretProxyCA(),
		Binary:              s.cfg.Binary,
		BrowserSocket:       s.browserSocketPath,
		AndroidSDK:          findAndroidSDK,
		IOSScreenshot:       s.iosScreenshot,
		LeadSocketPath:      s.sessionSocketPath,
		LeadQuiet:           func(a state.Agent) bool { return s.chat != nil && s.chat.LeadQuiet(a) },
		DesktopTheme:        s.desktopTheme,
		ImageCacheSocket:    s.imageCacheSocket,
		PackageCacheDir:     s.packageCacheDir,
		Admit:               s.admitBoot,
		OnPause: func(a state.Agent, paused bool) {
			s.measurePause(a, paused)
			if s.chat != nil {
				s.chat.Paused(a, paused)
			}
		},
		NodeModules:     s.nodeModules,
		NodeModulesOn:   s.nodeModulesOn,
		ShareRoom:       s.shareRoom,
		ShareBusy:       s.shareBusy,
		WorktreeTrashed: s.worktreeTrashed,
		PoolRemote:      s.poolRemote,
		PoolOnly:        s.cfg.PoolOnly,
		LeadSandbox:     s.cfg.LeadSandbox,
		Later:           s.finishAgent,
		BaseMoved:       s.tellBaseMoved,
	}
}

// finishAgent runs what is left of making an agent beside its first turn
// (agent.Manager.Later). It logs to the daemon's log, since the create's job,
// and its log, end once the agent has begun.
func (s *Server) finishAgent(rest func(context.Context, *agent.Manager)) {
	s.bgChecks.Go(func() { rest(s.background(), s.manager(s.cfg.Log)) })
}

// tellBaseMoved tells an agent at work on its first task that its base branch
// had moved when it began (agent.Manager.BaseMoved).
//
// The remote may answer before the create's job has sent the task, which has
// to be the agent's first message, so the note waits for that job's end. It
// doesn't hold the caller: a catch-up, before the task, waits for it.
func (s *Server) tellBaseMoved(_ context.Context, a state.Agent, note string) {
	s.onceItsMade(a.Ref(), func() {
		if _, err := s.chat.Send(a, note); err != nil {
			s.logf("telling %s that its base branch moved: %v", a.Ref(), err)
		}
	})
}

// secrets is the store of keys and tokens the user hands to agents, sealed
// under the machine's secrets key.
func (s *Server) secrets() secrets.Store {
	return secrets.Store{State: s.store, KeyPath: s.cfg.Paths.SecretsKey()}
}

func (s *Server) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	_, _ = fmt.Fprintf(s.cfg.Log, "%s %s\n", time.Now().Format(time.DateTime), line)
	s.noteLog(line)
}

// logTo is logf before there's a Server.
func logTo(w io.Writer) func(format string, args ...any) {
	return func(format string, args ...any) {
		_, _ = fmt.Fprintf(w, "%s %s\n", time.Now().Format(time.DateTime), fmt.Sprintf(format, args...))
	}
}

// projectBySlug lets every request name a project by what it is called as
// well as by its slug, the one the handlers all work with: a {project} in its
// path, or a ?project= in its query, that is a project's display name is
// turned into that project's slug before the handler reads it. Anything that
// names no project is left as it is, for the handler to refuse or, for a
// project that has gone, to go on reading by (the token ledger's rows outlive
// their project).
func (s *Server) projectBySlug(r *http.Request) {
	slug := func(ref string) string {
		if ref == "" || ref == state.HomeProject {
			return ref
		}
		if p, err := s.store.Project(r.Context(), ref); err == nil {
			return p.Name
		}
		return ref
	}
	if ref := r.PathValue("project"); ref != "" {
		r.SetPathValue("project", slug(ref))
	}
	if q := r.URL.Query(); q.Has("project") {
		if ref := q.Get("project"); slug(ref) != ref {
			q.Set("project", slug(ref))
			r.URL.RawQuery = q.Encode()
		}
	}
}

func (s *Server) routes() http.Handler {
	mux, _ := s.apiRoutes()
	return s.shellShowsRun(mux, traceAPI("", mux, true))
}

// apiRoutes is the API's mux, and the pattern of every route on it: what
// TestEveryRouteIsClassifiedForPhones walks, as each must be decided on for
// phones (lan.go).
func (s *Server) apiRoutes() (*http.ServeMux, []string) {
	mux := http.NewServeMux()
	var patterns []string
	h := func(pattern string, fn func(http.ResponseWriter, *http.Request) error) {
		patterns = append(patterns, pattern)
		fn = s.serverRoute(pattern, fn)
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			defer s.recoverPanic(w, r)
			s.projectBySlug(r)
			if err := fn(w, r); err != nil {
				writeError(w, err)
			}
		})
	}
	h("GET /v1/version", s.version)
	// The Home chat on the user's computer: the app's helper there, and the
	// stdio of the MCP server it starts (homehost.go).
	h("GET "+homehost.Path, s.attachHomeHost)
	h("GET "+homehost.MCPPath, s.homeHostMCP)
	h("POST /v1/shutdown", s.shutdown)

	h("GET /v1/theme", s.themeStatus)
	h("PATCH /v1/theme", s.updateTheme)
	s.speechRoutes(h)
	h("GET /v1/customization", s.getCustomization)
	h("PATCH /v1/customization", s.patchCustomization)
	h("DELETE /v1/customization", s.resetCustomization)
	h("GET /v1/update", s.getUpdate)
	h("GET /v1/update/release", s.getLatestRelease)
	h("GET /v1/settings", s.settings)
	h("PATCH /v1/settings", s.updateSettings)
	// What every chat spent, kept after its agent is gone (D83).
	h("GET /v1/tokens", s.tokenReport)
	h("GET /v1/tokens/turns", s.tokenTurns)
	h("GET /v1/timing", s.timingReport)
	// Where agents' time goes, and their waits for CPU, disk and memory.
	h("GET /v1/resource-time", s.vmResourceTime)
	h("GET /v1/projects/{project}/resource-time", s.projectResourceTime)
	h("GET /v1/agents/{project}/{agent}/resource-time", s.agentResourceTime)
	// The user's week with AgentBox, for its page and share cards.
	h("GET /v1/recap", s.recap)
	// What Anthropic last said about each Claude account's usage limits (D85).
	h("GET /v1/limits", s.claudeLimits)
	h("GET /v1/github/usage", s.githubUsage)
	h("GET /v1/github/repos", s.githubRepos)
	h("GET /v1/github/repos/search", s.searchGitHubRepos)

	// The app's search palette: everything, in every project, in one call.
	h("GET /v1/search", s.search)

	// The Home Dashboard's Graph: how projects and agents connect.
	h("GET /v1/graph", s.graph)

	h("GET /v1/projects", s.listProjects)
	h("GET /v1/overview", s.overview)
	h("POST /v1/projects", s.addProject)
	h("POST /v1/projects/clone", s.cloneProject)
	// When each project last did anything, for the sidebar's order: polled.
	h("GET /v1/project-activity", s.projectActivity)
	// How the sidebar is organised (D79): the sections, and one layout that
	// carries a whole new order rather than a move to infer the rest from.
	h("GET /v1/sections", s.listSections)
	h("POST /v1/sections", s.addSection)
	h("PATCH /v1/sections/{id}", s.updateSection)
	h("DELETE /v1/sections/{id}", s.removeSection)
	h("GET /v1/sections/{id}/icon", s.getSectionIcon)
	h("PUT /v1/sections/{id}/icon", s.setSectionIcon)
	h("DELETE /v1/sections/{id}/icon", s.resetSectionIcon)
	h("PUT /v1/projects/layout", s.setProjectLayout)
	// UI v2's sidebar: the projects hidden from it.
	h("GET /v1/sidebar", s.sidebarLayout)
	h("PUT /v1/sidebar", s.setSidebarLayout)
	h("GET /v1/projects/{project}", s.getProject)
	h("PATCH /v1/projects/{project}", s.updateProject)
	h("DELETE /v1/projects/{project}", s.removeProject)
	// Each project's icon: the one chosen, or the one its repository has.
	h("GET /v1/projects/{project}/icon", s.getProjectIcon)
	h("GET /v1/projects/{project}/icon/candidates", s.projectIconCandidates)
	h("GET /v1/projects/{project}/terminals", s.terminalTails)
	h("GET /v1/projects/{project}/synced-agents", s.listSyncedAgents)
	h("DELETE /v1/projects/{project}/remote-agents/{machine}/{agent}", s.removeRemoteAgent)
	h("PUT /v1/projects/{project}/icon", s.setProjectIcon)
	h("DELETE /v1/projects/{project}/icon", s.deleteProjectIcon)
	h("GET /v1/projects/{project}/brief", s.brief)
	// Scheduled tasks (schedules.go).
	s.scheduleRoutes("/v1/projects/{project}", "user", h)
	// The project's todo list (todos.go).
	s.todoRoutes("/v1/projects/{project}", false, h)
	h("GET /v1/todos/counts", s.todoCounts)
	// The quota planner, over that list (quota.go).
	h("GET /v1/projects/{project}/quota-plan", s.getQuotaPlan)
	h("PATCH /v1/projects/{project}/quota-plan", s.setQuotaPlan)
	h("GET /v1/instructions", s.getInstructions)
	h("PUT /v1/instructions", s.setInstructions)
	// Agent lifecycle hooks (hooks.go).
	s.hookRoutes("/v1/projects/{project}", "user", h)
	h("GET /v1/projects/{project}/agent-files", s.getAgentFiles)
	h("PUT /v1/projects/{project}/agent-files", s.setAgentFiles)
	h("GET /v1/projects/{project}/notes", s.getNotes)
	h("PUT /v1/projects/{project}/notes", s.setNotes)
	h("GET /v1/projects/{project}/sync", s.getProjectSync)
	h("PUT /v1/projects/{project}/sync", s.setProjectSync)
	// The chat's sessions (leadsessions.go). Every route of the project's
	// chat is also under /sessions/{session}/, for one session; without one,
	// or ?session=, it is the session most recently active.
	sessionRoute := func(pattern string, fn func(http.ResponseWriter, *http.Request) error) {
		h(pattern, fn)
		method, path, _ := strings.Cut(pattern, " ")
		h(method+" "+strings.Replace(path, "/{project}/", "/{project}/sessions/{session}/", 1), fn)
	}
	h("GET /v1/projects/{project}/sessions", s.listSessions)
	h("POST /v1/projects/{project}/sessions", s.newSession)
	h("PATCH /v1/projects/{project}/sessions/{session}", s.renameSession)
	h("PUT /v1/projects/{project}/sessions/order", s.orderSessions)
	h("GET /v1/projects/{project}/session-groups", s.listSessionGroups)
	h("POST /v1/projects/{project}/session-groups", s.newSessionGroup)
	h("PUT /v1/projects/{project}/session-groups/order", s.orderSessionGroups)
	h("PATCH /v1/projects/{project}/session-groups/{group}", s.updateSessionGroup)
	h("DELETE /v1/projects/{project}/session-groups/{group}", s.ungroupSessions)
	h("DELETE /v1/projects/{project}/sessions/{session}", s.deleteSession)
	h("POST /v1/projects/{project}/sessions/{session}/close", s.closeSession)
	h("POST /v1/projects/{project}/sessions/{session}/reopen", s.reopenSession)
	h("POST /v1/projects/{project}/sessions/{session}/seen", s.seeSession)
	h("POST /v1/projects/{project}/sessions/{session}/snooze", s.snoozeSession)
	h("GET /v1/projects/{project}/sessions/{session}/output", s.sessionOutputRoute)
	sessionRoute("GET /v1/projects/{project}/chat", s.getChat(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/chat/search", s.searchChat(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/chat/read", s.getChatRead(s.leadFromPath))
	sessionRoute("PUT /v1/projects/{project}/chat/read", s.readChat(s.leadFromPath))
	sessionRoute("POST /v1/projects/{project}/chat/unread", s.unreadChat(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/chat/items/{item}", s.getChatItem(s.leadFromPath))
	sessionRoute("DELETE /v1/projects/{project}/chat", s.clearChat(s.leadFromPath))
	sessionRoute("POST /v1/projects/{project}/chat/start", s.startChat(s.ensureLeadFromPath))
	sessionRoute("POST /v1/projects/{project}/chat/messages", s.sendChat(s.leadForMessage))
	sessionRoute("PATCH /v1/projects/{project}/chat/messages/{item}", s.editChatMessage(s.leadFromPath))
	sessionRoute("DELETE /v1/projects/{project}/chat/messages/{item}", s.withdrawChatMessage(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/chat/images/{image}", s.chatImage(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/chat/files/{file}", s.chatFile(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/chat/background/{task}", s.chatBackgroundTask(s.leadFromPath))
	sessionRoute("POST /v1/projects/{project}/chat/cancel", s.cancelChat(s.leadFromPath))
	sessionRoute("POST /v1/projects/{project}/chat/reload", s.reloadChatTools(s.leadFromPath))
	sessionRoute("POST /v1/projects/{project}/chat/rollover", s.rolloverChat)
	// The pages the project's chats published on Hatch (artifacts.go).
	h("GET /v1/projects/{project}/artifacts", s.listArtifacts)
	h("GET /v1/projects/{project}/artifacts/{id}", s.previewArtifact)
	h("GET /v1/projects/{project}/artifacts/{id}/page", s.artifactPage)
	sessionRoute("POST /v1/projects/{project}/chat/publish", s.publishRender(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/chat/cache", s.chatCache)
	sessionRoute("POST /v1/projects/{project}/chat/cache", s.chatCacheChoice)
	sessionRoute("POST /v1/projects/{project}/chat/permissions/{item}", s.answerChat(s.leadFromPath))
	sessionRoute("POST /v1/projects/{project}/chat/status/{item}/send", s.sendStatusToAgent(s.ensureLeadFromPath))
	sessionRoute("POST /v1/projects/{project}/chat/agent-permissions/{item}/dismiss", s.dismissAgentPermission(s.leadFromPath))
	sessionRoute("PUT /v1/projects/{project}/chat/options/{option}", s.setChatOption(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/chat/runners", s.chatRunners)
	sessionRoute("PUT /v1/projects/{project}/chat/runner", s.setChatRunner)
	sessionRoute("GET /v1/projects/{project}/files", s.listFiles(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/files/list", s.listFolder(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/files/read", s.readFile(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/files/status", s.fileStatus(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/files/sqlite", s.readSQLite(s.leadFromPath))
	sessionRoute("GET /v1/projects/{project}/lead", s.projectChat)
	sessionRoute("DELETE /v1/projects/{project}/lead", s.resetProjectChat)
	h("GET /v1/projects/{project}/fleet", s.fleet)
	h("GET /v1/projects/{project}/machines", s.projectMachines)
	h("GET /v1/projects/{project}/desktops", s.projectDesktops)
	h("GET /v1/projects/{project}/credentials", s.projectCredentials)
	h("GET /v1/projects/{project}/agent-events", s.projectAgentEvents)
	h("GET /v1/projects/{project}/review", s.projectReview)
	h("GET /v1/review", s.allReview)
	h("PUT /v1/review/order", s.setReviewOrder)
	h("GET /v1/projects/{project}/work", s.projectWork)
	h("GET /v1/work", s.allWork)
	h("POST /v1/agents/{project}/{agent}/review", s.reviewAgent)
	h("POST /v1/agents/{project}/{agent}/queue", s.queuedAgent)
	h("POST /v1/agents/{project}/{agent}/request-changes", s.requestChanges)
	h("POST /v1/agents/{project}/{agent}/decline", s.declineAgent)
	h("GET /v1/agents/{project}/{agent}/review-notes", s.listReviewNotes)
	h("POST /v1/agents/{project}/{agent}/review-notes", s.addReviewNote)
	h("PATCH /v1/agents/{project}/{agent}/review-notes/{id}", s.editReviewNote)
	h("DELETE /v1/agents/{project}/{agent}/review-notes/{id}", s.deleteReviewNote)
	h("GET /v1/agents/{project}/{agent}/case", s.agentCase)
	h("PUT /v1/agents/{project}/{agent}/case/marks", s.markCase)
	h("GET /v1/agents/{project}/{agent}/round", s.agentRound)
	h("POST /v1/agents/{project}/{agent}/round/seen", s.seeRound)
	h("POST /v1/agents/{project}/{agent}/review-notes/{id}/answer", s.answerNote(s.agentFromPath))
	h("GET /v1/agents/{project}/{agent}/claims", s.claims("list", s.agentFromPath))
	h("POST /v1/agents/{project}/{agent}/claims", s.claims("add", s.agentFromPath))
	h("DELETE /v1/agents/{project}/{agent}/claims/{id}", s.claims("remove", s.agentFromPath))
	h("PUT /v1/agents/{project}/{agent}/headline", s.setHeadline(state.HeadlineLead, s.agentFromPath))
	h("GET /v1/projects/{project}/questions", s.projectQuestions)
	h("POST /v1/projects/{project}/questions/{id}/answer", s.answerAsUser)
	h("POST /v1/projects/{project}/questions/{id}/dismiss", s.dismissQuestion)
	h("POST /v1/projects/{project}/questions/{id}/credential", s.answerCredential)
	h("POST /v1/projects/{project}/retire", s.retire)
	h("GET /v1/projects/{project}/media", s.projectMedia)
	h("GET /v1/projects/{project}/media/counts", s.projectMediaCounts)
	h("POST /v1/projects/{project}/media/delete", s.deleteProjectMedia)
	h("GET /v1/projects/{project}/pulls", s.projectPullRequests)
	h("POST /v1/projects/{project}/pulls/{number}/merge", s.mergePullRequest)
	h("POST /v1/projects/{project}/pulls/{number}/merge-when-green", s.mergeWhenGreen)
	h("DELETE /v1/projects/{project}/pulls/{number}/merge-when-green", s.cancelMergeWhenGreen)
	h("POST /v1/projects/{project}/pulls/{number}/labels", s.editPullRequestLabels)
	h("GET /v1/projects/{project}/labels", s.projectLabels)
	h("GET /v1/projects/{project}/pr-steering", s.getPRSteering)
	h("PUT /v1/projects/{project}/pr-steering", s.byUser(s.putPRSteering))
	h("POST /v1/projects/{project}/pr-steering/users", s.byUser(s.addPRSteerUser))
	h("DELETE /v1/projects/{project}/pr-steering/users/{user}", s.byUser(s.removePRSteerUser))
	h("GET /v1/projects/{project}/issues", s.projectIssues)
	h("GET /v1/projects/{project}/forge-link", s.forgeLink)
	h("GET /v1/projects/{project}/pulls/{number}", s.pullRequestDetail)
	h("PUT /v1/projects/{project}/pulls/{number}/fork-allowed", s.byUser(s.allowForkPull))
	h("DELETE /v1/projects/{project}/pulls/{number}/fork-allowed", s.byUser(s.disallowForkPull))
	h("GET /v1/projects/{project}/fork-authors", s.getForkAuthors)
	h("POST /v1/projects/{project}/fork-authors", s.byUser(s.addForkAuthor))
	h("DELETE /v1/projects/{project}/fork-authors/{user}", s.byUser(s.removeForkAuthor))
	h("GET /v1/projects/{project}/pulls/{number}/files", s.pullRequestFiles)
	h("GET /v1/projects/{project}/pulls/{number}/diff", s.pullFileDiff)
	h("GET /v1/projects/{project}/pulls/image", s.pullRequestImage)
	h("GET /v1/skills", s.listSkills)
	h("GET /v1/org-skills", s.listOrgSkills)
	h("POST /v1/skills/scan", s.scanSkills)
	h("POST /v1/skills/import", s.importSkills)
	h("GET /v1/skills/{name}", s.getSkill)
	h("PUT /v1/skills/{name}", s.saveSkill)
	h("PATCH /v1/skills/{name}", s.updateSkill)
	h("DELETE /v1/skills/{name}", s.removeSkill)
	h("GET /v1/projects/{project}/skills", s.listProjectSkills)
	h("PUT /v1/projects/{project}/skills/{name}", s.setProjectSkill)
	h("GET /v1/secrets", s.listGlobalSecrets)
	h("PUT /v1/secrets/{name}", s.setGlobalSecret)
	h("PUT /v1/secrets/{name}/delivery", s.setGlobalSecretDelivery)
	h("DELETE /v1/secrets/{name}", s.removeGlobalSecret)
	h("GET /v1/projects/{project}/secrets", s.listProjectSecrets)
	h("PUT /v1/projects/{project}/secrets/{name}", s.setProjectSecret)
	h("PUT /v1/projects/{project}/secrets/{name}/delivery", s.setProjectSecretDelivery)
	h("PATCH /v1/projects/{project}/secrets/{name}", s.patchProjectSecret)
	h("DELETE /v1/projects/{project}/secrets/{name}", s.removeProjectSecret)
	h("PUT /v1/projects/{project}/secrets/{name}/shares/{peer}", s.shareProjectSecret)
	h("DELETE /v1/projects/{project}/secrets/{name}/shares/{peer}", s.unshareProjectSecret)
	h("GET /v1/projects/{project}/browser-cookies", s.getBrowserCookies)
	h("GET /v1/projects/{project}/browser-cookies/profiles", s.browserCookieProfiles)
	h("POST /v1/projects/{project}/browser-cookies/from-browser", s.importFromBrowser)
	h("POST /v1/projects/{project}/browser-cookies/from-browser-decrypted", s.importDecryptedFromBrowser)
	h("POST /v1/projects/{project}/browser-cookies/preview", s.previewBrowserCookies)
	h("PUT /v1/projects/{project}/browser-cookies", s.importBrowserCookies)
	h("DELETE /v1/projects/{project}/browser-cookies", s.removeBrowserCookies)
	for _, route := range memoryRoutes {
		h(route.method+" /v1/projects/{project}/memory"+route.path, s.memoryHandler(route.action, s.projectMemoryScope))
	}
	for _, route := range globalMemoryRoutes {
		h(route.method+" /v1/global/memory"+route.path, s.memoryHandler(route.action, globalMemoryScope("")))
	}
	h("GET /v1/projects/{project}/base", s.getBase)
	h("POST /v1/projects/{project}/base", s.saveBase)
	h("DELETE /v1/projects/{project}/base", s.removeBase)
	h("POST /v1/projects/{project}/base/revert", s.revertBase)

	h("GET /v1/pressure", s.getPressure)
	h("PUT /v1/host/load", s.putHostLoad)
	h("GET /v1/diagnostics/spans", s.diagnosticsSpans)
	h("GET /v1/diagnostics/stalls", s.diagnosticsStalls)
	h("GET /v1/diagnostics/creates", s.diagnosticsCreates)
	h("GET /v1/diagnostics/resources", s.diagnosticsResources)
	h("GET /v1/here", s.getHere)
	h("PUT /v1/here", s.putHere)
	h("DELETE /v1/here/{client}", s.leaveHere)
	h("GET /v1/presence", s.getPresence)
	h("PUT /v1/presence", s.renewPresence)
	h("DELETE /v1/presence/{client}", s.endPresence)
	h("GET /v1/diagnostics/package-cache", s.diagnosticsPackageCache)
	h("GET /v1/diagnostics/files", s.diagnosticsFiles)
	h("POST /v1/diagnostics/client-spans", s.clientSpans)
	h("GET /v1/agents", s.listAgents)
	// Past agents (archive.go): their chats read through the routes above.
	h("GET /v1/archived-agents", s.listArchived)
	h("POST /v1/archived-agents/delete", s.deleteArchivedMany)
	h("GET /v1/archived-agents/{project}/{agent}", s.getArchived)
	h("DELETE /v1/archived-agents/{project}/{agent}", s.deleteArchived)
	h("POST /v1/archived-agents/{project}/{agent}/continue", s.continueArchived)
	h("POST /v1/archived-agents/{project}/{agent}/restore", s.restoreArchived)
	// Their files, read from their branch's commit (archivedfiles.go).
	h("GET /v1/archived-agents/{project}/{agent}/files", s.archivedFiles)
	h("GET /v1/archived-agents/{project}/{agent}/diff", s.archivedDiff)
	h("GET /v1/archived-agents/{project}/{agent}/files/list", s.archivedFolder)
	h("GET /v1/archived-agents/{project}/{agent}/files/read", s.archivedRead)
	h("GET /v1/archived-agents/{project}/{agent}/files/status", s.archivedStatus)
	h("GET /v1/archived-agents/{project}/{agent}/files/sqlite", s.archivedSQLite)
	h("POST /v1/agents", s.createAgent)
	h("POST /v1/groups", s.createGroup)
	h("GET /v1/groups", s.listGroups)
	h("GET /v1/groups/{id}", s.getGroup)
	h("POST /v1/groups/{id}/keep", s.keepGroup)
	h("POST /v1/groups/{id}/close", s.closeGroup)
	h("POST /v1/groups/{id}/judge", s.judgeGroup)
	h("POST /v1/agents/stop", s.stopAgents)
	h("GET /v1/agents/{project}/{agent}", s.getAgent)
	h("PATCH /v1/agents/{project}/{agent}", s.updateAgent)
	h("PUT /v1/agents/{project}/{agent}/session", s.handOver)
	h("DELETE /v1/agents/{project}/{agent}", s.destroyAgent)
	for _, action := range []string{"start", "stop", "pause", "resume", "session"} {
		h("POST /v1/agents/{project}/{agent}/"+action, s.agentAction(action))
	}
	h("GET /v1/agents/{project}/{agent}/diff", s.diff)
	h("GET /v1/agents/{project}/{agent}/flagged-files", s.flaggedFiles)
	h("POST /v1/agents/{project}/{agent}/pool-bench", s.poolBench)
	h("POST /v1/agents/{project}/{agent}/merge", s.mergeAgent)
	h("GET /v1/agents/{project}/{agent}/disk", s.agentDisk)
	h("GET /v1/agents/{project}/{agent}/resources", s.agentResources)
	h("GET /v1/agents/{project}/{agent}/processes", s.getAgentProcesses)
	h("POST /v1/agents/{project}/{agent}/processes/{pid}/kill", s.killProcess)
	h("GET /v1/processes", s.listProcesses)
	h("GET /v1/stopped-machines", s.getStoppedMachines)
	h("POST /v1/stopped-machines/remove", s.postRemoveStopped)
	h("GET /v1/agents/{project}/{agent}/credential", s.agentCredential)
	h("GET /v1/agents/{project}/{agent}/files", s.listFiles(s.agentFromPath))
	h("GET /v1/agents/{project}/{agent}/files/list", s.listFolder(s.agentFromPath))
	h("GET /v1/agents/{project}/{agent}/files/read", s.readFile(s.agentFromPath))
	h("GET /v1/agents/{project}/{agent}/files/status", s.fileStatus(s.agentFromPath))
	h("GET /v1/agents/{project}/{agent}/files/sqlite", s.readSQLite(s.agentFromPath))
	h("GET /v1/agents/{project}/{agent}/snapshots", s.listSnapshots)
	h("POST /v1/agents/{project}/{agent}/snapshots", s.takeSnapshot)
	h("DELETE /v1/agents/{project}/{agent}/snapshots/{name}", s.deleteSnapshot)
	h("POST /v1/agents/{project}/{agent}/restore", s.restore)
	h("POST /v1/agents/{project}/{agent}/fork", s.fork)
	h("GET /v1/agents/{project}/{agent}/checkpoints", s.listCheckpoints)
	h("POST /v1/agents/{project}/{agent}/rollback", s.rollback)
	h("POST /v1/agents/{project}/{agent}/recreate", s.recreate)
	h("POST /v1/agents/{project}/{agent}/move", s.move)
	h("POST /v1/migration/check", s.checkMigration)
	s.connectorRoutes(h)
	h("GET /v1/agents/{project}/{agent}/secrets", s.listAgentSecrets)
	h("PUT /v1/agents/{project}/{agent}/secrets/{name}", s.setAgentSecret)
	h("PUT /v1/agents/{project}/{agent}/secrets/{name}/delivery", s.setAgentSecretDelivery)
	h("DELETE /v1/agents/{project}/{agent}/secrets/{name}", s.removeAgentSecret)
	h("GET /v1/agents/{project}/{agent}/terminal", s.terminal)
	h("GET /v1/agents/{project}/{agent}/terminal/command", s.terminalCommand)
	h("GET /v1/agents/{project}/{agent}/chat", s.getChat(s.agentOrArchivedFromPath))
	h("GET /v1/agents/{project}/{agent}/chat/search", s.searchChat(s.agentOrArchivedFromPath))
	h("GET /v1/agents/{project}/{agent}/chat/read", s.getChatRead(s.agentFromPath))
	h("PUT /v1/agents/{project}/{agent}/chat/read", s.readChat(s.agentFromPath))
	h("POST /v1/agents/{project}/{agent}/chat/unread", s.unreadChat(s.agentFromPath))
	h("GET /v1/chat-reads", s.listChatsUnread)
	h("GET /v1/agents/{project}/{agent}/chat/items/{item}", s.getChatItem(s.agentOrArchivedFromPath))
	h("GET /v1/agents/{project}/{agent}/timeline", s.agentTimeline)
	h("GET /v1/agents/{project}/{agent}/replay", s.agentReplay)
	h("GET /v1/agents/{project}/{agent}/replay/moments", s.agentReplayMoments)
	h("GET /v1/agents/{project}/{agent}/share", s.agentShare)
	h("DELETE /v1/agents/{project}/{agent}/chat", s.clearChat(s.agentFromPath))
	h("POST /v1/agents/{project}/{agent}/chat/start", s.startChat(s.agentFromPath))
	h("PUT /v1/agents/{project}/{agent}/viewing", s.viewAgent)
	h("POST /v1/agents/{project}/{agent}/chat/messages", s.sendChat(s.agentFromPath))
	h("PUT /v1/agents/{project}/{agent}/goal", s.putGoal(s.agentFromPath, false))
	h("DELETE /v1/agents/{project}/{agent}/goal", s.deleteGoal(s.agentFromPath))
	h("PATCH /v1/agents/{project}/{agent}/chat/messages/{item}", s.editChatMessage(s.agentFromPath))
	h("DELETE /v1/agents/{project}/{agent}/chat/messages/{item}", s.withdrawChatMessage(s.agentFromPath))
	h("GET /v1/agents/{project}/{agent}/chat/images/{image}", s.chatImage(s.agentOrArchivedFromPath))
	h("GET /v1/agents/{project}/{agent}/chat/files/{file}", s.chatFile(s.agentOrArchivedFromPath))
	h("GET /v1/agents/{project}/{agent}/chat/background/{task}", s.chatBackgroundTask(s.agentFromPath))
	h("POST /v1/agents/{project}/{agent}/chat/cancel", s.cancelChat(s.agentFromPath))
	h("POST /v1/agents/{project}/{agent}/chat/publish", s.publishRender(s.agentFromPath))
	h("POST /v1/agents/{project}/{agent}/chat/reload", s.reloadChatTools(s.agentFromPath))
	h("POST /v1/agents/{project}/{agent}/chat/resume", s.resumeChatLimit)
	h("POST /v1/agents/{project}/{agent}/chat/permissions/{item}", s.answerChat(s.agentFromPath))
	h("POST /v1/agents/{project}/{agent}/chat/status/{item}/send", s.sendStatusToAgent(s.agentFromPath))
	h("PUT /v1/agents/{project}/{agent}/chat/options/{option}", s.setChatOption(s.agentFromPath))
	h("GET /v1/agents/{project}/{agent}/chat/runners", s.agentChatRunners)
	h("PUT /v1/agents/{project}/{agent}/chat/runner", s.setAgentChatRunner)
	h("GET /v1/agents/{project}/{agent}/browser", s.browser("status", s.agentFromPath))
	h("GET /v1/agents/{project}/{agent}/browser/gpu", s.browserGPU(s.agentFromPath))
	for _, action := range []string{"start", "stop", "open"} {
		h("POST /v1/agents/{project}/{agent}/browser/"+action, s.browser(action, s.agentFromPath))
	}
	h("GET /v1/agents/{project}/{agent}/browser/view", s.browserView)
	h("POST /v1/agents/{project}/{agent}/browser/pick", s.pickElement)
	h("POST /v1/agents/{project}/{agent}/browser/pick/cancel", s.cancelPick)
	h("GET /v1/agents/{project}/{agent}/android", s.android("status", s.agentFromPath, "user"))
	for _, action := range []string{"start", "stop", "install"} {
		h("POST /v1/agents/{project}/{agent}/android/"+action, s.android(action, s.agentFromPath, "user"))
	}
	h("GET /v1/agents/{project}/{agent}/ios", s.ios("status", s.agentFromPath))
	for _, action := range iosActions {
		h("POST /v1/agents/{project}/{agent}/ios/"+action, s.ios(action, s.agentFromPath))
	}
	h("GET /v1/agents/{project}/{agent}/ios/view", s.iosView)
	h("GET /v1/agents/{project}/{agent}/android/stream", s.androidStream)
	h("GET /v1/preview", s.previewInfo)
	for _, route := range mediaRoutes {
		h(route.method+" /v1/agents/{project}/{agent}/media"+route.path, s.media(route.action, s.agentFromPath, "user"))
	}
	h("POST /v1/agents/{project}/{agent}/media/delete", s.deleteAgentMedia)
	h("GET /v1/media/{id}", s.mediaItem)
	h("GET /v1/media/{id}/file", s.mediaFile)
	h("GET /v1/media/{id}/thumb", s.mediaThumb)
	h("GET /v1/media/{id}/steps", s.mediaSteps)
	h("DELETE /v1/media/{id}", s.deleteMedia)
	h("PATCH /v1/media/{id}", s.updateMedia)
	h("GET /v1/media", s.allMedia)
	h("GET /v1/media/counts", s.allMediaCounts)
	h("GET /v1/notifications", s.notifications)
	h("POST /v1/notifications/seen", s.seeNotifications)

	h("GET /v1/usage", s.usage)
	h("GET /v1/usage/disk", s.diskUsage)
	h("POST /v1/usage/disk/trim", s.trimDisk)
	h("GET /v1/usage/disk/database", s.databaseSpace)
	h("POST /v1/usage/disk/database/reclaim", s.reclaimDatabase)
	h("GET /v1/usage/disk/reclaim", s.reclaimPlanRoute)
	h("POST /v1/usage/disk/reclaim", s.reclaimRoute)
	h("GET /v1/disk", s.getDiskGuard)
	// What AgentBox didn't carry on by itself after it stopped
	// unexpectedly, and the user's Resume all (restart.go).
	h("GET /v1/restart-hold", s.getRestartHold)
	h("POST /v1/restart-hold/resume", s.postResumeAll)
	h("GET /v1/usage/memory", s.memoryUsage)
	h("GET /v1/usage/cpu", s.cpuUsage)
	h("GET /v1/usage/host", s.hostMemory)
	h("POST /v1/usage-stats/{feature}", s.countAppFeature)
	h("GET /v1/usage-stats/pending", s.usageStatsPending)
	h("POST /v1/usage-events/setup", s.reportSetupFunnel)
	h("POST /v1/reports/draft", s.reportDraft)
	h("POST /v1/reports", s.sendReport)
	h("GET /v1/image", s.imageStatus)
	h("POST /v1/image/build", s.buildImage)
	h("GET /v1/auth", s.authStatus)
	h("POST /v1/auth/claude", s.saveClaudeToken)
	h("POST /v1/auth/claude/login", s.startClaudeLogin)
	h("POST /v1/auth/gemini/login", s.startGeminiLogin)
	h("GET /v1/auth/gemini/login/{job}", s.geminiLoginStatus)
	h("POST /v1/auth/gemini/login/{job}/code", s.geminiLoginCode)
	h("GET /v1/auth/claude/login/{job}", s.claudeLoginStatus)
	h("POST /v1/auth/claude/login/{job}/code", s.claudeLoginCode)
	h("DELETE /v1/auth/claude/{account}", s.removeClaudeAccount)
	h("POST /v1/auth/claude/{account}/default", s.setDefaultClaudeAccount)
	h("POST /v1/auth/claude/{account}/rename", s.renameClaudeAccount)
	h("GET /v1/auth/account-profiles", s.listAccountProfiles)
	h("POST /v1/auth/account-profiles", s.createAccountProfile)
	h("PATCH /v1/auth/account-profiles/{id}", s.updateAccountProfile)
	h("DELETE /v1/auth/account-profiles/{id}", s.deleteAccountProfile)
	h("POST /v1/auth/account-profiles/{id}/projects", s.assignAccountProfile)
	h("POST /v1/auth/accounts/{tool}", s.saveToolAccount)
	h("DELETE /v1/auth/accounts/{tool}/{account}", s.removeToolAccount)
	h("POST /v1/auth/accounts/{tool}/{account}/default", s.setDefaultToolAccount)
	h("POST /v1/auth/accounts/{tool}/{account}/rename", s.renameToolAccount)
	h("POST /v1/auth/cursor", s.saveCursorKey)
	h("DELETE /v1/auth/cursor", s.removeCursorLogin)
	h("POST /v1/auth/codex/login", s.startCodexLogin)
	h("GET /v1/auth/codex/login/{job}", s.codexLoginStatus)
	// A login's callback port, passed on from the user's computer to this VM
	// (logincallback.go).
	h("GET /v1/auth/callback/host", s.getLoginCallbackHost)
	h("PUT /v1/auth/callback/host", s.loginCallbackHostReport)
	h("POST /v1/auth/callback/hold", s.holdLoginCallback)
	patterns = append(patterns, api.LoginCallbackPath+"/")
	mux.Handle(api.LoginCallbackPath+"/", s.loginCallbackProxy())
	h("POST /v1/auth/cursor/login", s.startCursorLogin)
	h("GET /v1/auth/cursor/login", s.cursorLoginStatus)
	h("POST /v1/auth/github", s.saveGitHubToken)
	h("POST /v1/auth/github/login", s.startGitHubLogin)
	h("GET /v1/auth/github/login/{job}", s.githubLoginStatus)
	h("POST /v1/auth/gitlab", s.saveGitLabToken)
	h("DELETE /v1/auth/gitlab/{host}", s.removeGitLabToken)
	h("DELETE /v1/auth/github/{account}", s.removeGitHubAccount)
	h("POST /v1/auth/github/{account}/default", s.setDefaultGitHubAccount)
	h("POST /v1/auth/github/{account}/rename", s.renameGitHubAccount)
	h("GET /v1/setup", s.setup)
	h("GET /v1/tools/installs", s.toolInstalls)
	h("POST /v1/tools/{tool}/install", s.installTool)
	h("GET /v1/doctor", s.doctor)
	h("POST /v1/doctor/fix", s.doctorFix)
	h("POST /v1/doctor/home", s.doctorHome)
	// Sharing projects with other AgentBoxes, and theirs here
	// (sharepeers.go, shareremote.go).
	h("GET /v1/share", s.getShare)
	h("PATCH /v1/share", s.updateShare)
	h("POST /v1/share/pairings", s.addSharePairing)
	h("PATCH /v1/share/peers/{id}", s.updateSharePeer)
	h("GET /v1/share/peers/{id}/activity", s.sharePeerActivity)
	h("DELETE /v1/share/peers/{id}", s.removeSharePeer)
	h("POST /v1/share/remotes", s.addShareRemote)
	h("PATCH /v1/share/remotes/{id}", s.updateShareRemote)
	h("DELETE /v1/share/remotes/{id}", s.removeShareRemote)
	// A paired AgentBox's leads, through the share gateway only
	// (pairedleads.go).
	h("POST /v1/projects/{project}/paired-leads", s.leadUpFromPeer)
	h("POST /v1/paired-leads/ack", s.pairedLeadsAck)
	h("PUT /v1/paired-leads/projects", s.pairedLeadProjects)
	// Syncing with the AgentBoxes this one paired with (sync.go).
	h("POST /v1/share/sync/plan", s.planSync)
	h("POST /v1/share/sync", s.runSync)
	h("GET /v1/share/outbox", s.getShareOutbox)
	h("DELETE /v1/share/outbox/{id}", s.cancelShareQueued)
	h("GET /v1/remote", s.getRemote)
	h("PUT /v1/remote", s.connectRemote)
	h("DELETE /v1/remote", s.disconnectRemote)
	h("POST /v1/remote/pair", s.pairRemote)
	// The pools agents can run on, through a hub (pools.go).
	h("GET /v1/places", s.listPlaces)
	h("GET /v1/pools", s.listPools)
	h("POST /v1/pools/discover", s.discoverPools)
	h("PUT /v1/pools/{name}", s.connectPool)
	h("DELETE /v1/pools/{name}", s.disconnectPool)
	h("PUT /v1/pools/{name}/key", s.setPoolKey)
	h("PUT /v1/pools/{name}/projects", s.setPoolProjects)
	h("PUT /v1/pools/{name}/projects/{project}", s.allowPoolProject)
	h("DELETE /v1/pools/{name}/projects/{project}", s.disallowPoolProject)
	// Other apps paired over remote MCP (remotemcp.go). Like the rest of
	// /v1/remote, these answer on this machine only (remoteHandler).
	h("GET /v1/remote/mcp", s.getRemoteMCP)
	h("PATCH /v1/remote/mcp", s.updateRemoteMCP)
	h("GET /v1/remote/mcp/local/host", s.getMCPLocalHost)
	h("PUT /v1/remote/mcp/local/host", s.mcpLocalHostReport)
	// What an app on the user's computer sends the local MCP port there, as
	// the computer passes it on (remotemcplocal.go): its token is checked.
	h(api.MCPLocalPath, s.serveMCPLocal)
	h("POST /v1/remote/mcp/pairings", s.pairRemoteMCP)
	h("POST /v1/remote/mcp/pairings/{id}/code", s.renewRemoteMCPCode)
	h("DELETE /v1/remote/mcp/pairings/{id}", s.revokeRemoteMCP)
	// Chatting from a phone on the local network (lan.go).
	h("GET /v1/lan", s.getLAN)
	h("PATCH /v1/lan", s.updateLAN)
	h("POST /v1/lan/pairings", s.addLANPairing)
	h("DELETE /v1/lan/phones/{id}", s.removeLANPhone)
	h("PATCH /v1/lan/phones/{id}", s.updateLANPhone)
	h("GET /v1/lan/phones/{id}/audit", s.lanPhoneAudit)
	h("PUT /v1/lan/host", s.lanHostReport)
	h("GET /v1/connect", s.getConnect)
	h("PATCH /v1/connect", s.updateConnect)
	h("DELETE /v1/connect", s.unlinkConnect)
	h("POST /v1/connect/link", s.linkConnect)
	h("DELETE /v1/connect/link", s.cancelConnectLink)
	h("POST /v1/connect/approve", s.approveConnect)
	h("DELETE /v1/connect/devices/{key}", s.removeConnectDevice)
	h("GET /v1/connect/hubs", s.listConnectHubs)
	h("POST /v1/connect/hubs", s.addConnectHub)
	h("DELETE /v1/connect/hubs", s.cancelConnectHub)
	h("DELETE /v1/connect/hubs/{id}", s.removeConnectHub)
	h("GET /v1/connect/machines", s.listConnectMachines)
	h("POST /v1/connect/machines/{id}/open", s.openConnectMachine)
	h("PUT /v1/vm/share", s.shareReport)
	h("PUT /v1/lan/web/{version}/files/{path...}", s.putLANWebFile)
	h("POST /v1/lan/web/{version}", s.installLANWeb)
	patterns = append(patterns, lanNetPrefix+"/")
	netVia := lanViaSocket
	if s.cfg.PhoneURL != "" {
		netVia = lanViaHub
	}
	mux.Handle(lanNetPrefix+"/", http.StripPrefix(lanNetPrefix, s.lanHandler(netVia)))

	h("POST /v1/snaps", s.takeSnap)
	h("GET /v1/snaps", s.listSnaps)
	h("GET /v1/snaps/{id}/image", s.snapImage)
	h("POST /v1/snaps/{id}/send", s.sendSnap)
	h("DELETE /v1/snaps/{id}", s.dropSnap)
	h("GET /v1/transfer/export", s.previewExport)
	h("POST /v1/transfer/export", s.exportInstance)
	h("POST /v1/transfer/import/inspect", s.inspectImport)
	h("POST /v1/transfer/import", s.importInstance)

	h("GET /v1/jobs", s.listJobs)
	h("GET /v1/jobs/{id}", s.getJob)
	h("GET /v1/jobs/{id}/log", s.jobLog)
	h("POST /v1/jobs/{id}/cancel", s.cancelJob)
	h("GET /v1/events", s.eventStream)
	return mux, patterns
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, state.ErrNotFound), errors.Is(err, incus.ErrNotFound), errors.Is(err, memory.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, state.ErrExists), errors.Is(err, agent.ErrCloneDestExists), errors.Is(err, errSessionClosed), errors.Is(err, chat.ErrAlreadySent), errors.Is(err, state.ErrSettled):
		status = http.StatusConflict
	case errors.Is(err, incus.ErrNotAnswering):
		status = http.StatusServiceUnavailable
	case errors.As(err, new(notOnServer)), errors.Is(err, incus.ErrAbsent), errors.Is(err, agent.ErrPoolOnly):
		status = http.StatusNotImplemented
	case isDiskFull(err):
		status = http.StatusInsufficientStorage
	case errors.Is(err, errUserOnly), errors.Is(err, state.ErrTodoMarked), errors.Is(err, errFilesUserOnly):
		status = http.StatusForbidden
	case errors.As(err, new(shareRefused)), errors.As(err, new(shareNoAgents)), errors.As(err, new(shareOnlyLooks)):
		status = http.StatusForbidden
	case errors.As(err, new(shareSlotsFull)):
		status = http.StatusConflict
	}
	body := api.Error{Error: err.Error()}
	switch {
	case errors.Is(err, state.ErrSettled):
		body.Code = api.ErrorSettled
	case errors.Is(err, gitrepo.ErrNotEmpty):
		body.Code = api.ErrorFolderNotEmpty
	case errors.Is(err, gitrepo.ErrNotARepo):
		body.Code = api.ErrorNotARepository
	case errors.Is(err, gitrepo.ErrMergeConflict):
		body.Code = api.ErrorMergeConflict
		status = http.StatusConflict
	case errors.Is(err, agent.ErrCloneDestExists):
		body.Code = api.ErrorFolderExists
	case errors.As(err, new(badRepoURL)):
		body.Code = api.ErrorBadRepoURL
	case errors.As(err, new(shareSlotsFull)):
		body.Code = api.ErrorShareSlotsFull
	case errors.As(err, new(notOnServer)), errors.Is(err, incus.ErrAbsent), errors.Is(err, agent.ErrPoolOnly):
		body.Code = api.ErrorNotOnServer
		if refused := (notOnServer{}); errors.As(err, &refused) {
			body.Feature = refused.feature
		} else if errors.Is(err, agent.ErrPoolOnly) {
			// A new agent placed on this computer or another pool.
			body.Feature = api.ServerFeaturePlacement
		}
	}
	if skipping := (skippingError{}); errors.As(err, &skipping) {
		body.Skipped = toAPISkipped(skipping.skipped)
	}
	body.Code = cmp.Or(transferCode(err), body.Code)
	_ = writeJSON(w, status, body)
}

func readJSON(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("invalid request body: %w", err)
	}
	return nil
}
