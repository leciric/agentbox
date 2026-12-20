package hub

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
)

var errBoom = errors.New("the database is gone")

// failStore is a Store whose named methods fail, for the handlers' paths
// that answer a database error.
type failStore struct {
	Store
	fail map[string]bool
}

func (f *failStore) err(name string) error {
	if f.fail[name] {
		return errBoom
	}
	return nil
}

func (f *failStore) CreatePlacement(ctx context.Context, p Placement) (Placement, bool, error) {
	if err := f.err("CreatePlacement"); err != nil {
		return Placement{}, false, err
	}
	return f.Store.CreatePlacement(ctx, p)
}

func (f *failStore) Placement(ctx context.Context, id string) (Placement, error) {
	if err := f.err("Placement"); err != nil {
		return Placement{}, err
	}
	return f.Store.Placement(ctx, id)
}

func (f *failStore) PlacementByRunner(ctx context.Context, h string) (Placement, error) {
	if err := f.err("PlacementByRunner"); err != nil {
		return Placement{}, err
	}
	return f.Store.PlacementByRunner(ctx, h)
}

func (f *failStore) QueuePosition(ctx context.Context, seq int64) (int, error) {
	if err := f.err("QueuePosition"); err != nil {
		return 0, err
	}
	return f.Store.QueuePosition(ctx, seq)
}

func (f *failStore) CountQueued(ctx context.Context) (int, error) {
	if err := f.err("CountQueued"); err != nil {
		return 0, err
	}
	return f.Store.CountQueued(ctx)
}

func (f *failStore) ClaimPlacement(ctx context.Context, runner, version, arch, node, hash string, now time.Time) (Placement, error) {
	if err := f.err("ClaimPlacement"); err != nil {
		return Placement{}, err
	}
	return f.Store.ClaimPlacement(ctx, runner, version, arch, node, hash, now)
}

func (f *failStore) PoolTokens(ctx context.Context) ([]PoolToken, error) {
	if err := f.err("PoolTokens"); err != nil {
		return nil, err
	}
	return f.Store.PoolTokens(ctx)
}

func (f *failStore) PoolQueue(ctx context.Context, since time.Time) ([]QueuedPlacement, error) {
	if err := f.err("PoolQueue"); err != nil {
		return nil, err
	}
	return f.Store.PoolQueue(ctx, since)
}

func (f *failStore) PoolHistory(ctx context.Context, fl PoolHistoryFilter) ([]QueuedPlacement, int, error) {
	if err := f.err("PoolHistory"); err != nil {
		return nil, 0, err
	}
	return f.Store.PoolHistory(ctx, fl)
}

func (f *failStore) EndPlacement(ctx context.Context, id string, now time.Time) (Placement, error) {
	if err := f.err("EndPlacement"); err != nil {
		return Placement{}, err
	}
	return f.Store.EndPlacement(ctx, id, now)
}

func (f *failStore) Users(ctx context.Context) ([]User, error) {
	if err := f.err("Users"); err != nil {
		return nil, err
	}
	return f.Store.Users(ctx)
}

func (f *failStore) Owner(ctx context.Context) (User, error) {
	if err := f.err("Owner"); err != nil {
		return User{}, err
	}
	return f.Store.Owner(ctx)
}

func (f *failStore) DeleteUser(ctx context.Context, id string) error {
	if err := f.err("DeleteUser"); err != nil {
		return err
	}
	return f.Store.DeleteUser(ctx, id)
}

// failingPoolHub is a pool hub over a store whose methods fail when made to.
func failingPoolHub(t *testing.T) (*poolHub, *failStore) {
	t.Helper()
	th := newTestHub(t)
	fs := &failStore{Store: th.store, fail: map[string]bool{}}
	// The server and its handler were made over the real store: serve
	// another over the failing one, which closes the same database.
	th2 := newTestHubWith(t, fs)
	h := &poolHub{testHub: th2}
	h.token = h.newToken(hubapi.PoolTokenUser, "ana")
	h.secret = h.newToken(hubapi.PoolTokenRunner, "")
	return h, fs
}

