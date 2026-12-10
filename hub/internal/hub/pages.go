package hub

import (
	_ "embed"
	"errors"
	"html/template"
	"net/http"
	"strings"
	"time"

	"agentbox/hubapi"
)

// The hub's own pages: a console for the signed-in (an overview, the
// environments and devices, and for the hub's owner the agent pool and its
// secrets), and the pages a browser reaches from a setup link or a pairing's
// approval. They work without the web app, so a hub run with no flags has
// them. Each is the same template with a different part shown; what they do,
// they do with the JSON API, as any client would. style.html is the look,
// shared with mcp.html; there is no build step, and the pages fetch nothing
// from anywhere else.

//go:embed pages.html
var pagesHTML string

//go:embed style.html
var styleHTML string

var pagesTemplate = template.Must(template.Must(template.New("page").Parse(pagesHTML)).Parse(styleHTML))

type pageData struct {
	Page      string // home, agents, pool, secrets, users, devices, environments, setup, approve, connect or entra
	SignedIn  bool
	Claimed   bool
	Passwords bool
	Code      string // approve: the code in the link
	Next      string // connect: where to go once this browser is approved
	User      string
	Version   string
	// Admin is set for the hub's admins (Server.admin), who manage its
	// agent pool and its users; Owner for the hub's owner, one of them. URL
	// is the hub's address, for the commands the secrets page shows.
	Admin bool
	Owner bool
	URL   string
	// Entra is set when the hub signs in with Microsoft; EntraLinked when
	// the signed-in user linked their account, EntraUser its name.
	Entra       bool
	EntraLinked bool
	EntraUser   string
	Error       string // entra: why the sign-in failed
	// phone: the phone app's request (phone.go), the device's name, the
	// account's machines it would reach, and why it can't go on.
	Phone         phoneRequest
	PhoneLabel    string
	PhoneMachines []string
	PhoneError    string
}

// Console is whether the page is drawn in the console's frame, with its
// navigation, rather than alone, centred, as signing in is.
func (d pageData) Console() bool {
	switch d.Page {
	case "setup", "connect", "entra", "phone":
		return false
	}
	return d.SignedIn
}

// Title is the page's name, ahead of the hub's in the browser's tab.
func (d pageData) Title() string {
	names := map[string]string{"agents": "Agents", "pool": "Pool graph", "secrets": "Secrets", "users": "Users", "devices": "Devices",
		"environments": "Environments", "approve": "Approve a device", "connect": "Connect", "setup": "Set up", "phone": "Sign in on your phone"}
	if d.Console() && d.Page == "home" {
		return "Overview · "
	}
	if n := names[d.Page]; n != "" {
		return n + " · "
	}
	return ""
}

// Host is the hub's address without its scheme, under its name.
func (d pageData) Host() string {
	h := d.URL
	if i := strings.Index(h, "://"); i >= 0 {
		h = h[i+3:]
	}
	return h
}

// Initial is the signed-in user's, for their avatar.
func (d pageData) Initial() string {
	for _, r := range d.User {
		return string(r)
	}
	return "?"
}

// Nav is the console's entry the page belongs to.
func (d pageData) Nav() string {
	if d.Page == "approve" {
		return "devices"
	}
	return d.Page
}

// adminPages are the hub's admins' alone; consolePages need a signed-in
// browser.
var (
	adminPages   = map[string]bool{"agents": true, "pool": true, "secrets": true, "users": true}
	consolePages = map[string]bool{"agents": true, "pool": true, "secrets": true, "users": true, "devices": true, "environments": true}
)

func (s *Server) pages(mux *http.ServeMux) {
	page := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			d := s.pageData(r, name)
			switch {
			case consolePages[name] && !d.SignedIn:
				// The home page tells them how to sign in.
				http.Redirect(w, r, "/hub/", http.StatusSeeOther)
				return
			case adminPages[name] && !d.Admin:
				http.NotFound(w, r)
				return
			}
			s.renderPage(w, http.StatusOK, d)
		}
	}
	mux.HandleFunc("GET /hub/{$}", page("home"))
	mux.HandleFunc("GET "+hubapi.PathSetupPage, page("setup"))
	mux.HandleFunc("GET "+hubapi.PathApprovePage, page("approve"))
	mux.HandleFunc("GET /hub/connect", page("connect"))
	for name := range consolePages {
		mux.HandleFunc("GET /hub/"+name, page(name))
	}
	mux.HandleFunc("GET /hub/qr.svg", s.qrImage)
	mux.HandleFunc("POST /hub/session", s.browserSession)
	s.entraRoutes(mux)
}

func (s *Server) pageData(r *http.Request, name string) pageData {
	ctx := r.Context()
	d := pageData{Page: name, Version: s.Version, Entra: s.Entra != nil}
	d.Claimed = s.claimed(ctx)
	if n, err := s.Store.CountPasswords(ctx); err == nil {
		d.Passwords = n > 0
	}
	if u, _, err := s.authenticate(r); err == nil {
		d.SignedIn, d.User = true, cmpOr(u.Email, u.Name)
		if owner, err := s.Store.Owner(ctx); err == nil {
			d.Owner, d.Admin = owner.ID == u.ID, s.isAdmin(u, owner)
		}
		if d.Entra {
			if l, err := s.Store.EntraLinkOf(ctx, u.ID); err == nil {
				d.EntraLinked, d.EntraUser = true, l.Username
			}
		}
	}
	d.URL = s.baseURL(r)
	switch name {
	case "approve":
		d.Code = normalizeCode(r.URL.Query().Get("code"))
	case "connect":
		d.Next = r.URL.Query().Get("next")
		if !strings.HasPrefix(d.Next, "/") || strings.HasPrefix(d.Next, "//") {
			d.Next = "/hub/"
		}
	}
	return d
}

func (s *Server) renderPage(w http.ResponseWriter, status int, d pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := pagesTemplate.Execute(w, d); err != nil {
		s.logf("page %s: %v", d.Page, err)
	}
}

// qrImage draws the QR code of a pending pairing's approval link, for the
// page a browser waits on while it's approved.
func (s *Server) qrImage(w http.ResponseWriter, r *http.Request) {
	code := normalizeCode(r.URL.Query().Get("code"))
	if _, err := s.Store.Ephemeral(r.Context(), ephPairing, code, time.Now()); err != nil {
		http.NotFound(w, r)
		return
	}
	rows, err := QR(s.baseURL(r) + hubapi.PathApprovePage + "?code=" + code)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(svgQR(rows)))
}

// browserSession keeps a device token a page got from an approved pairing in
// the session cookie, where the page's script can't read it any more.
func (s *Server) browserSession(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) { _ = writeJSON(w, status, hubapi.Error{Error: msg}) }
	if !sameOrigin(r) || r.Header.Get("Origin") == "" {
		fail(http.StatusForbidden, errOrigin.msg)
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	if !strings.HasPrefix(req.Token, sessionPrefix) {
		fail(http.StatusUnauthorized, errSignIn.msg)
		return
	}
	sess, err := s.Store.Session(r.Context(), hashToken(req.Token), time.Now())
	if errors.Is(err, ErrNotFound) {
		fail(http.StatusUnauthorized, errSignIn.msg)
		return
	} else if err != nil {
		fail(http.StatusInternalServerError, err.Error())
		return
	}
	setCookie(w, r, req.Token, sess.ExpiresAt)
	w.WriteHeader(http.StatusNoContent)
}
