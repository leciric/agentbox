package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/naming"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

// The hubs on the AgentBox Connect account this machine is signed in to
// (internal/connect/hubs.go, hub/internal/hub/accounts.go). Their pools are
// this machine's by themselves: a hub added from another computer, or before
// this one signed in, appears here within minutes, with a pool token of this
// machine's own that nobody pasted.
//
//   - They are kept in the pools' file like those connected by hand, marked with
//     the hub (pool.Config.Account), so an agent is placed and reached the same
//     way. syncAccountHubs keeps the marked ones in step with the account; it
//     never touches the others. A pool connected by hand already isn't added
//     again.
//   - The pool token comes from the hub itself, at the address the account has
//     it at. That address is kept with the token: a service that later says
//     another isn't followed, as the token is only ever sent where it was made.
//   - An encrypted pool comes without its connect key, which goes through
//     neither the service nor the hub: it needs it on each computer
//     (setPoolKey), and takes no agent until then.
//   - Nothing is dropped because something didn't answer: only the service's
//     list without a hub, or a hub's without a pool, says it is gone. One with
//     agents on it stays for them, and takes no more (pool.Config.Gone).

const (
	// accountHubsEvery is how often the account's hubs are read; showing the
	// places or the hubs reads them again when the last time is older than
	// accountHubsFresh.
	accountHubsEvery = 10 * time.Minute
	accountHubsFresh = 30 * time.Second
	// accountHubPoll is how often the account is asked whether the hub being
	// added was allowed.
	accountHubPoll = 3 * time.Second
)

// accountHub is what this machine keeps of a hub on the account
// (state.SettingAccountHubs), by the hub's ID there.
type accountHub struct {
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
}

// accountHubsKept is all of it. Names are what each hub's pools were called
// here, by poolSource, so that one that comes back is called the same.
type accountHubsKept struct {
	Hubs  map[string]accountHub `json:"hubs"`
	Names map[string]string     `json:"names,omitempty"`
}

type accountHubs struct {
	// syncing is held by the sync under way.
	syncing sync.Mutex
	kick    chan struct{}

	mu     sync.Mutex
	hubs   []api.ConnectHub
	err    string
	old    bool // the service has no hubs on accounts
	asked  time.Time
	adding *api.ConnectHubAdding
	cancel context.CancelFunc
}

func (a *accountHubs) kicks() chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.kick == nil {
		a.kick = make(chan struct{}, 1)
	}
	return a.kick
}

// kickAccountHubs has the account's hubs read again soon.
func (s *Server) kickAccountHubs() {
	select {
	case s.accountHubs.kicks() <- struct{}{}:
	default:
	}
}

// askAccountHubs is kickAccountHubs for something that shows them, when they
// weren't read just now.
func (s *Server) askAccountHubs() {
	s.accountHubs.mu.Lock()
	stale := time.Since(s.accountHubs.asked) > accountHubsFresh
	s.accountHubs.mu.Unlock()
	if stale {
		s.kickAccountHubs()
	}
}

