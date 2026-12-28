package hub

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/hubapi/connectproto"
)

// The hub on an AgentBox Connect account (hubapi.PathAccountPage): every
// computer signed in to the account places agents on the hub's pools, with a
// pool token of its own that nobody pastes anywhere.
//
//   - Adding an account takes both sides. A computer signed in to it asks its
//     Connect service, which answers a link to this hub with a code; here, one
//     of the hub's admins sees whose account it is and allows it. The hub then
//     claims its entry on the account with its own Ed25519 key (accountKey),
//     and keeps the entry's ID, the account and the service's key.
//   - A computer's credential is minted when the service asks (accountRelay):
//     its request must be signed with that key, for this entry and account, be
//     fresh, and be seen for the first time. The credential is bound to the
//     computer's key, and spent here, once, with a proof of it
//     (accountRedeem). The service never sees the pool token.
//   - Each computer has one pool token, labelled with its name. It ends when
//     the service says the computer or the hub left the account. A hub that was
//     off then finds out by asking (WatchAccounts): as it starts, before it
//     takes any account's token, and every accountsEvery after.
//   - A service can only be one the hub's operator chose (AccountServices):
//     the hub believes what it says of who an account is.
//
// What a service that turned hostile could do here is have pool tokens made on
// the accounts it is trusted for, and end theirs. It can't see or touch what
// other tokens placed, read what goes to a runner, or do anything an admin does.

// DefaultAccountServices is AgentBox's own Connect service.
var DefaultAccountServices = []string{"https://connect.useagentbox.dev"}

const (
	accountCredTTL    = 2 * time.Minute
	accountsEvery     = 5 * time.Minute
	accountsRetry     = time.Minute
	accountsFirstWait = 10 * time.Second
	// accountKeySetting is where the key the hub is known by on accounts is
	// kept, apart from the one it signs with as a Connect service itself.
	accountKeySetting = "account_hub_key"
	// ephAccountCred is a credential waiting to be spent, by its link and
	// computer: a new one replaces it.
	ephAccountCred = "account_cred"
)

type accountCred struct {
	Hash string `json:"hash"`
	JKT  string `json:"jkt"`
	Name string `json:"name"`
}

func (s *Server) accountRoutes(mux *http.ServeMux, h func(string, func(http.ResponseWriter, *http.Request) error)) {
	mux.HandleFunc("GET "+hubapi.PathAccountPage, s.accountPage)
	mux.HandleFunc("POST "+hubapi.PathAccountPage, s.accountDecide)
	h("POST "+hubapi.PathAccountRelay, s.accountRelay)
	h("POST "+hubapi.PathAccountRedeem, s.accountRedeem)
	h("GET "+hubapi.PathAccounts, s.listAccounts)
	h("DELETE "+hubapi.PathAccounts+"/{id}", s.deleteAccount)
}

// ParseAccountServices reads AccountServices from a list separated by commas.
func ParseAccountServices(v string) ([]string, error) {
	var out []string
	for _, raw := range strings.Split(v, ",") {
		raw = strings.TrimRight(strings.TrimSpace(raw), "/")
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("connect services: %q isn't an AgentBox Connect service's address, like %s", raw, DefaultAccountServices[0])
		}
		if ip := net.ParseIP(u.Hostname()); u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "localhost" && !ip.IsLoopback()) {
			return nil, fmt.Errorf("connect services: %s must be reached over https", raw)
		}
		out = append(out, raw)
	}
	return out, nil
}

func (s *Server) accountServices() []string {
	if len(s.AccountServices) > 0 {
		return s.AccountServices
	}
	return DefaultAccountServices
}

func (s *Server) accountKey(ctx context.Context) (ed25519.PrivateKey, error) {
	fresh, err := connectproto.NewKey()
	if err != nil {
		return nil, err
	}
	stored, err := s.Store.InitSetting(ctx, accountKeySetting, connectproto.EncodeKey(fresh))
	if err != nil {
		return nil, err
	}
	return connectproto.DecodeKey(stored)
}

