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

// The hub's own pages, which a browser reaches from a setup link or a
// pairing's approval: they work without the web app, so a hub run with no
// flags has them. Each is the same page with a different part shown; what
// they do, they do with the JSON API, as any client would.

//go:embed pages.html
var pagesHTML string

var pagesTemplate = template.Must(template.New("page").Parse(pagesHTML))

type pageData struct {
	Page      string // home, setup, approve, connect, pool or entra
	SignedIn  bool
	Claimed   bool
	Passwords bool
	Code      string // approve: the code in the link
	Next      string // connect: where to go once this browser is approved
	User      string
	Version   string
	// Owner is set for the hub's owner, who manages its agent pool; URL is
	// the hub's address, for the commands the pool's section shows.
	Owner bool
	URL   string
	// Entra is set when the hub signs in with Microsoft; EntraLinked when
	// the signed-in user linked their account, EntraUser its name.
	Entra       bool
	EntraLinked bool
	EntraUser   string
	Error       string // entra: why the sign-in failed
}

func (s *Server) pages(mux *http.ServeMux) {
	page := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			d := s.pageData(r, name)
			if name == "pool" && !d.Owner {
				// The pool's graph is the owner's alone: anyone else is sent
				// to the home page, which tells them what they can do.
				if !d.SignedIn {
					http.Redirect(w, r, "/hub/", http.StatusSeeOther)
				} else {
					http.NotFound(w, r)
				}
				return
			}
			s.renderPage(w, http.StatusOK, d)
		}
	}
	mux.HandleFunc("GET /hub/{$}", page("home"))
	mux.HandleFunc("GET "+hubapi.PathSetupPage, page("setup"))
	mux.HandleFunc("GET "+hubapi.PathApprovePage, page("approve"))
	mux.HandleFunc("GET /hub/connect", page("connect"))
	mux.HandleFunc("GET /hub/pool", page("pool"))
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
		owner, err := s.Store.Owner(ctx)
		d.Owner = err == nil && owner.ID == u.ID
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
	s.mu.Lock()
	p := s.pairings[code]
	s.mu.Unlock()
	if p == nil {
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