func (s *Server) watchAccountHubs(ctx context.Context) {
	if s.onServer() {
		return // it has its one pool, and nothing else
	}
	kicks := s.accountHubs.kicks()
	for {
		if err := s.syncAccountHubs(ctx); err != nil && ctx.Err() == nil {
			s.logf("connect: the hubs on the account: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-kicks:
		case <-time.After(accountHubsEvery):
		}
	}
}

// accountHubList are the account's hubs as last read.
func (s *Server) accountHubList() []api.ConnectHub {
	s.accountHubs.mu.Lock()
	defer s.accountHubs.mu.Unlock()
	return slices.Clone(s.accountHubs.hubs)
}

func (s *Server) keptAccountHubs(ctx context.Context) (accountHubsKept, error) {
	out := accountHubsKept{}
	raw, err := s.secrets().Setting(ctx, state.SettingAccountHubs)
	if err != nil {
		return out, fmt.Errorf("this computer's pool tokens of the account's hubs can't be read: %w", err)
	}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if out.Hubs == nil {
		out.Hubs = map[string]accountHub{}
	}
	if out.Names == nil {
		out.Names = map[string]string{}
	}
	return out, nil
}

func (s *Server) keepAccountHubs(ctx context.Context, k accountHubsKept) error {
	b, err := json.Marshal(k)
	if err != nil {
		return err
	}
	if had, err := s.secrets().Setting(ctx, state.SettingAccountHubs); err == nil && (had == string(b) || had == "" && len(k.Hubs)+len(k.Names) == 0) {
		return nil
	}
	return s.secrets().SetSetting(ctx, state.SettingAccountHubs, string(b))
}

// useAccountPools has the profiles allow the pools the account brought, as the
// pools' file has them.
func (s *Server) useAccountPools() {
	pools, err := pool.Load(s.poolsPath())
	if err != nil {
		return
	}
	var names []string
	for _, p := range pools {
		if p.Account != "" && !p.Gone {
			names = append(names, p.Name)
		}
	}
	s.store.SetAccountPools(names)
}

// reachedHub is a hub on the account, as this machine finds it.
type reachedHub struct {
	hub   connect.Hub
	kept  accountHub
	pools []hubapi.PoolInfo // what it serves; nil when it didn't say
	err   error
}

// syncAccountHubs reads the account's hubs, gets this machine a pool token of
// each it has none of, and brings the pools' file in step.
func (s *Server) syncAccountHubs(ctx context.Context) error {
	a := &s.accountHubs
	a.syncing.Lock()
	defer a.syncing.Unlock()
	c, linked, err := s.connectInfo(ctx)
	if err != nil {
		return err
	}
	if !linked || c.transport == hubapi.ConnectTransportHub {
		a.mu.Lock()
		a.hubs, a.err, a.old, a.asked = nil, "", false, time.Now()
		a.mu.Unlock()
		// Signing out cleared them; this is for one cut short.
		return s.leaveAccountHubs(ctx)
	}
	lctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cl := s.connectClient(c)
	hubs, err := cl.Hubs(lctx)
	if err != nil {
		a.mu.Lock()
		a.asked, a.old, a.err = time.Now(), errors.Is(err, connect.ErrNoHubs), err.Error()
		if a.old {
			a.err = ""
		}
		a.mu.Unlock()
		if errors.Is(err, connect.ErrNoHubs) || errors.Is(err, connect.ErrUnlinked) {
			return nil // the heartbeat sees to the second
		}
		return err
	}
	kept, err := s.keptAccountHubs(ctx)
	if err != nil {
		return err
	}
	reached := make([]reachedHub, len(hubs))
	var wg sync.WaitGroup
	for i, h := range hubs {
		reached[i] = reachedHub{hub: h, kept: kept.Hubs[h.ID]}
		wg.Go(func() { s.reachAccountHub(lctx, cl, &reached[i]) })
	}
	wg.Wait()
	// Signed out meanwhile: what it was signed in to is no longer its.
	if now, linked, err := s.connectInfo(ctx); err != nil || !linked || now.link != c.link {
		return err
	}
	kept.Hubs = map[string]accountHub{}
	for _, r := range reached {
		if r.kept.URL != "" {
			kept.Hubs[r.hub.ID] = r.kept
		}
	}
	return s.applyAccountHubs(ctx, reached, kept)
}

// hubAddress refuses an address of a hub's a pool token shouldn't go to.
func hubAddress(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return fmt.Errorf("AgentBox Connect says that this hub is at %q, which isn't a hub's address", raw)
	}
	if u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "localhost" && !net.ParseIP(u.Hostname()).IsLoopback()) {
		return fmt.Errorf("AgentBox Connect says that this hub is at %s, which isn't https", raw)
	}
	return nil
}

// reachAccountHub asks a hub for its pools, getting this machine a token first
// when it has none, or the hub doesn't know it any more.
func (s *Server) reachAccountHub(ctx context.Context, cl *connect.Client, r *reachedHub) {
	if r.kept.URL != "" && !pool.SameHub(r.kept.URL, r.hub.URL) {
		r.err = fmt.Errorf("AgentBox Connect now says that this hub is at %s, and this computer knows it at %s: if it did move, take it off the account and add it again", r.hub.URL, r.kept.URL)
		return
	}
	if r.err = hubAddress(r.hub.URL); r.err != nil {
		return
	}
	list := func() ([]hubapi.PoolInfo, error) {
		return (&pool.Client{Pool: pool.Config{Name: "account", Hub: strings.TrimRight(r.hub.URL, "/"), Token: r.kept.Token}}).Pools(ctx)
	}
	if r.kept.Token != "" {
		if r.pools, r.err = list(); !pool.Refused(r.err) {
			return
		}
	}
	key, err := s.connectClientKey(ctx)
	if err != nil {
		r.err = err
		return
	}
	token, err := cl.HubToken(ctx, r.hub, key)
	if err != nil {
		r.err = err
		return
	}
	s.logf("connect: this computer has a pool token of its own on %s, a hub on the account", r.hub.URL)
	r.kept = accountHub{URL: r.hub.URL, Token: token}
	r.pools, r.err = list()
}

