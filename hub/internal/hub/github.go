package hub

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Sign in with GitHub: a user the owner added by email (users.go) signs in
// with a GitHub account that has that email, verified by GitHub. The email is
// the link, looked up each time: GitHub's verification is the trust
// boundary, as the tenant is for Microsoft (entra.go), and an account nobody
// added is refused; none is ever made. The owner, who has no email, signs in
// another way.

const (
	githubPath         = "/hub/auth/github"
	githubCallbackPath = githubPath + "/callback"
	githubCookie       = "agentbox_github_state"
	ephGitHub          = "github" // a sign-in waiting for the browser, by state
	githubFlowLifetime = 10 * time.Minute
)

// GitHub is the hub's GitHub OAuth app.
type GitHub struct {
	ClientID     string
	ClientSecret string
	// AuthURL, TokenURL and APIURL are GitHub's, unless set (tests).
	AuthURL, TokenURL, APIURL string
	// HTTP calls GitHub; a client with a timeout when nil.
	HTTP *http.Client
}

// NewGitHub checks an OAuth app's settings.
func NewGitHub(clientID, clientSecret string) (*GitHub, error) {
	if clientID == "" || clientSecret == "" {
		return nil, errors.New("sign in with GitHub needs the OAuth app's client ID and its secret")
	}
	return &GitHub{ClientID: clientID, ClientSecret: clientSecret}, nil
}

