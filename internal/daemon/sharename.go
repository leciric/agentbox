package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// What an AgentBox is called, on the AgentBoxes paired with it. Both sides of
// a pairing keep the name the other gave at pairing (SharePeer.Name on the
// owner, ShareRemote.Name on the peer), and each tells the other when it
// changes:
//
//   - A peer says its name in a header of every request it makes its owner
//     (headerShareName); the owner takes it up (sharePeerRenamed). On a
//     rename the peer makes one such request at once (shareNameChanged), and
//     an owner that was away learns it on the peer's next request.
//   - An owner says its name first thing on each event stream it serves
//     (shareNameEventType), and again on that stream when it is renamed. The
//     peer keeps it (remoteRenamed). An owner that was away is read on the
//     peer's next connection.
//
// Neither side has a name of its own for the other to override yet.

// headerShareName is a peer's name for itself, escaped (url.QueryEscape), on
// its requests to its owner.
const headerShareName = "X-AgentBox-Name"

// shareNameEventType is, on an owner's event stream, its name.
const shareNameEventType = "share.name"

type shareNameData struct {
	Name string `json:"name"`
}

func (s *Server) shareNameEvent(ctx context.Context) api.Event {
	data, _ := json.Marshal(shareNameData{Name: s.shareName(ctx)})
	return api.Event{Type: shareNameEventType, Time: time.Now(), Data: data}
}

// setShareName puts this AgentBox's name on a request to its owner.
func (s *Server) setShareName(ctx context.Context, h http.Header) {
	h.Set(headerShareName, url.QueryEscape(s.shareName(ctx)))
}

// shareNameChanged tells the AgentBoxes paired with this one its new name:
// the peers on their event streams, the owners with a request, and Connect
// on its next heartbeat's behalf at once.
func (s *Server) shareNameChanged(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	s.events.publish(shareNameEventType, shareNameData{Name: s.shareName(ctx)})
	for _, c := range s.remoteConns() {
		go func() {
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if resp, err := c.request(rctx, s.peering.remotes.client, http.MethodGet, "/v1/version", nil); err == nil {
				_ = resp.Body.Close()
			}
		}()
	}
	go s.connectHeartbeat(ctx)
}

// sharePeerRenamed is p, under the name its request says it has now.
func (s *Server) sharePeerRenamed(r *http.Request, p state.SharePeer) state.SharePeer {
	raw := r.Header.Get(headerShareName)
	if raw == "" {
		return p
	}
	name, err := url.QueryUnescape(raw)
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > state.MaxPhoneNameLen {
		name = string(r[:state.MaxPhoneNameLen])
	}
	if err != nil || name == "" || name == p.Name {
		return p
	}
	if s.store.SetSharePeerName(r.Context(), p.ID, name) != nil {
		return p
	}
	s.logf("share: %s (%s) is now called %s", p.Name, p.ID, name)
	p.Name = name
	s.publishShare(r.Context())
	return p
}

// remoteRenamed has c's owner's new name: kept, and the pairing run again
// under it (what is shown of the owner is named from c.r).
func (s *Server) remoteRenamed(ctx context.Context, c *remoteConn, data json.RawMessage) {
	var d shareNameData
	name := ""
	if json.Unmarshal(data, &d) == nil {
		name = strings.TrimSpace(d.Name)
	}
	if name == "" || name == c.r.Name || s.remoteConn(c.r.ID) != c {
		return
	}
	if s.store.SetShareRemoteName(ctx, c.r.ID, name) != nil {
		return
	}
	s.logf("share: %s is now called %s", c.r.Name, name)
	r := c.r
	r.Name = name
	s.runRemoteFrom(c.parent, r, c)
	s.publishShare(ctx)
	s.events.publish(api.EventProject, struct{}{})
}