// poolSource names a hub's pool wherever it is called something else.
func poolSource(hub, hubPool string) string { return hub + " " + hubPool }

var notInPoolName = regexp.MustCompile(`[^a-z0-9]+`)

// accountPoolName is what a hub's pool is called here: the hub's name, and the
// pool's unless it is the hub's default one; the first that is free.
func accountPoolName(h connect.Hub, info hubapi.PoolInfo, taken func(string) bool) string {
	base := strings.Trim(notInPoolName.ReplaceAllString(strings.ToLower(cmp.Or(h.Name, hubHost(h.URL))), "-"), "-")
	if base == "" || base[0] < 'a' {
		base = strings.TrimSuffix("hub-"+base, "-")
	}
	if !info.Default {
		base += "-" + info.Name
	}
	for n := 1; ; n++ {
		end := ""
		if n > 1 {
			end = fmt.Sprintf("-%d", n)
		}
		name := strings.TrimRight(base[:min(len(base), 40-len(end))], "-") + end
		if naming.Validate("pool", name, 40) == nil && !taken(name) {
			return name
		}
		if n > 1000 {
			return "" // which Update refuses
		}
	}
}

// applyAccountHubs brings the pools' file in step with the account's hubs, as
// they were reached.
func (s *Server) applyAccountHubs(ctx context.Context, reached []reachedHub, kept accountHubsKept) error {
	used, named, err := s.poolNamesInUse(ctx)
	if err != nil {
		return err
	}
	var dropped, came []string
	changed := false
	err = pool.Update(s.poolsPath(), func(pools []pool.Config) ([]pool.Config, error) {
		dropped, came = nil, nil // in case it runs again
		before, _ := json.Marshal(pools)
		byHand := func(h connect.Hub, info hubapi.PoolInfo) bool {
			return slices.ContainsFunc(pools, func(p pool.Config) bool {
				return p.Account == "" && pool.SameHub(p.Hub, h.URL) && (p.HubPool == info.Name || p.HubPool == "" && info.Default)
			})
		}
		// still says what a pool the account brought is on: nil once its hub,
		// or the pool on it, is gone.
		still := func(p pool.Config) *reachedHub {
			for i := range reached {
				r := &reached[i]
				if !pool.SameHub(p.Hub, cmp.Or(r.kept.URL, r.hub.URL)) {
					continue
				}
				if r.pools == nil {
					return r // it didn't say, so it is as it was
				}
				for _, info := range r.pools {
					if info.Name == p.HubPool && !(byHand(r.hub, info) && !used[p.Name]) {
						return r
					}
				}
			}
			return nil
		}
		var out []pool.Config
		for _, p := range pools {
			if p.Account == "" {
				out = append(out, p)
				continue
			}
			r := still(p)
			if r == nil {
				if !used[p.Name] {
					dropped = append(dropped, p.Name)
					continue
				}
				p.Gone = true
				out = append(out, p)
				continue
			}
			p.Account, p.Gone = r.hub.ID, false
			if r.kept.Token != "" {
				p.Token = r.kept.Token
			}
			for _, info := range r.pools {
				if info.Name == p.HubPool {
					p.NeedsKey = info.Encrypted
				}
			}
			out = append(out, p)
		}
		pools = out
		for _, r := range reached {
			for _, info := range r.pools {
				if byHand(r.hub, info) || slices.ContainsFunc(pools, func(p pool.Config) bool {
					return p.Account != "" && p.HubPool == info.Name && pool.SameHub(p.Hub, r.hub.URL)
				}) {
					continue
				}
				source := poolSource(r.hub.URL, info.Name)
				inFile := func(name string) bool {
					return slices.ContainsFunc(pools, func(p pool.Config) bool { return p.Name == name })
				}
				name := kept.Names[source]
				if name == "" || inFile(name) {
					// Not one a profile or a project still names: what it chose
					// was another pool, and nobody chose this one.
					name = accountPoolName(r.hub, info, func(name string) bool { return inFile(name) || named[name] })
				}
				kept.Names[source] = name
				pools = append(pools, pool.Config{Name: name, Hub: r.hub.URL, Token: r.kept.Token, HubPool: info.Name, Account: r.hub.ID, NeedsKey: info.Encrypted})
				came = append(came, name)
			}
		}
		after, _ := json.Marshal(pools)
		changed = string(before) != string(after)
		return pools, nil
	})
	if err != nil {
		return err
	}
	if err := s.keepAccountHubs(ctx, kept); err != nil {
		return err
	}
	s.useAccountPools()
	for _, name := range dropped {
		if err := s.store.ForgetPlace(ctx, pool.PoolPrefix+name); err != nil {
			return err
		}
		s.logf("connect: the pool %s went with its hub, or its hub doesn't serve it any more", name)
	}
	for _, name := range came {
		s.logf("connect: the pool %s came with a hub on the account", name)
	}
	pools, err := pool.Load(s.poolsPath())
	if err != nil {
		return err
	}
	list := make([]api.ConnectHub, len(reached))
	for i, r := range reached {
		list[i] = api.ConnectHub{ID: r.hub.ID, Name: r.hub.Name, URL: cmp.Or(r.kept.URL, r.hub.URL), Online: r.err == nil, Pools: []string{}, Added: time.Unix(r.hub.CreatedAt, 0)}
		if r.err != nil {
			list[i].Error = r.err.Error()
		}
		for _, p := range pools {
			if p.Account == r.hub.ID && !p.Gone {
				list[i].Pools = append(list[i].Pools, p.Name)
			}
		}
	}
	a := &s.accountHubs
	a.mu.Lock()
	was, _ := json.Marshal(a.hubs)
	is, _ := json.Marshal(list)
	a.hubs, a.err, a.old, a.asked = list, "", false, time.Now()
	a.mu.Unlock()
	if changed {
		s.forgetPoolInfo()
	}
	if changed || string(was) != string(is) {
		s.publishConnect()
		s.profilesChanged()
	}
	return nil
}