func (g *GitHub) client() *http.Client {
	if g.HTTP != nil {
		return g.HTTP
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (g *GitHub) authURL() string {
	return cmpOr(g.AuthURL, "https://github.com/login/oauth/authorize")
}
func (g *GitHub) tokenURL() string {
	return cmpOr(g.TokenURL, "https://github.com/login/oauth/access_token")
}
func (g *GitHub) apiURL() string {
	return strings.TrimRight(cmpOr(g.APIURL, "https://api.github.com"), "/")
}

// exchange swaps the code for an access token.
func (g *GitHub) exchange(ctx context.Context, code, verifier, redirectURI string) (string, error) {
	form := url.Values{"client_id": {g.ClientID}, "client_secret": {g.ClientSecret}, "code": {code},
		"redirect_uri": {redirectURI}, "code_verifier": {verifier}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.tokenURL(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := g.client().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out); err != nil {
		return "", fmt.Errorf("GitHub's token answer (%s): %w", res.Status, err)
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("GitHub gave no token: %s %s", out.Error, out.Description)
	}
	return out.AccessToken, nil
}

// verifiedEmails are the account's emails GitHub verified, the primary first.
func (g *GitHub) verifiedEmails(ctx context.Context, token string) ([]string, string, error) {
	get := func(path string, v any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.apiURL()+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/vnd.github+json")
		res, err := g.client().Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("GitHub answered %s for %s", res.Status, path)
		}
		return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(v)
	}
	var user struct {
		Login string `json:"login"`
	}
	if err := get("/user", &user); err != nil {
		return nil, "", err
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := get("/user/emails", &emails); err != nil {
		return nil, "", err
	}
	var out []string
	for _, e := range emails {
		if !e.Verified || e.Email == "" {
			continue
		}
		if e.Primary {
			out = append([]string{e.Email}, out...)
		} else {
			out = append(out, e.Email)
		}
	}
	return out, user.Login, nil
}

type githubFlow struct {
	Verifier string    `json:"verifier"`
	Next     string    `json:"next"`
	Label    string    `json:"label"`
	Expires  time.Time `json:"expires"`
}

func (s *Server) githubRoutes(mux *http.ServeMux) {
	if s.GitHub == nil {
		return
	}
	mux.HandleFunc("GET "+githubPath+"/login", s.githubLogin)
	mux.HandleFunc("GET "+githubCallbackPath, s.githubCallback)
}

// githubLogin sends a browser to GitHub to sign in.
func (s *Server) githubLogin(w http.ResponseWriter, r *http.Request) {
	next := r.URL.Query().Get("next")
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		next = "/hub/"
	}
	label := cleanLabel(r.URL.Query().Get("label"), 100)
	f := githubFlow{Verifier: newToken(""), Next: next, Label: cmpOr(label, "Browser"), Expires: time.Now().Add(githubFlowLifetime)}
	ctx := r.Context()
	if n, err := s.Store.CountEphemeral(ctx, ephGitHub, "", time.Now()); err != nil || n >= 1000 {
		s.githubPage(w, r, http.StatusTooManyRequests, "The hub can't start a sign-in right now: try again in a few minutes.")
		return
	}
	state := newToken("")
	if err := s.putEphemeral(ctx, ephGitHub, state, "", f, f.Expires); err != nil {
		s.logf("sign in with GitHub: %v", err)
		s.githubPage(w, r, http.StatusServiceUnavailable, "The hub can't start a sign-in right now: try again in a moment.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: githubCookie, Value: state, Path: githubPath, MaxAge: int(githubFlowLifetime / time.Second),
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
	challenge := sha256.Sum256([]byte(f.Verifier))
	q := url.Values{
		"client_id":             {s.GitHub.ClientID},
		"redirect_uri":          {s.baseURL(r) + githubCallbackPath},
		"scope":                 {"read:user user:email"},
		"state":                 {state},
		"allow_signup":          {"false"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	http.Redirect(w, r, s.GitHub.authURL()+"?"+q.Encode(), http.StatusSeeOther)
}

func (s *Server) githubCallback(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: githubCookie, Value: "", Path: githubPath, MaxAge: -1, HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
	q := r.URL.Query()
	state := q.Get("state")
	c, err := r.Cookie(githubCookie)
	if state == "" || err != nil || c.Value != state {
		s.githubPage(w, r, http.StatusBadRequest, "This sign-in didn't start in this browser, or it took too long: start it again.")
		return
	}
	ctx := r.Context()
	flow, err := getEphemeral[githubFlow](ctx, s.Store, ephGitHub, state, true)
	if err != nil || time.Now().After(flow.v.Expires) {
		s.githubPage(w, r, http.StatusBadRequest, "This sign-in took too long, or the hub restarted: start it again.")
		return
	}
	f := flow.v
	if e := q.Get("error"); e != "" {
		s.githubPage(w, r, http.StatusUnauthorized, "GitHub didn't sign you in: "+firstLine(cmpOr(q.Get("error_description"), e))+".")
		return
	}
	token, err := s.GitHub.exchange(ctx, q.Get("code"), f.Verifier, s.baseURL(r)+githubCallbackPath)
	if err != nil {
		s.logf("sign in with GitHub: %v", err)
		s.githubPage(w, r, http.StatusBadGateway, "GitHub didn't finish the sign-in: try again.")
		return
	}
	emails, login, err := s.GitHub.verifiedEmails(ctx, token)
	if err != nil {
		s.logf("sign in with GitHub: %v", err)
		s.githubPage(w, r, http.StatusBadGateway, "The hub couldn't read your GitHub account's emails: try again.")
		return
	}
	var u User
	for _, email := range emails {
		if u, err = s.Store.UserByEmail(ctx, strings.ToLower(email)); err == nil {
			break
		}
	}
	if u.ID == "" {
		s.logf("sign in with GitHub refused for %s from %s: no verified email of it was added", login, s.clientIP(r))
		s.githubPage(w, r, http.StatusForbidden, fmt.Sprintf("No verified email of the GitHub account %s has been added to this hub: ask its owner to add your email.", login))
		return
	}
	sess, tok, err := s.newSession(ctx, u, f.Label)
	if err != nil {
		s.githubPage(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	setCookie(w, r, tok, sess.ExpiresAt)
	s.logf("%s signed in with GitHub (%s) from %s (%s)", cmpOr(u.Email, u.ID), login, s.clientIP(r), f.Label)
	http.Redirect(w, r, f.Next, http.StatusSeeOther)
}

// githubPage tells the browser why it wasn't signed in.
func (s *Server) githubPage(w http.ResponseWriter, r *http.Request, status int, msg string) {
	d := s.pageData(r, "entra")
	d.Error, d.Provider = msg, "GitHub"
	s.renderPage(w, status, d)
}