func TestCheckPlacement(t *testing.T) {
	t.Parallel()
	ok := hubapi.PoolPlacementRequest{IdempotencyKey: "k", Repo: "r", Branch: "b"}
	long := func(n int) string { return strings.Repeat("x", n) }
	for _, tc := range []struct {
		name   string
		mutate func(*hubapi.PoolPlacementRequest)
		want   string
	}{
		{"valid", func(*hubapi.PoolPlacementRequest) {}, ""},
		{"no key", func(r *hubapi.PoolPlacementRequest) { r.IdempotencyKey = "" }, "idempotency key is needed"},
		{"long key", func(r *hubapi.PoolPlacementRequest) { r.IdempotencyKey = long(201) }, "longer than 200"},
		{"no repo", func(r *hubapi.PoolPlacementRequest) { r.Repo = "" }, "repository and the branch"},
		{"no branch", func(r *hubapi.PoolPlacementRequest) { r.Branch = "" }, "repository and the branch"},
		{"long repo", func(r *hubapi.PoolPlacementRequest) { r.Repo = long(2001) }, "too long"},
		{"long branch", func(r *hubapi.PoolPlacementRequest) { r.Branch = long(256) }, "too long"},
		{"long ref", func(r *hubapi.PoolPlacementRequest) { r.Ref = long(256) }, "too long"},
		{"long commit", func(r *hubapi.PoolPlacementRequest) { r.Commit = long(65) }, "too long"},
		{"long label", func(r *hubapi.PoolPlacementRequest) { r.Label = long(201) }, "too long"},
	} {
		req := ok
		tc.mutate(&req)
		err := checkPlacement(req)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: checkPlacement = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestMaxLen(t *testing.T) {
	t.Parallel()
	if got := maxLen("abcdef", 3); got != "abc" {
		t.Errorf("maxLen cut = %q", got)
	}
	if got := maxLen("ab", 3); got != "ab" {
		t.Errorf("maxLen short = %q", got)
	}
}

func TestNewPoolTokenValidation(t *testing.T) {
	t.Parallel()
	h := newTestHub(t)
	ctx := context.Background()
	for _, tc := range []struct{ kind, label, want string }{
		{"admin", "x", "isn't a kind of pool token"},
		{hubapi.PoolTokenUser, "  ", "say who the pool token is for"},
		{hubapi.PoolTokenUser, strings.Repeat("a", 101), "longer than 100"},
		{hubapi.PoolTokenRunner, strings.Repeat("a", 101), "longer than 100"},
	} {
		if _, _, err := NewPoolToken(ctx, h.store, tc.kind, tc.label, ""); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("NewPoolToken(%q, %.5q) = %v, want %q", tc.kind, tc.label, err, tc.want)
		}
	}
	// A runner secret with no label is the pool's "runners"; a label is trimmed.
	tok, _, err := NewPoolToken(ctx, h.store, hubapi.PoolTokenRunner, " ", "usr_1")
	if err != nil || tok.Label != "runners" || tok.CreatedBy != "usr_1" {
		t.Errorf("unlabelled runner secret = %+v, %v", tok, err)
	}
	tok, _, err = NewPoolToken(ctx, h.store, hubapi.PoolTokenUser, "  ana  ", "")
	if err != nil || tok.Label != "ana" {
		t.Errorf("trimmed label = %+v, %v", tok, err)
	}
}

// A credential is the right kind of token, and one this hub knows.
func TestPoolCredentialRefusals(t *testing.T) {
	t.Parallel()
	h := newPoolHub(t, nil)
	revoked := h.newToken(hubapi.PoolTokenUser, "gone")
	toks, _ := h.store.PoolTokens(context.Background())
	for _, tk := range toks {
		if tk.Label == "gone" {
			if _, _, err := RevokePoolToken(context.Background(), h.store, tk.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name, method, path, token string
	}{
		{"no token", "GET", hubapi.PathPoolPending, ""},
		{"user token on the runners' route", "GET", hubapi.PathPoolPending, h.token},
		{"runner secret on the users' route", "GET", hubapi.PathPoolPlacements + "/plc_x", h.secret},
		{"garbage with the right prefix", "GET", hubapi.PathPoolPlacements + "/plc_x", hubapi.PoolTokenPrefix + "nope"},
		{"revoked", "GET", hubapi.PathPoolPlacements + "/plc_x", revoked},
		{"claim without a secret", "POST", hubapi.PathPoolClaim, h.token},
		{"leaving without a runner token", "POST", hubapi.PathPoolRunnerLeaving, h.secret},
		{"connect without a runner token", "GET", hubapi.PathPoolRunnerConnect, h.secret},
		{"connect with an unknown runner token", "GET", hubapi.PathPoolRunnerConnect, hubapi.RunnerTokenPrefix + "nope"},
		{"leaving with an unknown runner token", "POST", hubapi.PathPoolRunnerLeaving, hubapi.RunnerTokenPrefix + "nope"},
	} {
		if code := status(h.do(tc.method, tc.path, tc.token, nil)); code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", tc.name, code)
		}
	}
}

func TestPoolPlacementRequestErrors(t *testing.T) {
	t.Parallel()
	h := newPoolHub(t, nil)
	req := hubapi.PoolPlacementRequest{IdempotencyKey: "k1", Repo: "https://github.com/o/r.git", Branch: "b"}

	if code := status(h.do("POST", hubapi.PathPoolPlacements, h.token, req, hubapi.PoolIdempotencyHeader, "other")); code != http.StatusBadRequest {
		t.Errorf("a key and a header that differ = %d, want 400", code)
	}
	req.IdempotencyKey = ""
	if code := status(h.do("POST", hubapi.PathPoolPlacements, h.token, req)); code != http.StatusBadRequest {
		t.Errorf("no key = %d, want 400", code)
	}
	// The header alone is the key, and it's idempotent.
	first := decode[hubapi.PoolPlacement](t, h.do("POST", hubapi.PathPoolPlacements, h.token, req, hubapi.PoolIdempotencyHeader, "from-header"), 201)
	again := decode[hubapi.PoolPlacement](t, h.do("POST", hubapi.PathPoolPlacements, h.token, req, hubapi.PoolIdempotencyHeader, "from-header"), 200)
	if first.ID != again.ID {
		t.Errorf("same header key made %s and %s", first.ID, again.ID)
	}
	// A body that isn't JSON.
	r, _ := http.NewRequest("POST", h.http.URL+hubapi.PathPoolPlacements, strings.NewReader("{nope"))
	r.Header.Set("Authorization", "Bearer "+h.token)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	if code := status(resp); code != http.StatusBadRequest {
		t.Errorf("bad JSON = %d, want 400", code)
	}
	// Another token's placement, or none, is the same 404.
	other := h.newToken(hubapi.PoolTokenUser, "bo")
	for _, id := range []string{first.ID, "plc_missing"} {
		if code := status(h.do("GET", hubapi.PathPoolPlacements+"/"+id, other, nil)); code != http.StatusNotFound {
			t.Errorf("GET %s as another token = %d, want 404", id, code)
		}
		if code := status(h.do("DELETE", hubapi.PathPoolPlacements+"/"+id, other, nil)); code != http.StatusNotFound {
			t.Errorf("DELETE %s as another token = %d, want 404", id, code)
		}
	}
	// Still there for its own token, and ending it twice is fine.
	if got := h.placement(first.ID); got.Status != hubapi.PoolQueued {
		t.Errorf("after another token's DELETE: %q", got.Status)
	}
	for i := 0; i < 2; i++ {
		if code := status(h.do("DELETE", hubapi.PathPoolPlacements+"/"+first.ID, h.token, nil)); code >= 300 {
			t.Errorf("ending it (%d) = %d", i, code)
		}
	}
	if got := h.placement(first.ID); !hubapi.PoolEnded(got.Status) {
		t.Errorf("ended placement is %q", got.Status)
	}
}

// A database error is an error answer, and doesn't claim, queue or list
// anything.
func TestPoolHandlersAnswerStoreErrors(t *testing.T) {
	t.Parallel()
	h, fs := failingPoolHub(t)
	owner := h.signIn("owner@example.com")
	queued, code := h.place(h.token, "q1")
	if code != http.StatusCreated {
		t.Fatalf("placing = %d", code)
	}
	runnerPlacement := func() string {
		h.claim("pod-1", 0)
		return ""
	}
	_ = runnerPlacement

	body := hubapi.PoolPlacementRequest{IdempotencyKey: "q2", Repo: "r", Branch: "b"}
	for _, tc := range []struct {
		name, fail, method, path, token string
		body                            any
	}{
		{"create", "CreatePlacement", "POST", hubapi.PathPoolPlacements, h.token, body},
		{"get", "Placement", "GET", hubapi.PathPoolPlacements + "/" + queued.ID, h.token, nil},
		{"queue position", "QueuePosition", "GET", hubapi.PathPoolPlacements + "/" + queued.ID, h.token, nil},
		{"delete", "Placement", "DELETE", hubapi.PathPoolPlacements + "/" + queued.ID, h.token, nil},
		{"end", "EndPlacement", "DELETE", hubapi.PathPoolPlacements + "/" + queued.ID, h.token, nil},
		{"claim", "ClaimPlacement", "POST", hubapi.PathPoolClaim, h.secret, hubapi.PoolClaimRequest{Hostname: "pod"}},
		{"pending", "CountQueued", "GET", hubapi.PathPoolPending, h.secret, nil},
		{"connect", "PlacementByRunner", "GET", hubapi.PathPoolRunnerConnect, hubapi.RunnerTokenPrefix + "x", nil},
		{"leaving", "PlacementByRunner", "POST", hubapi.PathPoolRunnerLeaving, hubapi.RunnerTokenPrefix + "x", nil},
		{"list tokens", "PoolTokens", "GET", hubapi.PathPoolTokens, owner, nil},
		{"queue", "PoolQueue", "GET", hubapi.PathPoolQueue, owner, nil},
		{"history", "PoolHistory", "GET", hubapi.PathPoolHistory, owner, nil},
		{"admin end", "Placement", "DELETE", hubapi.PathPoolQueue + "/" + queued.ID, owner, nil},
		{"list users", "Users", "GET", hubapi.PathUsers, owner, nil},
		{"owner lookup", "Owner", "GET", hubapi.PathPoolQueue, owner, nil},
		{"remove user", "DeleteUser", "DELETE", hubapi.PathUsers + "/usr_other", owner, nil},
	} {
		fs.fail[tc.fail] = true
		resp := h.do(tc.method, tc.path, tc.token, tc.body)
		fs.fail[tc.fail] = false
		code := status(resp)
		if code < 400 {
			t.Errorf("%s with %s failing: status %d, want an error", tc.name, tc.fail, code)
		}
	}
	// And nothing was lost: the placement is queued still.
	if got := h.placement(queued.ID); got.Status != hubapi.PoolQueued {
		t.Errorf("after the failures: %q", got.Status)
	}
}

// Every owner-only route is the owner's: nobody signed in is refused with
// 401, another user with 403, unless the hub is everyone-admin.
func TestAdminRoutesAreForTheOwner(t *testing.T) {
	t.Parallel()
	h, owner := adminHub(t, nil)
	other := h.signIn("other@example.com")
	routes := []struct{ method, path string }{
		{"GET", hubapi.PathPoolTokens},
		{"POST", hubapi.PathPoolTokens},
		{"DELETE", hubapi.PathPoolTokens + "/ptk_x"},
		{"GET", hubapi.PathPoolQueue},
		{"DELETE", hubapi.PathPoolQueue + "/plc_x"},
		{"GET", hubapi.PathPoolStats},
		{"GET", hubapi.PathPoolHistory},
		{"GET", hubapi.PathPoolReport},
		{"GET", hubapi.PathUsers},
		{"POST", hubapi.PathUsers},
		{"DELETE", hubapi.PathUsers + "/usr_x"},
	}
	for _, r := range routes {
		if code := status(h.do(r.method, r.path, "", nil)); code != http.StatusUnauthorized {
			t.Errorf("%s %s signed out = %d, want 401", r.method, r.path, code)
		}
		if code := status(h.do(r.method, r.path, other, nil)); code != http.StatusForbidden {
			t.Errorf("%s %s as another user = %d, want 403", r.method, r.path, code)
		}
		// The owner gets past the check, whatever the request then is.
		if code := status(h.do(r.method, r.path, owner, nil)); code == http.StatusForbidden || code == http.StatusUnauthorized {
			t.Errorf("%s %s as the owner = %d", r.method, r.path, code)
		}
	}
	// A pool token isn't a session: it opens nothing of the owner's.
	if code := status(h.do("GET", hubapi.PathPoolTokens, h.token, nil)); code != http.StatusUnauthorized {
		t.Errorf("a pool token on an admin route = %d, want 401", code)
	}

	h.server.EveryoneAdmin = true
	for _, r := range routes {
		if code := status(h.do(r.method, r.path, other, nil)); code == http.StatusForbidden || code == http.StatusUnauthorized {
			t.Errorf("%s %s as another user on an everyone-admin hub = %d", r.method, r.path, code)
		}
		if code := status(h.do(r.method, r.path, "", nil)); code != http.StatusUnauthorized {
			t.Errorf("%s %s signed out on an everyone-admin hub = %d, want 401", r.method, r.path, code)
		}
	}
	// Even then the owner stays.
	owners := decode[[]hubapi.HubUserEntry](t, h.do("GET", hubapi.PathUsers, other, nil), 200)
	for _, u := range owners {
		if u.Owner {
			if code := status(h.do("DELETE", hubapi.PathUsers+"/"+u.ID, other, nil)); code != http.StatusBadRequest {
				t.Errorf("removing the owner as an everyone-admin = %d, want 400", code)
			}
		}
	}
}

// Who the owner is follows the oldest account, and an account made later
// can't outrank them.
func TestOwnerIsTheOldestAccount(t *testing.T) {
	t.Parallel()
	h := newTestHub(t)
	ctx := context.Background()
	if _, err := h.store.Owner(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Owner of an empty hub = %v, want ErrNotFound", err)
	}
	first := h.signIn("first@example.com")
	h.signIn("second@example.com")
	owner, err := h.store.Owner(ctx)
	if err != nil || owner.Email != "first@example.com" {
		t.Fatalf("Owner = %+v, %v", owner, err)
	}
	// Added as the owner adds them, a user is always newer.
	added := h.addUser(first, "third@example.com")
	if added.Owner {
		t.Errorf("an added user is the owner: %+v", added)
	}
	if code := status(h.do("POST", hubapi.PathUsers, first, hubapi.HubAddUserRequest{Email: "not an email"})); code != http.StatusBadRequest {
		t.Errorf("a bad address = %d, want 400", code)
	}
	if code := status(h.do("POST", hubapi.PathUsers, first, hubapi.HubAddUserRequest{Email: "THIRD@example.com"})); code != http.StatusBadRequest && code != http.StatusConflict {
		t.Errorf("an address that is taken = %d", code)
	}
	if code := status(h.do("DELETE", hubapi.PathUsers+"/usr_missing", first, nil)); code != http.StatusNotFound {
		t.Errorf("removing no one = %d, want 404", code)
	}
}

func TestRunnerRefusals(t *testing.T) {
	t.Parallel()
	h := newPoolHub(t, nil)
	p, _ := h.place(h.token, "r1")
	claim := h.claim("pod-1", 0)
	if claim.Placement.ID != p.ID {
		t.Fatalf("claimed %s, want %s", claim.Placement.ID, p.ID)
	}
	// A runner leaving says why, from the three reasons.
	if code := status(h.do("POST", hubapi.PathPoolRunnerLeaving, claim.RunnerToken, hubapi.PoolRunnerLeaving{Reason: "bored"})); code != http.StatusBadRequest {
		t.Errorf("leaving for no known reason = %d, want 400", code)
	}
	// Once ended, its tunnel is refused as gone, and so is its leaving.
	if code := status(h.do("DELETE", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil)); code >= 300 {
		t.Fatalf("ending = %d", code)
	}
	if code := status(h.do("GET", hubapi.PathPoolRunnerConnect, claim.RunnerToken, nil)); code != http.StatusGone {
		t.Errorf("connecting to an ended placement = %d, want 410", code)
	}
	// A draining hub tells runners to go elsewhere.
	p2, _ := h.place(h.token, "r2")
	c2 := h.claim("pod-2", 0)
	if c2.Placement.ID != p2.ID {
		t.Fatalf("claimed %s, want %s", c2.Placement.ID, p2.ID)
	}
	h.server.draining.Store(true)
	if code := status(h.do("GET", hubapi.PathPoolRunnerConnect, c2.RunnerToken, nil)); code != http.StatusServiceUnavailable {
		t.Errorf("connecting to a draining hub = %d, want 503", code)
	}
	// A claim to a draining hub is an empty answer, at once with no wait.
	if got := h.claim("pod-3", 0); got.Placement.ID != "" {
		t.Errorf("claim on a draining hub = %+v", got)
	}
}

// With nothing queued, a claim with no wait is a 204, and the pool answers
// its pending count.
func TestPoolEmptyClaimAndPending(t *testing.T) {
	t.Parallel()
	h := newPoolHub(t, nil)
	if got := h.claim("pod", 0); got.Placement.ID != "" {
		t.Fatalf("claimed from an empty queue: %+v", got)
	}
	if n := decode[hubapi.PoolPending](t, h.do("GET", hubapi.PathPoolPending, h.secret, nil), 200).Pending; n != 0 {
		t.Errorf("pending = %d", n)
	}
	h.place(h.token, "p1")
	h.place(h.token, "p2")
	if n := decode[hubapi.PoolPending](t, h.do("GET", hubapi.PathPoolPending, h.secret, nil), 200).Pending; n != 2 {
		t.Errorf("pending = %d, want 2", n)
	}
}

func TestPoolHistoryQueryErrors(t *testing.T) {
	t.Parallel()
	h, owner := adminHub(t, nil)
	for _, q := range []string{"?status=queued", "?limit=x", "?limit=-1", "?offset=x"} {
		if code := status(h.do("GET", hubapi.PathPoolHistory+q, owner, nil)); code != http.StatusBadRequest {
			t.Errorf("history%s = %d, want 400", q, code)
		}
	}
	if code := status(h.do("GET", hubapi.PathPoolHistory+"?status=released&limit=99999&offset=0&q=x", owner, nil)); code != http.StatusOK {
		t.Errorf("a valid history query = %d", code)
	}
}

func TestCleanTunnelsEveryStopsWithItsContext(t *testing.T) {
	t.Parallel()
	h := newTestHub(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		h.server.CleanTunnelsEvery(ctx, time.Hour)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("CleanTunnelsEvery didn't stop with its context")
	}
}

func TestOnlineWithoutACluster(t *testing.T) {
	t.Parallel()
	h := newTestHub(t)
	if on, err := h.server.online(context.Background(), "env_x"); on || err != nil {
		t.Errorf("online with no tunnel = %v, %v", on, err)
	}
}