// poolNamesInUse are the pools with agents on them, and those a profile or a
// project names.
func (s *Server) poolNamesInUse(ctx context.Context) (used, named map[string]bool, err error) {
	used, named = map[string]bool{}, map[string]bool{}
	agents, err := s.store.Agents(ctx, "")
	if err != nil {
		return nil, nil, err
	}
	for _, a := range agents {
		if name, ok := strings.CutPrefix(a.Placement, pool.PoolPrefix); ok {
			used[name], named[name] = true, true
		}
	}
	name := func(p state.Places) {
		for _, id := range append(slices.Clone(p.Allowed), p.Default) {
			if name, ok := strings.CutPrefix(id, pool.PoolPrefix); ok {
				named[name] = true
			}
		}
	}
	profiles, err := s.store.AccountProfiles(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, a := range profiles {
		name(a.Places)
	}
	projects, err := s.store.Projects(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range projects {
		name(p.Places)
	}
	return used, named, nil
}

// leaveAccountHubs is a machine with no account's hubs, whose names are kept.
func (s *Server) leaveAccountHubs(ctx context.Context) error {
	kept, _ := s.keptAccountHubs(ctx) // unreadable, they go all the same
	names := kept.Names
	if names == nil {
		names = map[string]string{}
	}
	return s.applyAccountHubs(ctx, nil, accountHubsKept{Hubs: map[string]accountHub{}, Names: names})
}

// forgetAccountHubs is signing out: the hubs end this machine's tokens as the
// service tells them, and here their pools go with them, but for those with
// agents on them.
func (s *Server) forgetAccountHubs(ctx context.Context) {
	a := &s.accountHubs
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
	}
	a.adding, a.cancel = nil, nil
	a.mu.Unlock()
	a.syncing.Lock()
	defer a.syncing.Unlock()
	if err := s.leaveAccountHubs(ctx); err != nil {
		s.logf("connect: forgetting the pools of the account's hubs: %v", err)
	}
}

// ---------------------------------------------------------------- the app's API

func (s *Server) connectHubs(ctx context.Context) (api.ConnectHubs, error) {
	out := api.ConnectHubs{Hubs: s.accountHubList()}
	if out.Hubs == nil {
		out.Hubs = []api.ConnectHub{}
	}
	c, linked, err := s.connectInfo(ctx)
	if err != nil {
		return out, err
	}
	a := &s.accountHubs
	a.mu.Lock()
	defer a.mu.Unlock()
	out.Error = a.err
	if a.adding != nil {
		adding := *a.adding
		out.Adding = &adding
	}
	switch {
	case s.onServer():
		out.Unsupported = s.notOnServer(api.ServerFeaturePlacement, "Choosing where agents run", "").Error()
	case !linked:
		out.Unsupported = "Sign this computer in to AgentBox Connect first (agentbox connect): a hub goes on your account there."
	case c.transport == hubapi.ConnectTransportHub:
		out.Unsupported = fmt.Sprintf("This computer is signed in to the hub %s, whose accounts can't have other hubs: that takes an account on AgentBox Connect itself.", hubHost(c.hub))
	case a.old:
		out.Unsupported = fmt.Sprintf("%s is too old for hubs on an account: whoever runs that service has to update it.", c.link.Service)
	}
	return out, nil
}

func (s *Server) writeConnectHubs(w http.ResponseWriter, r *http.Request) error {
	out, err := s.connectHubs(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) listConnectHubs(w http.ResponseWriter, r *http.Request) error {
	s.askAccountHubs()
	return s.writeConnectHubs(w, r)
}

// accountClient is the service's client, for what needs the account.
func (s *Server) accountClient(ctx context.Context) (*connect.Client, error) {
	st, err := s.connectHubs(ctx)
	if err != nil {
		return nil, err
	}
	c, linked, err := s.connectInfo(ctx)
	if err != nil {
		return nil, err
	}
	// Too old is what it said last: it may have been updated since.
	if st.Unsupported != "" && (!linked || s.onServer() || c.transport == hubapi.ConnectTransportHub) {
		return nil, errors.New(st.Unsupported)
	}
	return s.connectClient(c), nil
}

func (s *Server) addConnectHub(w http.ResponseWriter, r *http.Request) error {
	var req api.AddConnectHubRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	raw := strings.TrimRight(strings.TrimSpace(req.URL), "/")
	if raw == "" {
		return errors.New("which hub? Give its address, like https://hub.example.com")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	cl, err := s.accountClient(r.Context())
	if err != nil {
		return err
	}
	// What is there now: one added again is told by when it was.
	before, err := cl.Hubs(r.Context())
	if err != nil {
		return err
	}
	asked, err := cl.AddHub(r.Context(), raw, strings.TrimSpace(req.Name))
	if err != nil {
		return err
	}
	// The page the user is sent to is the hub's they named, and no other.
	if u, err := url.Parse(asked.ApproveURL); err != nil || !pool.SameHub(u.Scheme+"://"+u.Host+strings.TrimSuffix(u.Path, hubapi.PathAccountPage), raw) {
		return fmt.Errorf("AgentBox Connect answered with a page that isn't of %s: %q", raw, asked.ApproveURL)
	}
	ctx, cancel := context.WithCancel(s.background())
	adding := &api.ConnectHubAdding{URL: asked.URL, Name: asked.Name, ApproveURL: asked.ApproveURL, Expires: time.Now().Add(time.Duration(asked.ExpiresIn) * time.Second)}
	a := &s.accountHubs
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
	}
	a.adding, a.cancel = adding, cancel
	a.mu.Unlock()
	s.bgChecks.Go(func() { s.waitForAccountHub(ctx, cl, before, adding) })
	s.publishConnect()
	return s.writeConnectHubs(w, r)
}

// waitForAccountHub asks the account for the hub being added until its admin
// allowed it, the time is up, or the user stopped waiting.
func (s *Server) waitForAccountHub(ctx context.Context, cl *connect.Client, before []connect.Hub, adding *api.ConnectHubAdding) {
	a := &s.accountHubs
	done := func(why string) {
		a.mu.Lock()
		if a.adding == adding {
			if why == "" {
				a.adding = nil
			} else {
				failed := *adding
				failed.Error = why
				a.adding = &failed
			}
			a.cancel = nil
		}
		a.mu.Unlock()
		s.publishConnect()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(accountHubPoll):
		}
		if time.Now().After(adding.Expires) {
			done("Nobody allowed it on the hub in time: add it again.")
			return
		}
		hubs, err := cl.Hubs(ctx)
		if err != nil {
			continue
		}
		if i := slices.IndexFunc(hubs, func(h connect.Hub) bool { return pool.SameHub(h.URL, adding.URL) && !slices.Contains(before, h) }); i >= 0 {
			if err := s.syncAccountHubs(ctx); err != nil {
				s.logf("connect: the hubs on the account: %v", err)
			}
			done("")
			return
		}
	}
}

func (s *Server) cancelConnectHub(w http.ResponseWriter, _ *http.Request) error {
	a := &s.accountHubs
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
	}
	a.adding, a.cancel = nil, nil
	a.mu.Unlock()
	s.publishConnect()
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// removeConnectHub takes a hub off the account, for every computer on it.
func (s *Server) removeConnectHub(w http.ResponseWriter, r *http.Request) error {
	cl, err := s.accountClient(r.Context())
	if err != nil {
		return err
	}
	if err := cl.RemoveHub(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	if err := s.syncAccountHubs(r.Context()); err != nil {
		return fmt.Errorf("the hub is off the account, but its pools couldn't be taken out here yet: %w", err)
	}
	return s.writeConnectHubs(w, r)
}