// errOffAccount is a service saying that the hub is no longer on the account.
var errOffAccount = errors.New("the hub is no longer on that account")

// callAccountService calls a Connect service, signed as the hub's entry iss
// ("" before it has one), unless key is nil.
func (s *Server) callAccountService(ctx context.Context, service string, key ed25519.PrivateKey, iss, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = strings.NewReader(string(b))
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, service+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != nil {
		signed, err := connectproto.Sign(key, connectproto.TypHubAuth, map[string]any{"iss": iss, "aud": service, "htm": method, "htu": service + path,
			"iat": time.Now().Unix(), "jti": connectproto.Random(16)})
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "AgentBox-Hub "+signed)
	}
	hc := s.accountsHTTP
	if hc == nil {
		hc = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	res, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s can't be reached: %w", service, err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		if res.StatusCode == http.StatusNotFound && e.Error == "unlinked" {
			return errOffAccount
		}
		return errors.New(cmpOr(e.Message, fmt.Sprintf("%s answered %d", service, res.StatusCode)))
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// ---------------------------------------------------------------- adding an account

type accountAsk struct {
	URL      string `json:"url"`
	Name     string `json:"name"`
	Computer string `json:"computer"`
	Account  struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	} `json:"account"`
}

// accountAsked is what the code in values asks for, checked: from a service
// this hub trusts, and for this hub.
func (s *Server) accountAsked(r *http.Request, values url.Values) (service, code string, ask accountAsk, err error) {
	service, code = strings.TrimRight(values.Get("service"), "/"), values.Get("code")
	if !slices.Contains(s.accountServices(), service) {
		return "", "", ask, fmt.Errorf("this hub isn't set up for accounts on %s: whoever runs it adds that service with --connect-services", cmpOr(maxLen(service, 100), "that service"))
	}
	if code == "" {
		return "", "", ask, errors.New("that link is incomplete: add the hub again on your computer")
	}
	if err := s.callAccountService(r.Context(), service, nil, "", http.MethodPost, "/v1/hub/link", map[string]string{"code": code}, &ask); err != nil {
		return "", "", ask, err
	}
	if base := s.baseURL(r); connectproto.StripQuery(ask.URL) != connectproto.StripQuery(base) {
		return "", "", ask, fmt.Errorf("that was asked for a hub at %s, and this one is %s: add it by this hub's own address", maxLen(ask.URL, 200), base)
	}
	return service, code, ask, nil
}

// accountAdmin is the signed-in user, when they are one of the hub's admins.
func (s *Server) accountAdmin(r *http.Request) (User, error) {
	u, _, err := s.admin(r, "puts it on an AgentBox Connect account")
	return u, err
}

func (s *Server) accountPage(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) {
		s.connectPage(w, r, status, connectPageData{Page: "error", Error: msg})
	}
	if _, _, err := s.authenticate(r); err != nil {
		s.connectSignIn(w, r)
		return
	}
	u, err := s.accountAdmin(r)
	if err != nil {
		fail(http.StatusForbidden, err.Error())
		return
	}
	service, code, ask, err := s.accountAsked(r, r.URL.Query())
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	host := service
	if p, err := url.Parse(service); err == nil {
		host = p.Host
	}
	s.connectPage(w, r, http.StatusOK, connectPageData{Page: "account", User: cmpOr(u.Email, u.Name), Account: ask.Account.Email, Service: host,
		Computer: cmpOr(ask.Computer, "a computer"), Params: map[string]string{"service": service, "code": code}})
}

func (s *Server) accountDecide(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) {
		s.connectPage(w, r, status, connectPageData{Page: "error", Error: msg})
	}
	if _, err := s.browserPost(r); err != nil {
		fail(http.StatusForbidden, err.Error())
		return
	}
	u, err := s.accountAdmin(r)
	if err != nil {
		fail(http.StatusForbidden, err.Error())
		return
	}
	if err := r.ParseForm(); err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	service, code, ask, err := s.accountAsked(r, r.PostForm)
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	if r.PostForm.Get("decision") != "allow" {
		s.connectPage(w, r, http.StatusOK, connectPageData{Page: "accountdone", Account: ask.Account.Email, Denied: true})
		return
	}
	l, err := s.claimAccount(context.WithoutCancel(r.Context()), service, code, u)
	if err != nil {
		fail(http.StatusBadGateway, err.Error())
		return
	}
	s.logf("%s put the hub on the AgentBox Connect account of %s (%s)", cmpOr(u.Email, u.ID), l.Email, l.Service)
	s.connectPage(w, r, http.StatusOK, connectPageData{Page: "accountdone", Account: l.Email})
}

