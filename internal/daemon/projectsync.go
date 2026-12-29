package daemon

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/notes"
	"agentbox/internal/state"
	"agentbox/internal/transfer"
)

// Computer sync: "Sync with my computers", a project kept in step across the
// user's AgentBox Connect computers, peer to peer over the sessions each has
// with the others (connectpeers.go). Nothing goes through the Connect service
// but the list of computers and the one-time credentials that open a session;
// nothing is kept in any cloud store.
//
// Records. A synced project is a set of records, each named by its owner (a
// Connect machine id), a kind and a key, and written only by its owner:
//
//   - "row:projects" (the project's settings: transfer.SyncRows, without
//     what is each computer's own), "notes" and "secrets", owned by the
//     project's owner, the computer that first turned sync on;
//   - "row:memories", one per memory, owned by the computer it was written on;
//   - "lead", one per session of the project's chat, owned by its computer
//     (its chat rows, kept as copies: each computer has its own lead);
//   - "agent", one per agent by its id, owned by the computer it runs on: its
//     row, its last work in progress and its chat rows (syncAgent); and
//     "agent_session" beside it, its AI tool's session (agent.PackedSession),
//     so another computer can resume it.
//
// A kind this computer doesn't know is kept and passed on as it came, so a
// newer AgentBox's records reach a third computer through an older one.
//
// Versions. Since a record has one writer, two computers never change it at
// once and there is nothing to merge: a version vector per record would only
// ever have one entry that moves. So each owner numbers its own writes, one
// sequence for all its records of a project (NextSyncSeq), and a record holds
// the number of its last write; a tombstone is a write. What a computer has of
// a project is then summed up by one number per owner, the highest it holds
// (SyncVector): a vector over owners, not over records. Pulls take an owner's
// records in their order and are written in one transaction, so holding N of
// an owner means holding the last version of each of its records up to N. A
// computer that was off catches up by sending its vector to any computer
// that is on, which answers with what it holds past it, its own records and
// copies of the others' alike: the owner needn't be on.
//
// Exchange. Each computer pulls; nobody pushes. Every syncEvery a computer
// signed in to Connect (1) writes new versions of the records it owns whose
// fingerprint changed, (2) asks each of the account's computers seen lately
// which projects it syncs (GET /sync/projects), takes on any it hasn't —
// matching a project of the same repository or cloning it, as a peer machine
// does (peerProjectFor) — and (3) pulls each project they share
// (POST /sync/pull) and applies what came. The serving side answers only a
// session the service minted for one of the account's computers
// (phones.connect_machine).
//
// Secrets go only to the account's computers, sealed to the asking computer's
// own Connect client key (connect.SealTo), checked against the key its
// session is bound to: Cloudflare's tunnel ends TLS on the way, so TLS isn't
// end to end. A secrets record holds names alone; the values travel sealed
// with each pull and are never written to a record.
//
// Only a computer that syncs a project talks to the others: one that doesn't
// would open sessions (and approval prompts) with every computer of the
// account for nothing. A computer that syncs tells each of the others so
// (POST /sync/nudge) when it writes something and every syncNudgeEvery; one
// told so talks to it from then on, takes on what it syncs, and pulls at
// once. A project removed here is declined: it isn't taken on again.
//
// Work in progress. While a project syncs, each of its agents' worktrees is
// pushed every syncWIPEvery to refs/agentbox/wip/<branch> (agent.PushWIP),
// as a pool runner's is, when it changed; its "agent" record says which
// commit.

const (
	syncEvery    = 30 * time.Second
	syncWIPEvery = 5 * time.Minute
	// syncPeersFor is how long the account's list of computers is trusted,
	// and syncSeenWithin how lately a computer must have been seen for it to
	// be asked.
	syncPeersFor   = 5 * time.Minute
	syncSeenWithin = 15 * time.Minute
	// A pull answers at most syncPageRecords records and syncPageBytes of
	// them, and a computer asks again while there are more.
	syncPageRecords = 500
	syncPageBytes   = 16 << 20
	syncMaxBody     = 96 << 20
	// A record whose chat alone changed is written again at most every
	// syncChatEvery, its session every syncWIPEvery: each carries the whole
	// conversation, and packing a session copies it out of the machine.
	syncChatEvery = 2 * time.Minute
	// syncNudgeEvery is how often a computer that syncs reminds the others
	// it does, besides whenever it wrote something.
	syncNudgeEvery = 10 * time.Minute
	// Settings: the computers that told this one they sync (partners), and
	// the projects removed here that aren't to be taken on again (declined),
	// both JSON lists.
	settingSyncPartners = "sync_partners"
	settingSyncDeclined = "sync_declined"
	// syncConnectPrefix is a synced computer in a remote agent's MachineID.
	syncConnectPrefix = "connect:"
)

// Record kinds.
const (
	syncKindRowPrefix = "row:"
	syncKindNotes     = "notes"
	syncKindSecrets   = "secrets"
	syncKindLead      = "lead"
	syncKindAgent     = "agent"
	syncKindSession   = "agent_session"
)

// projectSyncState is what the sync loop keeps between rounds.
type projectSyncState struct {
	mu sync.Mutex
	// round is held through one round, so a round started by a change
	// (kick) and the timer's never overlap.
	round sync.Mutex
	peers []connect.Peer
	// peersAt is when peers was listed.
	peersAt time.Time
	// wip is the last work in progress pushed, by agent id, and wipAt when.
	wip   map[string]string
	wipAt map[string]time.Time
	kick  chan struct{}
	// nudged is when each computer was last told this one syncs.
	nudged map[string]time.Time
	// wrote says this round wrote records, so the others are told.
	wrote bool
	// pullHook, for tests, replaces the HTTP client.
	http *http.Client
}

func (st *projectSyncState) init() {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.wip == nil {
		st.wip, st.wipAt, st.nudged = map[string]string{}, map[string]time.Time{}, map[string]time.Time{}
		st.kick = make(chan struct{}, 1)
	}
}

