package hub

import (
	_ "embed"
	"html/template"
	"net/http"
)

// The pages a browser reaches through the hub's Connect API: approving a
// device's sign-in, approving a computer's link code, and signing in to the
// hub first when the browser isn't. They look like the hub's own (style.html)
// and post plain forms back to the hub, checked as coming from its pages.

//go:embed connect.html
var connectHTML string

var connectTemplate = template.Must(template.Must(template.New("connect").Parse(connectHTML)).Parse(styleHTML))

type connectPageData struct {
	Page    string // signin, authorize, done, link, linked, account, accountdone or error
	User    string // who is signed in
	Device  string // authorize: the device asking; link: the computer
	Back    string // authorize: where the sign-in goes back to
	Params  map[string]string
	Code    string // done: the code to copy; link: the user code
	Next    string // signin: where to come back to
	Claimed bool
	Entra   bool
	GitHub  bool
	Denied  bool
	// account and accountdone: the account asking, its service's host, the
	// computer it asked from, and what to post back.
	Account, Service, Computer string
	Error                      string
	Version                    string
}

func (s *Server) connectPage(w http.ResponseWriter, r *http.Request, status int, d connectPageData) {
	d.Entra, d.GitHub, d.Version = s.Entra != nil, s.GitHub != nil, s.Version
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := connectTemplate.Execute(w, d); err != nil {
		s.logf("connect page %s: %v", d.Page, err)
	}
}