// claimAccount becomes the entry the code is for, and keeps it.
func (s *Server) claimAccount(ctx context.Context, service, code string, by User) (AccountLink, error) {
	key, err := s.accountKey(ctx)
	if err != nil {
		return AccountLink{}, err
	}
	var got struct {
		Hub struct {
			ID  string `json:"id"`
			URL string `json:"url"`
		} `json:"hub"`
		Account struct {
			ID    string `json:"id"`
			Email string `json:"email"`
			Name  string `json:"name"`
		} `json:"account"`
		ServiceKey string `json:"serviceKey"`
	}
	if err := s.callAccountService(ctx, service, key, "", http.MethodPost, "/v1/hub/link/claim",
		map[string]string{"code": code, "publicKey": connectproto.PublicKey(key)}, &got); err != nil {
		return AccountLink{}, err
	}
	if got.Hub.ID == "" || got.Hub.URL == "" || got.Account.ID == "" || got.ServiceKey == "" {
		return AccountLink{}, errors.New("AgentBox Connect's answer is missing the account")
	}
	l := AccountLink{ID: got.Hub.ID, Service: service, ServiceKey: got.ServiceKey, Account: got.Account.ID, Email: got.Account.Email, Name: got.Account.Name,
		URL: got.Hub.URL, AddedBy: by.ID, CreatedAt: time.Now()}
	// An ID another service gave already isn't this one's to take over.
	if had, err := s.Store.AccountLink(ctx, l.ID); err == nil && had.Service != service {
		return AccountLink{}, errors.New("AgentBox Connect answered with another service's entry")
	}
	return l, s.Store.SaveAccountLink(ctx, l)
}

// ---------------------------------------------------------------- a computer's token

// unavailable is an error of the hub's own, which the service and a computer
// take for a hub to try again later.
func unavailable(err error) error {
	return httpError{http.StatusServiceUnavailable, "the hub can't do that right now: " + err.Error()}
}

// accountRelay answers the service's signed requests about a computer.
func (s *Server) accountRelay(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<10))
	if err != nil {
		return err
	}
	ctx := r.Context()
	refuse := func(why string) error {
		s.logf("refused a request about an account's computer from %s: %s", s.clientIP(r), why)
		return httpError{http.StatusForbidden, why}
	}
	// Which entry it says it is for; the signature is checked against that
	// one's service.
	var claimed struct {
		Aud string `json:"aud"`
	}
	if parts := strings.Split(string(body), "."); len(parts) == 3 {
		if p, err := b64url.DecodeString(parts[1]); err == nil {
			_ = json.Unmarshal(p, &claimed)
		}
	}
	l, err := s.Store.AccountLink(ctx, claimed.Aud)
	if errors.Is(err, ErrNotFound) {
		return refuse("this hub isn't on that account any more: remove it from the account, and add it again to use it")
	} else if err != nil {
		return unavailable(err)
	}
	link := connectproto.Link{Service: l.Service, ServiceKey: l.ServiceKey, Machine: l.ID, Account: l.Account}
	seen := &connectSeen{ctx: ctx, s: s}
	req, err := connectproto.VerifyRelay(string(body), link, time.Now(), seen)
	if seen.err != nil {
		return unavailable(seen.err)
	} else if err != nil {
		return refuse(err.Error())
	}
	var reply connectproto.Reply
	switch req.Op {
	case "mint":
		if req.Device == nil || req.Device.JKT == "" || req.Device.ID == "" {
			return httpError{http.StatusBadRequest, "a credential needs the computer and its key"}
		}
		if err := s.Store.CheckAccountDevice(ctx, l.ID, req.Device.ID); errors.Is(err, ErrShutOut) {
			return refuse(errShutOut)
		} else if err != nil {
			return unavailable(err)
		}
		if reply, err = s.accountMint(ctx, l, *req.Device); err != nil {
			return unavailable(err)
		}
	case "revoke":
		if req.Device == nil || req.Device.ID == "" {
			return httpError{http.StatusBadRequest, "say which computer"}
		}
		if err := s.endAccountComputer(ctx, l, req.Device.ID); err != nil {
			return unavailable(err)
		}
	case "unlink":
		if err := s.endAccount(ctx, l); err != nil {
			return unavailable(err)
		}
	default:
		return httpError{http.StatusBadRequest, fmt.Sprintf("%q isn't something this hub does: update it", maxLen(req.Op, 40))}
	}
	key, err := s.accountKey(ctx)
	if err != nil {
		return unavailable(err)
	}
	signed, err := connectproto.SignReply(key, link, req, reply, time.Now())
	if err != nil {
		return unavailable(err)
	}
	w.Header().Set("Content-Type", "application/jwt")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, signed)
	return nil
}

