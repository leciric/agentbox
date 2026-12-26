package daemon

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// "Ready to review" is ordered by risk (reviewrisk.go) or by finish, newest
// first, as the user last chose from any client: one setting, so the phone
// and the desktop walk the same queue. Its lists are the review routes
// (reviewList) and the Work page's To review (writeWork).

// reviewOrder is the order a request for what's ready to review gets:
// ?order= when it says, else the one the user chose.
func (s *Server) reviewOrder(ctx context.Context, r *http.Request) (string, error) {
	switch order := r.URL.Query().Get("order"); order {
	case api.ReviewByRisk, api.ReviewNewest:
		return order, nil
	case "":
	default:
		return "", fmt.Errorf("order must be %q or %q, not %q", api.ReviewByRisk, api.ReviewNewest, order)
	}
	kept, err := s.store.Setting(ctx, state.SettingReviewOrder)
	if err != nil {
		return "", err
	}
	if kept == api.ReviewNewest {
		return api.ReviewNewest, nil
	}
	return api.ReviewByRisk, nil
}

// setReviewOrder is PUT /v1/review/order.
func (s *Server) setReviewOrder(w http.ResponseWriter, r *http.Request) error {
	var req api.ReviewOrderRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if req.Order != api.ReviewByRisk && req.Order != api.ReviewNewest {
		return fmt.Errorf("order must be %q or %q, not %q", api.ReviewByRisk, api.ReviewNewest, req.Order)
	}
	if err := s.store.SetSetting(r.Context(), state.SettingReviewOrder, req.Order); err != nil {
		return err
	}
	// Every project's list moved, on every client.
	s.events.publish(api.EventReview, struct{}{})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// compareRisk is the order by risk: the highest score first, and of two alike
// the one that finished last, then the ref, so the order is total.
func compareRisk(a, b api.ReviewItem) int {
	score := func(i api.ReviewItem) int {
		if i.Risk == nil {
			return 0
		}
		return i.Risk.Score
	}
	return cmp.Or(cmp.Compare(score(b), score(a)), b.FinishedAt.Compare(a.FinishedAt), cmp.Compare(a.Ref, b.Ref))
}

// servedCursor is the ?cursor= of a list by risk: the agents the pages before
// it gave. By time a cursor is a place, "older than this", since a finish
// keeps its time. A rank doesn't keep: checks fail or a review comes in
// between two pages, and after a place in the ranking whatever rose past it
// is never shown, and whatever sank below it is shown twice. The next page is
// instead the riskiest of what wasn't given yet, as it ranks now, so each
// agent is given once whatever moved. It says which order it is of, so a page
// asked for as the user switches goes on in the order its list began in.
//
// It grows with the pages read, eight characters an agent; what waits for
// review is a few dozen.
type servedCursor map[string]bool

const (
	servedPrefix  = "risk:"
	servedHashLen = 6 // bytes, eight characters in base64
)

func servedHash(ref string) string {
	sum := sha256.Sum256([]byte(ref))
	return base64.RawURLEncoding.EncodeToString(sum[:servedHashLen])
}

// parseServed reads a cursor; ok is false when it isn't one of these.
func parseServed(cursor string) (servedCursor, bool) {
	hashes, ok := strings.CutPrefix(cursor, servedPrefix)
	size := base64.RawURLEncoding.EncodedLen(servedHashLen)
	if !ok || hashes == "" || len(hashes)%size != 0 {
		return nil, false
	}
	out := servedCursor{}
	for h := range slices.Chunk([]byte(hashes), size) {
		out[string(h)] = true
	}
	return out, true
}

func (c servedCursor) has(ref string) bool { return c[servedHash(ref)] }

// next is the cursor after a page of refs.
func (c servedCursor) next(refs []string) string {
	all := make([]string, 0, len(c)+len(refs))
	for h := range c {
		all = append(all, h)
	}
	slices.Sort(all)
	for _, ref := range refs {
		all = append(all, servedHash(ref))
	}
	return servedPrefix + strings.Join(all, "")
}

// pageByRisk is a page of items by risk, item naming each one's review item:
// at most limit (0 is all) of those cursor's pages didn't give, and the
// cursor of the next page, "" when there is none.
func pageByRisk[E any](items []E, item func(E) api.ReviewItem, cursor string, limit int) ([]E, string, error) {
	var served servedCursor
	if cursor != "" {
		var ok bool
		if served, ok = parseServed(cursor); !ok {
			return nil, "", fmt.Errorf("cursor %q isn't one this list gave", cursor)
		}
		items = slices.DeleteFunc(items, func(e E) bool { return served.has(item(e).Ref) })
	}
	slices.SortStableFunc(items, func(a, b E) int { return compareRisk(item(a), item(b)) })
	if limit == 0 || len(items) <= limit {
		return items, "", nil
	}
	items = items[:limit]
	refs := make([]string, len(items))
	for i, e := range items {
		refs[i] = item(e).Ref
	}
	return items, served.next(refs), nil
}

// orderOfCursor is the order a page goes on in: its cursor's, or order for a
// first page.
func orderOfCursor(cursor, order string) string {
	switch {
	case cursor == "":
		return order
	case strings.HasPrefix(cursor, servedPrefix):
		return api.ReviewByRisk
	}
	return api.ReviewNewest
}
