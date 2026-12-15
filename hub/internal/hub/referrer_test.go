package hub

import (
	"net/http"
	"strings"
	"testing"

	"agentbox/hubapi"
)

// Under "no-referrer" a browser posts a page's forms and fetches with
// "Origin: null", which sameOrigin rightly refuses: the hub's own pages then
// failed with "this request came from another site". Pages must say
// "same-origin": no referrer reaches other sites, and the origin stays real.
func TestPagesReferrerPolicyKeepsOwnOrigin(t *testing.T) {
	h := newTestHub(t)
	for _, path := range []string{"/hub/", hubapi.PathSetupPage, hubapi.PathApprovePage, "/hub/connect"} {
		resp, body := send(t, h.browser(""), "GET", h.http.URL+path)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s: %d", path, resp.StatusCode)
			continue
		}
		if got := resp.Header.Get("Referrer-Policy"); got != "same-origin" {
			t.Errorf("GET %s: Referrer-Policy header %q", path, got)
		}
		lower := strings.ToLower(body)
		if strings.Contains(lower, "no-referrer") || strings.Contains(lower, `name="referrer"`) {
			t.Errorf("GET %s: the page sets its own referrer policy, which would make its forms' Origin null", path)
		}
	}
}

// "Origin: null" is what a no-referrer page sends; it is not the hub's origin
// and stays refused on the forms and fetches the pages make.
func TestNullOriginIsRefused(t *testing.T) {
	h, _ := newEntraHub(t)
	owner := h.claim()
	for _, path := range []string{"/hub/auth/entra/link", "/hub/auth/entra/unlink", "/hub/session"} {
		if resp, _ := send(t, h.browser(owner), "POST", h.http.URL+path, "Origin", "null"); resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s with Origin: null: %d, want 403", path, resp.StatusCode)
		}
	}
}