const errShutOut = "the hub's admin revoked this computer's pool token: they can let it back in by adding the hub to the account again"

// accountMint makes a one-time credential bound to the computer's key. It
// names its link and computer, so that spending it finds them; what is secret
// in it is kept as its hash.
func (s *Server) accountMint(ctx context.Context, l AccountLink, d connectproto.Device) (connectproto.Reply, error) {
	secret := connectproto.Random(32)
	id := l.ID + ":" + d.ID
	if _, err := s.Store.TakeEphemeral(ctx, ephAccountCred, id, time.Now()); err != nil && !errors.Is(err, ErrNotFound) {
		return connectproto.Reply{}, err
	}
	expires := time.Now().Add(accountCredTTL)
	c := accountCred{Hash: hashToken(secret), JKT: d.JKT, Name: cmpOr(cleanLabel(d.Name, 64), "a computer")}
	if err := s.putEphemeral(ctx, ephAccountCred, id, l.ID, c, expires); err != nil {
		return connectproto.Reply{}, err
	}
	return connectproto.Reply{Credential: id + "." + secret, ExpiresAt: expires.Unix(), JKT: d.JKT}, nil
}

// accountRedeem spends a credential for the computer's pool token, with a DPoP
// proof of the key it is bound to.
func (s *Server) accountRedeem(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req hubapi.AccountRedeemRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	bad := httpError{http.StatusForbidden, "that credential has expired, was used, or isn't this computer's: ask AgentBox Connect for a new one"}
	id, secret, _ := strings.Cut(req.Credential, ".")
	linkID, device, ok := strings.Cut(id, ":")
	if !ok || secret == "" {
		return bad
	}
	l, err := s.Store.AccountLink(ctx, linkID)
	if errors.Is(err, ErrNotFound) {
		return bad
	} else if err != nil {
		return unavailable(err)
	}
	// The address the account has the hub at is the one the computer was given.
	seen := &connectSeen{ctx: ctx, s: s}
	proof, err := connectproto.VerifyDPoP(r.Header.Get("DPoP"), http.MethodPost, l.URL+hubapi.PathAccountRedeem, time.Now(), seen)
	if seen.err != nil {
		return unavailable(seen.err)
	} else if err != nil {
		return httpError{http.StatusUnauthorized, err.Error()}
	}
	got, err := getEphemeral[accountCred](ctx, s.Store, ephAccountCred, id, false)
	if errors.Is(err, ErrNotFound) {
		return bad
	} else if err != nil {
		return unavailable(err)
	}
	if got.v.Hash != hashToken(secret) || got.v.JKT != proof.JKT {
		return bad
	}
	// Once, whoever else asks at the same time.
	if raw, err := s.Store.TakeEphemeral(ctx, ephAccountCred, id, time.Now()); err != nil || raw != got.raw {
		return bad
	}
	token := newToken(hubapi.PoolTokenPrefix)
	t, err := s.Store.IssueAccountToken(ctx, l.ID, device, PoolToken{ID: newID("ptk_"), Kind: hubapi.PoolTokenUser, Label: got.v.Name, TokenHash: hashToken(token),
		CreatedBy: l.AddedBy, CreatedAt: time.Now()})
	switch {
	case errors.Is(err, ErrShutOut):
		return httpError{http.StatusForbidden, errShutOut}
	case errors.Is(err, ErrNotFound):
		return bad
	case err != nil:
		return unavailable(err)
	}
	s.logf("%s, of the account of %s, has the pool token %s", t.Label, l.Email, t.ID)
	return writeJSON(w, http.StatusOK, hubapi.AccountRedeemed{Token: token})
}