// syncAgent is an "agent" record's body.
type syncAgent struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Title      string `json:"title,omitempty"`
	AI         string `json:"ai"`
	Branch     string `json:"branch"`
	BaseRef    string `json:"baseRef,omitempty"`
	BaseCommit string `json:"baseCommit,omitempty"`
	// Status is its row's (state.Agent*), Activity what the sidebar shows of
	// it elsewhere (api.RemoteAgent.Status).
	Status   string `json:"status"`
	Activity string `json:"activity"`
	// Computer is the Connect machine id it runs on, its owner.
	Computer string `json:"computer"`
	// WIP is the last work-in-progress commit pushed to
	// refs/agentbox/wip/<Branch>, "" before the first.
	WIP       string     `json:"wip,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	Chat      []syncItem `json:"chat"`
	// What another computer needs to carry it on (continuehere.go).
	Interface    string `json:"interface,omitempty"`
	Autonomous   bool   `json:"autonomous,omitempty"`
	FinishNotice string `json:"finishNotice,omitempty"`
	// NoFiles is state.Agent's: it stays without them wherever it goes.
	NoFiles bool `json:"noFiles,omitempty"`
	// ContinuedFrom is the computer it was taken on from, at ContinuedAt,
	// starting from the commit Took; empty for the computer that made it.
	ContinuedFrom string    `json:"continuedFrom,omitempty"`
	ContinuedAt   time.Time `json:"continuedAt,omitzero"`
	Took          string    `json:"took,omitempty"`
	// HandedTo is set once this computer handed it over to that one, and
	// LeftRef is where the work it still had went ("" for none).
	HandedTo string `json:"handedTo,omitempty"`
	LeftRef  string `json:"leftRef,omitempty"`
}

// Generation is when its computer took it on: which of an agent's copies
// carries on (liveCopy).
func (a syncAgent) Generation() time.Time {
	if !a.ContinuedAt.IsZero() {
		return a.ContinuedAt
	}
	return a.CreatedAt
}

// syncLead is a "lead" record's body: one session of the project's chat.
type syncLead struct {
	Name string `json:"name"`
	// Topic is the session's, which another computer's tab shows while
	// this one is offline (connectview.go).
	Topic string     `json:"topic,omitempty"`
	Chat  []syncItem `json:"chat"`
}

// syncItem is one chat row, as state.ChatItem.
type syncItem struct {
	ID       string          `json:"id"`
	Position int64           `json:"position"`
	Data     json.RawMessage `json:"data"`
}

// syncSecrets is a "secrets" record's body: names alone.
type syncSecrets struct {
	Names []string `json:"names"`
}

// Wire types of /sync/.
type (
	syncListed struct {
		SyncID    string    `json:"syncId"`
		Name      string    `json:"name"`
		Owner     string    `json:"owner"`
		OwnerName string    `json:"ownerName,omitempty"`
		Repo      string    `json:"repo"`
		CreatedAt time.Time `json:"createdAt"`
	}
	syncProjectsReply struct {
		Computer string       `json:"computer"`
		Projects []syncListed `json:"projects"`
	}
	syncPullRequest struct {
		SyncID string           `json:"syncId"`
		Have   map[string]int64 `json:"have"`
		// X and Y are the asking computer's Connect client key, which
		// secrets are sealed to.
		X string `json:"x"`
		Y string `json:"y"`
	}
	syncWireRecord struct {
		Owner   string `json:"owner"`
		Kind    string `json:"kind"`
		Key     string `json:"key"`
		Seq     int64  `json:"seq"`
		Deleted bool   `json:"deleted,omitempty"`
		Hash    string `json:"hash,omitempty"`
		Body    []byte `json:"body,omitempty"`
		// Sealed is a secrets record's values, name → value as JSON,
		// sealed to the asking computer.
		Sealed string `json:"sealed,omitempty"`
	}
	syncPullReply struct {
		Records []syncWireRecord `json:"records"`
		More    bool             `json:"more"`
	}
)

// syncSelf is this computer's Connect machine id, "" when it isn't signed in.
func (s *Server) syncSelf(ctx context.Context) string {
	id, _ := s.store.Setting(ctx, state.SettingConnectMachine)
	return id
}

// ---------------------------------------------------------------- the API

func (s *Server) getProjectSync(w http.ResponseWriter, r *http.Request) error {
	out, err := s.projectSyncInfo(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) setProjectSync(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	project := r.PathValue("project")
	p, err := s.store.Project(ctx, project)
	if err != nil {
		return err
	}
	var req api.ProjectSyncRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	sp, err := s.store.SyncProjectOf(ctx, project)
	switch {
	case errors.Is(err, state.ErrNotFound):
		if !req.Enabled {
			break
		}
		self := s.syncSelf(ctx)
		if self == "" {
			return errConnectNotLinked
		}
		if _, err := s.projectRepo(ctx, p.Name); err != nil {
			return err
		}
		// Another computer may sync this repository already: join it.
		look, cancel := context.WithTimeout(ctx, 20*time.Second)
		found, ok := s.syncListedFor(look, p.Name)
		cancel()
		if ok {
			sp = state.SyncProject{Project: p.Name, SyncID: found.SyncID, Owner: found.Owner, OwnerName: found.OwnerName, Enabled: true, CreatedAt: found.CreatedAt}
		} else {
			sp = state.SyncProject{Project: p.Name, SyncID: newSyncID(), Owner: self, Enabled: true}
		}
		s.syncUndecline(ctx, sp.SyncID)
		if err := s.store.SaveSyncProject(ctx, sp); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		sp.Enabled = req.Enabled
		if err := s.store.SaveSyncProject(ctx, sp); err != nil {
			return err
		}
	}
	s.logf("sync: %s is %s with this user's other computers", project, map[bool]string{true: "synced", false: "no longer synced"}[req.Enabled])
	s.kickProjectSync()
	s.events.publish(api.EventProject, api.ProjectChange{Name: project})
	out, err := s.projectSyncInfo(ctx, project)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

func newSyncID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "sync_" + hex.EncodeToString(b)
}

func (s *Server) projectSyncInfo(ctx context.Context, project string) (api.ProjectSync, error) {
	if _, err := s.store.Project(ctx, project); err != nil {
		return api.ProjectSync{}, err
	}
	self := s.syncSelf(ctx)
	out := api.ProjectSync{Linked: self != "", Computers: []api.ProjectSyncComputer{}}
	sp, err := s.store.SyncProjectOf(ctx, project)
	if errors.Is(err, state.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Enabled = sp.Enabled
	out.OwnerHere = sp.Owner == self
	out.Owner = &api.ProjectSyncComputer{ID: sp.Owner, Name: sp.OwnerName}
	if out.OwnerHere {
		out.Owner.Name = s.shareName(ctx)
	}
	peers, err := s.store.SyncPeers(ctx, sp.SyncID)
	if err != nil {
		return out, err
	}
	for _, p := range peers {
		c := api.ProjectSyncComputer{ID: p.MachineID, Name: p.Name, Error: p.Error, ApprovalCode: p.Approval}
		if !p.LastSynced.IsZero() {
			t := p.LastSynced
			c.LastSynced = &t
		}
		if !p.LastTry.IsZero() {
			t := p.LastTry
			c.LastTry = &t
		}
		if p.MachineID == sp.Owner && out.Owner.Name == "" {
			out.Owner.Name = p.Name
		}
		out.Computers = append(out.Computers, c)
	}
	return out, nil
}

// syncReadOnly refuses a change to what a synced project's owner keeps, on
// another computer: its copy would be replaced by the owner's next change.
func (s *Server) syncReadOnly(ctx context.Context, project, what string) error {
	sp, err := s.store.SyncProjectOf(ctx, project)
	if err != nil || !sp.Enabled || sp.Owner == s.syncSelf(ctx) {
		return nil
	}
	name := sp.OwnerName
	if name == "" {
		name = "the computer that first synced it"
	}
	return fmt.Errorf("%s's %s are kept on %s, which this project is synced with: change them there", project, what, name)
}

// ---------------------------------------------------------------- serving

// syncServe answers another of the account's computers: /sync/projects and
// /sync/pull on the Connect listener (lanHandler).
func (s *Server) syncServe(w http.ResponseWriter, r *http.Request, addr string) {
	ctx := r.Context()
	phone, ok := s.lanPhoneOf(w, r, addr)
	if !ok {
		return
	}
	asker := phone.ConnectMachine
	if asker == "" || phone.ConnectKey == "" {
		// A session from before sessions kept their device: the asking
		// computer drops it and opens another.
		_ = writeJSON(w, http.StatusForbidden, map[string]string{"error": "only another of this account's computers may sync, with a session opened for it", "code": "resession"})
		return
	}
	self := s.syncSelf(ctx)
	switch {
	case r.URL.Path == "/sync/projects" && r.Method == http.MethodGet:
		out := syncProjectsReply{Computer: self, Projects: []syncListed{}}
		list, err := s.store.SyncProjects(ctx)
		if err != nil {
			writeLANError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, sp := range list {
			if !sp.Enabled {
				continue
			}
			repo, err := s.projectRepo(ctx, sp.Project)
			if err != nil {
				continue
			}
			l := syncListed{SyncID: sp.SyncID, Name: sp.Project, Owner: sp.Owner, OwnerName: sp.OwnerName, Repo: repo, CreatedAt: sp.CreatedAt}
			if sp.Owner == self {
				l.OwnerName = s.shareName(ctx)
			}
			out.Projects = append(out.Projects, l)
		}
		_ = writeJSON(w, http.StatusOK, out)
	case r.URL.Path == "/sync/nudge" && r.Method == http.MethodPost:
		// The asker syncs projects: talk to it from now on, and now.
		s.syncAddTo(ctx, settingSyncPartners, asker)
		s.kickProjectSync()
		_ = writeJSON(w, http.StatusOK, struct{}{})
	case r.URL.Path == "/sync/pull" && r.Method == http.MethodPost:
		var req syncPullRequest
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := readJSON(r, &req); err != nil {
			writeLANError(w, http.StatusBadRequest, err.Error())
			return
		}
		sp, err := s.store.SyncProjectByID(ctx, req.SyncID)
		if err != nil || !sp.Enabled {
			writeLANError(w, http.StatusNotFound, "this computer doesn't sync that project")
			return
		}
		// Only the key the session is bound to gets secrets.
		sealTo := req.X != "" && connect.Thumbprint(req.X, req.Y) == phone.ConnectKey
		recs, more, err := s.store.SyncRecordsAfter(ctx, sp.SyncID, req.Have, syncPageRecords, syncPageBytes)
		if err != nil {
			writeLANError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out := syncPullReply{Records: make([]syncWireRecord, 0, len(recs)), More: more}
		for _, rec := range recs {
			wr := syncWireRecord{Owner: rec.Owner, Kind: rec.Kind, Key: rec.Key, Seq: rec.Seq, Deleted: rec.Deleted, Hash: rec.Hash, Body: rec.Body}
			if rec.Kind == syncKindSecrets && !rec.Deleted {
				if !sealTo {
					// Without secrets the computer would hold a record it
					// can't act on: it stops here, and asks with its key.
					out.More = true
					break
				}
				if wr.Sealed, err = s.sealSecrets(ctx, sp.Project, rec.Body, req.X, req.Y); err != nil {
					writeLANError(w, http.StatusInternalServerError, err.Error())
					return
				}
			}
			out.Records = append(out.Records, wr)
		}
		s.logf("sync: %s pulled %d records of %s", asker, len(out.Records), sp.Project)
		_ = writeJSON(w, http.StatusOK, out)
	default:
		writeLANError(w, http.StatusNotFound, "no such sync request")
	}
}

// sealSecrets seals the values of the secrets a record names, as this
// computer has them, to x, y. Only the project's own: one another project
// shares with it, or a global one, is that project's or this computer's.
func (s *Server) sealSecrets(ctx context.Context, project string, body []byte, x, y string) (string, error) {
	var names syncSecrets
	if err := json.Unmarshal(body, &names); err != nil {
		return "", err
	}
	values := map[string]string{}
	for _, n := range names.Names {
		v, err := s.secrets().Own(ctx, project, "", n)
		if err != nil {
			continue
		}
		values[n] = v
	}
	plain, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	return connect.SealTo(x, y, plain)
}

// ---------------------------------------------------------------- the loop

// startProjectSync runs computer sync for as long as ctx.
func (s *Server) startProjectSync(ctx context.Context) {
	s.projectSync.init()
	go func() {
		t := time.NewTicker(syncEvery)
		defer t.Stop()
		for {
			s.syncRound(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-s.projectSync.kick:
			}
		}
	}()
}

// kickProjectSync starts a round now rather than at the next tick.
func (s *Server) kickProjectSync() {
	s.projectSync.init()
	select {
	case s.projectSync.kick <- struct{}{}:
	default:
	}
}

// syncRound is one round of computer sync: this computer's records written,
// then every computer seen lately asked.
func (s *Server) syncRound(ctx context.Context) {
	s.projectSync.init()
	s.projectSync.round.Lock()
	defer s.projectSync.round.Unlock()
	self := s.syncSelf(ctx)
	if self == "" {
		return
	}
	list, err := s.store.SyncProjects(ctx)
	if err != nil {
		s.logf("sync: %v", err)
		return
	}
	syncing := false
	s.projectSync.mu.Lock()
	s.projectSync.wrote = false
	s.projectSync.mu.Unlock()
	for _, sp := range list {
		if !sp.Enabled {
			continue
		}
		syncing = true
		if err := s.syncPublish(ctx, sp, self); err != nil {
			s.logf("sync: writing %s's records: %v", sp.Project, err)
		}
	}
	partners := s.syncList(ctx, settingSyncPartners)
	if !syncing && len(partners) == 0 {
		return
	}
	peers, err := s.syncComputers(ctx)
	if err != nil {
		s.logf("sync: listing this account's computers: %v", err)
		return
	}
	for _, p := range peers {
		if err := ctx.Err(); err != nil {
			return
		}
		if !syncing && !slices.Contains(partners, p.ID) {
			continue
		}
		s.syncWith(ctx, self, p, syncing)
	}
}

// syncList and syncAddTo keep a JSON list of strings in a setting.
func (s *Server) syncList(ctx context.Context, setting string) []string {
	raw, _ := s.store.Setting(ctx, setting)
	var out []string
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (s *Server) syncAddTo(ctx context.Context, setting, v string) {
	list := s.syncList(ctx, setting)
	if slices.Contains(list, v) {
		return
	}
	b, _ := json.Marshal(append(list, v))
	_ = s.store.SetSetting(ctx, setting, string(b))
}

// syncUndecline takes a project back: turned on here again.
func (s *Server) syncUndecline(ctx context.Context, id string) {
	list := s.syncList(ctx, settingSyncDeclined)
	if i := slices.Index(list, id); i >= 0 {
		b, _ := json.Marshal(slices.Delete(list, i, i+1))
		_ = s.store.SetSetting(ctx, settingSyncDeclined, string(b))
	}
}

// syncDecline is a synced project removed here: it isn't taken on again.
func (s *Server) syncDecline(ctx context.Context, project string) {
	if sp, err := s.store.SyncProjectOf(ctx, project); err == nil {
		s.syncAddTo(ctx, settingSyncDeclined, sp.SyncID)
		_ = s.store.RemoveSyncProject(ctx, project)
	}
}

// syncComputers are the account's other computers seen lately.
func (s *Server) syncComputers(ctx context.Context) ([]connect.Peer, error) {
	st := &s.projectSync
	st.mu.Lock()
	cached, at := st.peers, st.peersAt
	st.mu.Unlock()
	if at.IsZero() || time.Since(at) > syncPeersFor {
		c, linked, err := s.connectInfo(ctx)
		if !linked || err != nil {
			return nil, err
		}
		if cached, err = s.connectClient(c).Peers(ctx); err != nil {
			return nil, err
		}
		st.mu.Lock()
		st.peers, st.peersAt = cached, time.Now()
		st.mu.Unlock()
	}
	var out []connect.Peer
	for _, p := range cached {
		if p.LastSeenAt == 0 || time.Since(time.Unix(p.LastSeenAt, 0)) < syncSeenWithin {
			out = append(out, p)
		}
	}
	return out, nil
}

// syncListedFor is a project another computer syncs from the same repository
// as project here, from what the computers answered last.
func (s *Server) syncListedFor(ctx context.Context, project string) (syncListed, bool) {
	repo, err := s.projectRepo(ctx, project)
	if err != nil {
		return syncListed{}, false
	}
	peers, err := s.syncComputers(ctx)
	if err != nil {
		return syncListed{}, false
	}
	for _, p := range peers {
		conn, err := s.syncConn(ctx, p.ID)
		if err != nil {
			continue
		}
		listed, err := conn.projects(ctx)
		if err != nil {
			continue
		}
		for _, l := range listed.Projects {
			if sameRepo(l.Repo, repo) {
				return l, true
			}
		}
	}
	return syncListed{}, false
}

// syncConnTo is a session with another computer, as sync uses it.
type syncConnTo struct {
	s      *Server
	id     string
	origin string
	token  string
	client *http.Client
}

func (s *Server) syncConn(ctx context.Context, id string) (*syncConnTo, error) {
	open, err := s.openConnectPeer(ctx, id)
	if err != nil {
		return nil, err
	}
	if open.ApprovalCode != "" {
		return nil, &connect.ErrApproval{Code: open.ApprovalCode}
	}
	hc := s.projectSync.http
	if hc == nil {
		hc = s.connect.http
	}
	if hc == nil {
		hc = &http.Client{Timeout: 2 * time.Minute}
	}
	return &syncConnTo{s: s, id: id, origin: open.URL, token: open.Token, client: hc}, nil
}

var errResession = errors.New("that computer asks for a new session")

func (c *syncConnTo) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("can't be reached: is it on, with AgentBox running? (%w)", err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, syncMaxBody))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Code == "resession" || res.StatusCode == http.StatusUnauthorized {
			return errResession
		}
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(data))
		}
		if res.StatusCode == http.StatusNotFound && path == "/sync/projects" {
			return errors.New("its AgentBox is too old to sync: update it")
		}
		return fmt.Errorf("answered %d: %s", res.StatusCode, headWords(e.Error, 40))
	}
	return json.Unmarshal(data, out)
}

func (c *syncConnTo) projects(ctx context.Context) (syncProjectsReply, error) {
	var out syncProjectsReply
	err := c.do(ctx, http.MethodGet, "/sync/projects", nil, &out)
	return out, err
}

// syncWith syncs every project this computer and p both sync, taking on
// those p syncs that this one hasn't heard of.
func (s *Server) syncWith(ctx context.Context, self string, p connect.Peer, syncing bool) {
	conn, err := s.syncConn(ctx, p.ID)
	var listed syncProjectsReply
	if err == nil {
		listed, err = conn.projects(ctx)
	}
	if err == nil && syncing {
		st := &s.projectSync
		st.mu.Lock()
		due := st.wrote || time.Since(st.nudged[p.ID]) > syncNudgeEvery
		st.mu.Unlock()
		if due {
			var ok struct{}
			if err := conn.do(ctx, http.MethodPost, "/sync/nudge", struct{}{}, &ok); err == nil {
				st.mu.Lock()
				st.nudged[p.ID] = time.Now()
				st.mu.Unlock()
			}
		}
	}
	// Its answers say it is on; an error may be its own refusal, or nobody
	// there, which is asked for when its agents are listed (reach.go).
	if err == nil {
		s.noteReach(syncConnectPrefix+p.ID, true)
	}
	if errors.Is(err, errResession) {
		// Its session predates sync, or it ended it: forget it, and the
		// next round opens another.
		peers := s.connectPeers(ctx)
		if peers[p.ID].Token == conn.token { // not one opened since
			delete(peers, p.ID)
			_ = s.saveConnectPeers(ctx, peers)
		}
	}
	if err != nil {
		s.syncNoteAll(ctx, p, err)
		return
	}
	for _, l := range listed.Projects {
		sp, err := s.syncAdopt(ctx, l, p)
		if err != nil {
			s.logf("sync: taking on %s from %s: %v", l.Name, p.Name, err)
			continue
		}
		if !sp.Enabled {
			continue
		}
		err = s.syncPullFrom(ctx, self, sp, conn)
		peer := state.SyncPeer{SyncID: sp.SyncID, MachineID: p.ID, Name: p.Name, LastTry: time.Now()}
		var approval *connect.ErrApproval
		switch {
		case errors.As(err, &approval):
			peer.Approval, peer.Error = approval.Code, "waiting for this computer to be approved there"
		case err != nil:
			peer.Error = err.Error()
		default:
			peer.LastSynced = peer.LastTry
		}
		_ = s.store.SaveSyncPeer(ctx, peer)
	}
}

// syncNoteAll records an error reaching p for every project this computer
// syncs: each one's computers list shows it.
func (s *Server) syncNoteAll(ctx context.Context, p connect.Peer, err error) {
	list, _ := s.store.SyncProjects(ctx)
	peer := state.SyncPeer{MachineID: p.ID, Name: p.Name, LastTry: time.Now(), Error: err.Error()}
	var approval *connect.ErrApproval
	if errors.As(err, &approval) {
		peer.Approval, peer.Error = approval.Code, "waiting for this computer to be approved there"
	}
	for _, sp := range list {
		if sp.Enabled {
			peer.SyncID = sp.SyncID
			_ = s.store.SaveSyncPeer(ctx, peer)
		}
	}
}

// syncAdopt is the project here that l is: synced already, or a project of
// the same repository, or one cloned for it.
func (s *Server) syncAdopt(ctx context.Context, l syncListed, from connect.Peer) (state.SyncProject, error) {
	if sp, err := s.store.SyncProjectByID(ctx, l.SyncID); err == nil || !errors.Is(err, state.ErrNotFound) {
		if err == nil && l.Owner == sp.Owner && sp.Owner == from.ID && from.Name != "" && sp.OwnerName != from.Name {
			sp.OwnerName = from.Name
			_ = s.store.SaveSyncProject(ctx, sp)
		}
		return sp, err
	}
	if slices.Contains(s.syncList(ctx, settingSyncDeclined), l.SyncID) {
		return state.SyncProject{SyncID: l.SyncID}, nil // removed here: not taken on again
	}
	p, cloned, err := s.peerProjectFor(ctx, l.Repo, true)
	if err != nil {
		return state.SyncProject{}, err
	}
	if have, err := s.store.SyncProjectOf(ctx, p.Name); err == nil {
		// Both turned sync on for the same repository before hearing of
		// each other: the one turned on first stands, on both sides.
		if have.CreatedAt.Before(l.CreatedAt) || (have.CreatedAt.Equal(l.CreatedAt) && have.SyncID < l.SyncID) {
			return state.SyncProject{SyncID: l.SyncID}, nil // nothing to pull: it switches to ours
		}
		if err := s.store.RemoveSyncProject(ctx, p.Name); err != nil {
			return state.SyncProject{}, err
		}
	}
	// The owner by the name the account knows it by, when it is the
	// computer asked; otherwise as that one names it.
	ownerName := l.OwnerName
	if l.Owner == from.ID && from.Name != "" {
		ownerName = from.Name
	}
	sp := state.SyncProject{Project: p.Name, SyncID: l.SyncID, Owner: l.Owner, OwnerName: ownerName, Enabled: true, CreatedAt: l.CreatedAt}
	if err := s.store.SaveSyncProject(ctx, sp); err != nil {
		return state.SyncProject{}, err
	}
	how := "its project of the same repository"
	if cloned {
		how = "a clone of " + l.Repo
	}
	s.logf("sync: %s syncs %s with this computer, as %s", from.Name, l.Name, how)
	s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name})
	return sp, nil
}

// syncPull takes what conn's computer has of sp past what this one has, page
// by page, and applies it.
func (s *Server) syncPullFrom(ctx context.Context, self string, sp state.SyncProject, conn *syncConnTo) error {
	key, err := s.connectClientKey(ctx)
	if err != nil {
		return err
	}
	x, y := connect.ClientPublic(key)
	for {
		have, err := s.store.SyncVector(ctx, sp.SyncID)
		if err != nil {
			return err
		}
		var reply syncPullReply
		if err := conn.do(ctx, http.MethodPost, "/sync/pull", syncPullRequest{SyncID: sp.SyncID, Have: have, X: x, Y: y}, &reply); err != nil {
			return err
		}
		recs := make([]state.SyncRecord, 0, len(reply.Records))
		var sealed []syncWireRecord
		for _, r := range reply.Records {
			if r.Owner == self || r.Seq <= have[r.Owner] {
				continue
			}
			recs = append(recs, state.SyncRecord{SyncID: sp.SyncID, Owner: r.Owner, Kind: r.Kind, Key: r.Key, Seq: r.Seq,
				Deleted: r.Deleted, Hash: r.Hash, Body: r.Body})
			if r.Sealed != "" {
				sealed = append(sealed, r)
			}
		}
		if len(recs) == 0 {
			return nil
		}
		// A tombstone has no body: what it removes is named by the version
		// held until now.
		prev := map[string][]byte{}
		for _, r := range recs {
			if r.Deleted {
				if h, err := s.store.SyncRecord(ctx, sp.SyncID, r.Owner, r.Kind, r.Key); err == nil {
					prev[r.Owner+"\x00"+r.Kind+"\x00"+r.Key] = h.Body
				}
			}
		}
		if err := s.store.PutSyncRecords(ctx, recs); err != nil {
			return err
		}
		names := map[string]string{conn.id: ""}
		for _, p := range s.cachedPeers() {
			names[p.ID] = p.Name
		}
		for _, r := range recs {
			if err := s.syncApply(ctx, sp, r, prev[r.Owner+"\x00"+r.Kind+"\x00"+r.Key], names); err != nil {
				s.logf("sync: applying %s %s of %s: %v", r.Kind, r.Key, sp.Project, err)
			}
		}
		for _, r := range sealed {
			if r.Owner != sp.Owner {
				continue
			}
			if err := s.syncApplySecrets(ctx, sp, r, key); err != nil {
				s.logf("sync: %s's secrets: %v", sp.Project, err)
			}
		}
		s.reconcileSyncedAgents(ctx, sp.Project)
		s.events.publish(api.EventProject, api.ProjectChange{Name: sp.Project})
		if !reply.More {
			return nil
		}
	}
}

func (s *Server) cachedPeers() []connect.Peer {
	s.projectSync.mu.Lock()
	defer s.projectSync.mu.Unlock()
	return slices.Clone(s.projectSync.peers)
}

// syncApply makes a record pulled from another computer take effect here.
// Kinds this AgentBox doesn't know are only kept.
func (s *Server) syncApply(ctx context.Context, sp state.SyncProject, r state.SyncRecord, prev []byte, names map[string]string) error {
	ownerOnly := r.Kind == syncKindNotes || r.Kind == syncKindSecrets || r.Kind == syncKindRowPrefix+"projects"
	if ownerOnly && r.Owner != sp.Owner {
		return nil // only the project's owner writes these
	}
	in := s.transferInstance()
	switch {
	case strings.HasPrefix(r.Kind, syncKindRowPrefix):
		table := strings.TrimPrefix(r.Kind, syncKindRowPrefix)
		if r.Deleted {
			return in.DeleteSyncRow(ctx, sp.Project, table, r.Key)
		}
		var row transfer.SyncRow
		if err := json.Unmarshal(r.Body, &row); err != nil {
			return err
		}
		row.Table = table
		return in.ApplySyncRow(ctx, sp.Project, row)
	case r.Kind == syncKindNotes:
		text := ""
		if !r.Deleted {
			text = string(r.Body)
		}
		return notes.Write(s.cfg.Paths.ProjectNotes(sp.Project), text)
	case r.Kind == syncKindAgent:
		machine := syncConnectPrefix + r.Owner
		var a syncAgent
		body := r.Body
		if r.Deleted {
			body = prev
		}
		if len(body) == 0 {
			return nil
		}
		if err := json.Unmarshal(body, &a); err != nil {
			return err
		}
		defer s.events.publish(api.EventRemoteAgents, api.RemoteAgentsChange{Project: sp.Project})
		if r.Deleted || a.HandedTo != "" || s.agentSuperseded(ctx, sp, a.ID, r.Owner) {
			// Gone, or carried on by another computer (continuehere.go).
			if err := s.store.ReviveRemoteAgent(ctx, sp.Project, machine, a.Name); err != nil {
				return err
			}
			return s.store.RemoveRemoteAgent(ctx, sp.Project, machine, a.Name)
		}
		switch removed, err := s.store.RemovedRemoteAgent(ctx, sp.Project, machine, a.Name); {
		case errors.Is(err, state.ErrNotFound):
		case err != nil:
			return err
		case !hasNews(removed, a):
			return nil // removed here, and nothing new since (remoteforget.go)
		default:
			if err := s.store.ReviveRemoteAgent(ctx, sp.Project, machine, a.Name); err != nil {
				return err
			}
		}
		return s.store.SaveRemoteAgent(ctx, state.RemoteAgent{Project: sp.Project, MachineID: machine, MachineName: names[r.Owner],
			Agent: a.Name, Title: a.Title, Branch: a.Branch, Status: a.Activity, UpdatedAt: time.Now()})
	}
	return nil
}

// syncApplySecrets opens a secrets record's sealed values with this
// computer's key and makes the project's secrets here what its owner has.
func (s *Server) syncApplySecrets(ctx context.Context, sp state.SyncProject, r syncWireRecord, key *ecdsa.PrivateKey) error {
	plain, err := connect.Open(key, r.Sealed)
	if err != nil {
		return fmt.Errorf("opening them: %w", err)
	}
	var values map[string]string
	if err := json.Unmarshal(plain, &values); err != nil {
		return err
	}
	var names syncSecrets
	if err := json.Unmarshal(r.Body, &names); err != nil {
		return err
	}
	have, err := s.secrets().List(ctx, sp.Project, "")
	if err != nil {
		return err
	}
	// Read before any goes: a removed secret takes its shares with it.
	peers, err := s.sharedWith(ctx, sp.Project, "")
	if err != nil {
		return err
	}
	changed := false
	for _, h := range have {
		if !slices.Contains(names.Names, h.Name) {
			if err := s.secrets().Remove(ctx, sp.Project, "", h.Name); err != nil {
				return err
			}
			changed = true
		}
	}
	for name, v := range values {
		if cur, err := s.secrets().Own(ctx, sp.Project, "", name); err == nil && cur == v {
			continue
		}
		if _, err := s.secrets().Set(ctx, sp.Project, "", name, v); err != nil {
			return err
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return s.deliverTo(ctx, append([]string{sp.Project}, peers...))
}

// ---------------------------------------------------------------- publishing

// ownRecord is one of this computer's records as it is now: its fingerprint,
// and how to build its body when that changed.
type ownRecord struct {
	fp    string
	build func() ([]byte, error)
	// every, when set, is how often the record is written again when only
	// the part of its fingerprint after the last "|" changed.
	every time.Duration
}

// syncPublish writes a new version of each of this computer's records of sp
// that changed since the last round, and a tombstone for each one gone.
func (s *Server) syncPublish(ctx context.Context, sp state.SyncProject, self string) error {
	want, err := s.ownRecords(ctx, sp, self)
	if err != nil {
		return err
	}
	held, err := s.store.SyncRecordsOf(ctx, sp.SyncID, self)
	if err != nil {
		return err
	}
	have := map[string]state.SyncRecord{}
	for _, h := range held {
		have[h.Kind+"\x00"+h.Key] = h
	}
	seq, err := s.store.NextSyncSeq(ctx, sp.SyncID, self)
	if err != nil {
		return err
	}
	var out []state.SyncRecord
	ids := make([]string, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		w := want[id]
		h, ok := have[id]
		if ok && !h.Deleted && h.FP == w.fp {
			continue
		}
		if ok && !h.Deleted && w.every > 0 && time.Since(h.UpdatedAt) < w.every && fpHead(h.FP) == fpHead(w.fp) {
			continue // only its chat moved, and it was written lately
		}
		body, err := w.build()
		if errors.Is(err, errSyncKeep) {
			continue
		}
		if err != nil {
			s.logf("sync: %s: %v", id, err)
			continue
		}
		sum := sha256.Sum256(body)
		hash := hex.EncodeToString(sum[:])
		kind, key, _ := strings.Cut(id, "\x00")
		rec := state.SyncRecord{SyncID: sp.SyncID, Owner: self, Kind: kind, Key: key, FP: w.fp, Hash: hash, Body: body}
		if ok && !h.Deleted && h.Hash == hash {
			rec.Seq = h.Seq // the same body: only the fingerprint moves
		} else {
			rec.Seq, seq = seq, seq+1
		}
		out = append(out, rec)
	}
	for id, h := range have {
		if _, ok := want[id]; ok || h.Deleted || !s.syncOwnsKind(h.Kind) {
			continue
		}
		out = append(out, state.SyncRecord{SyncID: sp.SyncID, Owner: self, Kind: h.Kind, Key: h.Key, Seq: seq, Deleted: true})
		seq++
	}
	if len(out) > 0 {
		s.projectSync.mu.Lock()
		s.projectSync.wrote = true
		s.projectSync.mu.Unlock()
	}
	return s.store.PutSyncRecords(ctx, out)
}

// fpHead is a fingerprint without its last "|" part.
func fpHead(fp string) string {
	if i := strings.LastIndex(fp, "|"); i >= 0 {
		return fp[:i]
	}
	return ""
}

// syncOwnsKind says this computer makes records of kind itself, so one it no
// longer makes is gone. Records of other kinds it wrote are another part's
// (agent-1073's continuation records), left alone.
func (s *Server) syncOwnsKind(kind string) bool {
	switch kind {
	case syncKindNotes, syncKindSecrets, syncKindLead, syncKindAgent, syncKindSession:
		return true
	}
	return strings.HasPrefix(kind, syncKindRowPrefix)
}

// errSyncKeep is a record whose body can't be made now (an agent's session
// while its machine is stopped): the version held stays.
var errSyncKeep = errors.New("keep the version held")

// ownRecords are this computer's records of sp as they stand, by kind and key.
func (s *Server) ownRecords(ctx context.Context, sp state.SyncProject, self string) (map[string]ownRecord, error) {
	out := map[string]ownRecord{}
	add := func(kind, key, fp string, build func() ([]byte, error)) {
		out[kind+"\x00"+key] = ownRecord{fp: fp, build: build}
	}
	throttle := func(kind, key string, every time.Duration) {
		r := out[kind+"\x00"+key]
		r.every = every
		out[kind+"\x00"+key] = r
	}
	project := sp.Project
	in := s.transferInstance()
	// Rows: the project's own only on its owner; memories this computer
	// wrote, those not copied from another.
	for _, table := range transfer.SyncTables {
		if table == "projects" && sp.Owner != self {
			continue
		}
		kind := syncKindRowPrefix + table
		copies := map[string]bool{}
		if recs, err := s.store.SyncRecordsOfKind(ctx, sp.SyncID, kind); err == nil {
			for _, r := range recs {
				if r.Owner != self {
					copies[r.Key] = true
				}
			}
		}
		rows, err := in.SyncRows(ctx, project, table)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if copies[row.Key] {
				continue
			}
			b, err := json.Marshal(row)
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(b)
			add(kind, row.Key, hex.EncodeToString(sum[:]), func() ([]byte, error) { return b, nil })
		}
	}
	if sp.Owner == self {
		text, err := notes.Read(s.cfg.Paths.ProjectNotes(project))
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(text))
		add(syncKindNotes, "", hex.EncodeToString(sum[:]), func() ([]byte, error) { return []byte(text), nil })

		list, err := s.secrets().List(ctx, project, "")
		if err != nil {
			return nil, err
		}
		var names []string
		fp := sha256.New()
		for _, sec := range list {
			names = append(names, sec.Name)
			_, _ = fmt.Fprintf(fp, "%s=%d\n", sec.Name, sec.UpdatedAt.UnixNano())
		}
		sort.Strings(names)
		b, _ := json.Marshal(syncSecrets{Names: names})
		add(syncKindSecrets, "", hex.EncodeToString(fp.Sum(nil)), func() ([]byte, error) { return b, nil })
	}
	agents, err := s.store.Agents(ctx, project)
	if err != nil {
		return nil, err
	}
	says := map[string]state.SyncAgent{}
	if list, err := s.store.SyncAgents(ctx, sp.SyncID); err == nil {
		for _, say := range list {
			says[say.AgentID] = say
		}
	}
	// Agents handed over to another computer keep their record, saying so,
	// so every computer knows this copy is done and where its work went.
	for id, say := range says {
		if say.HandedTo == "" {
			continue
		}
		rec, err := s.store.SyncRecord(ctx, sp.SyncID, self, syncKindAgent, id)
		if err != nil || rec.Deleted {
			continue
		}
		var sa syncAgent
		if json.Unmarshal(rec.Body, &sa) != nil {
			continue
		}
		sa.Status, sa.Activity, sa.HandedTo, sa.LeftRef = "handed-over", "moved", say.HandedTo, say.LeftRef
		b, err := json.Marshal(sa)
		if err != nil {
			continue
		}
		add(syncKindAgent, id, "handed\x00"+say.HandedTo+"\x00"+say.LeftRef, func() ([]byte, error) { return b, nil })
	}
	s.syncPushWIP(ctx, agents)
	for _, a := range agents {
		chatFP, err := s.store.ChatFingerprint(ctx, project, a.Name)
		if err != nil {
			return nil, err
		}
		if a.IsLead() {
			add(syncKindLead, a.Name, "|"+chatFP, func() ([]byte, error) {
				items, err := s.syncItems(ctx, project, a.Name)
				if err != nil {
					return nil, err
				}
				l := syncLead{Name: a.Name, Chat: items}
				if ls, err := s.store.LeadSession(ctx, project, cmp.Or(api.SessionOfRef(project+"/"+a.Name), "main")); err == nil {
					l.Topic = ls.Topic
				}
				return json.Marshal(l)
			})
			throttle(syncKindLead, a.Name, syncChatEvery)
			continue
		}
		if a.Status == state.AgentDestroying || a.ID == "" {
			continue
		}
		if says[a.ID].HandedTo != "" {
			continue // handed over, its retirement here not done yet
		}
		say := says[a.ID]
		sa := syncAgent{ID: a.ID, Name: a.Name, Title: a.Title, AI: a.AI, Branch: a.Branch, BaseRef: a.BaseRef, BaseCommit: a.BaseCommit,
			Status: a.Status, Activity: s.syncActivity(ctx, a), Computer: self, WIP: s.syncWIPOf(a.ID), CreatedAt: a.CreatedAt,
			Interface: a.Interface, Autonomous: a.Autonomous, FinishNotice: a.FinishNotice, NoFiles: a.NoFiles,
			ContinuedFrom: say.ContinuedFrom, ContinuedAt: say.Generation, Took: say.Took}
		fp := strings.Join([]string{chatFP, sa.Title, sa.Branch, sa.Status, sa.Activity, sa.WIP, sa.ContinuedFrom, sa.Took}, "\x00")
		add(syncKindAgent, a.ID, fp, func() ([]byte, error) {
			items, err := s.syncItems(ctx, project, a.Name)
			if err != nil {
				return nil, err
			}
			sa.Chat = items
			return json.Marshal(sa)
		})
		throttle(syncKindAgent, a.ID, syncChatEvery)
		add(syncKindSession, a.ID, "|"+chatFP, func() ([]byte, error) {
			packed, err := s.manager(io.Discard).PackSession(ctx, a)
			if err != nil {
				return nil, errSyncKeep
			}
			return json.Marshal(packed)
		})
		throttle(syncKindSession, a.ID, syncWIPEvery)
	}
	return out, nil
}

func (s *Server) syncItems(ctx context.Context, project, name string) ([]syncItem, error) {
	items, err := s.store.ChatItems(ctx, project, name)
	if err != nil {
		return nil, err
	}
	out := make([]syncItem, 0, len(items))
	for _, it := range items {
		if !state.HeldChatItem(it) {
			out = append(out, syncItem{ID: it.ID, Position: it.Position, Data: json.RawMessage(it.Data)})
		}
	}
	return out, nil
}

// syncActivity is what another computer's sidebar shows of a
// (api.RemoteAgent.Status).
func (s *Server) syncActivity(ctx context.Context, a state.Agent) string {
	switch a.Status {
	case state.AgentCreating, state.AgentQueued:
		return "creating"
	}
	if s.chat.State(a.Ref()) == "running" {
		return "working"
	}
	switch s.outcomeOf(ctx, a.Project, a.Ref()).kind {
	case api.AgentOutcomeAsking:
		return "asking"
	case api.AgentOutcomeFailed:
		return "failed"
	case "", api.AgentOutcomeResuming, api.AgentOutcomeLimited:
		return "working"
	}
	return "done"
}

func (s *Server) syncWIPOf(id string) string {
	s.projectSync.mu.Lock()
	defer s.projectSync.mu.Unlock()
	return s.projectSync.wip[id]
}

// syncPushWIP pushes the work in progress of each of agents whose last push
// is syncWIPEvery old.
func (s *Server) syncPushWIP(ctx context.Context, agents []state.Agent) {
	st := &s.projectSync
	m := s.manager(io.Discard)
	for _, a := range agents {
		if a.IsLead() || a.Status != state.AgentReady || a.ID == "" {
			continue
		}
		st.mu.Lock()
		last, at := st.wip[a.ID], st.wipAt[a.ID]
		st.mu.Unlock()
		if time.Since(at) < syncWIPEvery {
			continue
		}
		wip, err := m.PushWIP(ctx, a, last)
		st.mu.Lock()
		st.wipAt[a.ID] = time.Now()
		if err == nil {
			st.wip[a.ID] = wip
		}
		st.mu.Unlock()
		switch {
		case errors.Is(err, agent.ErrNoWIP):
		case err != nil:
			s.logf("sync: %v", err)
		case wip != last:
			s.logf("sync: pushed %s's work in progress (%s)", a.Ref(), shortSHA(wip))
		}
	}
}