// ---------------------------------------------------------------- ending access

// endAccountComputer ends a computer's pool token, and what it placed.
func (s *Server) endAccountComputer(ctx context.Context, l AccountLink, device string) error {
	if _, err := s.Store.TakeEphemeral(ctx, ephAccountCred, l.ID+":"+device, time.Now()); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	tokens, err := s.Store.AccountTokens(ctx, l.ID)
	if err != nil {
		return err
	}
	for _, t := range tokens {
		if t.DeviceID == device {
			return s.endAccountToken(ctx, t, "it left the account of "+l.Email)
		}
	}
	return nil
}

func (s *Server) endAccountToken(ctx context.Context, t AccountToken, why string) error {
	p, ended, err := s.revokePoolToken(ctx, t.TokenID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if err == nil {
		s.logf("ended the pool token %s (%s) and its %d placements: %s", t.TokenID, p.Label, len(ended), why)
	}
	return s.Store.ForgetAccountToken(ctx, t.LinkID, t.DeviceID)
}

// endAccount takes the hub off an account: first the account, so that no
// computer gets a token meanwhile, then their tokens.
func (s *Server) endAccount(ctx context.Context, l AccountLink) error {
	if err := s.Store.DeleteAccountLink(ctx, l.ID); err != nil {
		return err
	}
	if err := s.Store.DeleteEphemeralTag(ctx, ephAccountCred, l.ID); err != nil {
		return err
	}
	tokens, err := s.Store.AccountTokens(ctx, l.ID)
	if err != nil {
		return err
	}
	for _, t := range tokens {
		if err := s.endAccountToken(ctx, t, "the hub left the account of "+l.Email); err != nil {
			return err
		}
	}
	s.logf("the hub is off the AgentBox Connect account of %s (%s)", l.Email, l.Service)
	return nil
}

// endAccountsOf takes the hub off the accounts a user put it on, as their
// account on the hub goes.
func (s *Server) endAccountsOf(ctx context.Context, userID string) error {
	links, err := s.Store.AccountLinks(ctx)
	if err != nil {
		return err
	}
	for _, l := range links {
		if l.AddedBy == userID {
			if err := s.leaveAccount(ctx, l); err != nil {
				return err
			}
		}
	}
	return nil
}

// leaveAccount is endAccount from the hub's side: the service is told, when it
// can be. An entry it keeps is refused here from now on.
func (s *Server) leaveAccount(ctx context.Context, l AccountLink) error {
	if err := s.endAccount(ctx, l); err != nil {
		return err
	}
	key, err := s.accountKey(ctx)
	if err != nil {
		return err
	}
	if err := s.callAccountService(ctx, l.Service, key, l.ID, http.MethodDelete, "/v1/hub", nil, nil); err != nil && !errors.Is(err, errOffAccount) {
		s.logf("telling %s that the hub left the account of %s: %v", l.Service, l.Email, err)
	}
	return nil
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.poolAdmin(r); err != nil {
		return err
	}
	links, err := s.Store.AccountLinks(r.Context())
	if err != nil {
		return err
	}
	tokens, err := s.Store.AccountTokens(r.Context(), "")
	if err != nil {
		return err
	}
	out := make([]hubapi.HubAccount, len(links))
	for i, l := range links {
		out[i] = hubapi.HubAccount{ID: l.ID, Service: l.Service, Email: l.Email, Name: l.Name, CreatedAt: l.CreatedAt}
		for _, t := range tokens {
			if t.LinkID == l.ID {
				out[i].Computers++
			}
		}
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) error {
	u, err := s.poolAdmin(r)
	if err != nil {
		return err
	}
	l, err := s.Store.AccountLink(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := s.leaveAccount(context.WithoutCancel(r.Context()), l); err != nil {
		return err
	}
	s.logf("%s took the hub off the account of %s", cmpOr(u.Email, u.ID), l.Email)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---------------------------------------------------------------- asking who may still use it

// accountTokenReady refuses an account's token while the hub, just started,
// hasn't asked yet whether its computer may still use it.
func (s *Server) accountTokenReady(ctx context.Context, t PoolToken) error {
	if !s.accountsChecking.Load() {
		return nil
	}
	of, err := s.Store.IsAccountToken(ctx, t.ID)
	if err != nil || !of {
		return err
	}
	return httpError{http.StatusServiceUnavailable, "the hub just started, and is asking AgentBox Connect which computers may use it: try again in a moment"}
}

// WatchAccounts asks each account's service, now and every accountsEvery,
// which computers may use the hub, and ends the tokens of the others: what the
// hub missed while it was off, or couldn't be reached. Until the first answer,
// or accountsFirstWait, no account's token is taken. A service that doesn't
// answer ends nothing: the hub goes on as it was, and asks again.
func (s *Server) WatchAccounts(ctx context.Context) {
	s.accountsChecking.Store(true)
	go func() {
		first, cancel := context.WithTimeout(ctx, accountsFirstWait)
		err := s.checkAccounts(first)
		cancel()
		s.accountsChecking.Store(false)
		for {
			wait := accountsEvery
			if err != nil {
				s.logf("asking AgentBox Connect which computers may use the hub: %v", err)
				wait = accountsRetry
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			err = s.checkAccounts(ctx)
		}
	}()
}

func (s *Server) checkAccounts(ctx context.Context) error {
	links, err := s.Store.AccountLinks(ctx)
	if err != nil {
		return err
	}
	errs := make([]error, len(links))
	var wg sync.WaitGroup
	for i, l := range links {
		wg.Go(func() { errs[i] = s.checkAccount(ctx, l) })
	}
	wg.Wait()
	// Tokens left by an account whose end was cut short.
	tokens, err := s.Store.AccountTokens(ctx, "")
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, t := range tokens {
		if _, err := s.Store.AccountLink(ctx, t.LinkID); errors.Is(err, ErrNotFound) {
			errs = append(errs, s.endAccountToken(ctx, t, "its account is gone"))
		}
	}
	return errors.Join(errs...)
}

func (s *Server) checkAccount(ctx context.Context, l AccountLink) error {
	key, err := s.accountKey(ctx)
	if err != nil {
		return err
	}
	// Listed before asking: the service knew every computer that has a token by
	// now, so one it doesn't name has left. One that gets its token meanwhile is
	// for the next time. No clock comes into it, as one that steps back would
	// let a computer that left stay.
	tokens, err := s.Store.AccountTokens(ctx, l.ID)
	if err != nil {
		return err
	}
	var got struct {
		Computers *[]struct {
			ID string `json:"id"`
		} `json:"computers"`
	}
	err = s.callAccountService(ctx, l.Service, key, l.ID, http.MethodGet, "/v1/hub/computers", nil, &got)
	if errors.Is(err, errOffAccount) {
		return s.endAccount(ctx, l)
	}
	if err != nil {
		return err
	}
	if got.Computers == nil {
		return fmt.Errorf("%s didn't say which computers there are", l.Service)
	}
	for _, t := range tokens {
		if slices.ContainsFunc(*got.Computers, func(c struct {
			ID string `json:"id"`
		}) bool {
			return c.ID == t.DeviceID
		}) {
			continue
		}
		if err := s.endAccountToken(ctx, t, "it left the account of "+l.Email); err != nil {
			return err
		}
	}
	return nil
}
