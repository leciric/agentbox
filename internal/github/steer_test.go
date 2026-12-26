package github

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Comments are read with the pull requests asked for by number, in the same
// request, with what a steering comment is judged by.
func TestWatchReadsComments(t *testing.T) {
	var query string
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		query = string(b)
		_, _ = w.Write([]byte(`{"data":{"repository":{"open":{"nodes":[]},"pr9":{"number":9,"state":"OPEN","commits":{"nodes":[]},
			"comments":{"nodes":[
				{"fullDatabaseId":"2","url":"u2","body":"late","createdAt":"2026-12-24T12:00:00Z","lastEditedAt":"2026-12-24T12:01:00Z","author":{"__typename":"User","login":"alice","databaseId":1001}},
				{"fullDatabaseId":"1","url":"u1","body":"by a bot","createdAt":"2026-12-24T10:00:00Z","author":{"__typename":"Bot","login":"ci"}}]},
			"reviews":{"nodes":[{"fullDatabaseId":"7","url":"r7","body":"","state":"PENDING","createdAt":"2026-12-24T11:00:00Z","author":null,
				"comments":{"nodes":[{"fullDatabaseId":"3","url":"l3","path":"a.go","line":4,"body":"here","state":"PENDING","createdAt":"2026-12-24T11:00:00Z","viewerDidAuthor":true,"author":null}]}}]}}}}}`))
	}))
	defer stub.Close()
	c := Client{Token: "tok", BaseURL: stub.URL}
	repo := Repo{Owner: "acme", Name: "hello"}
	w, err := c.WatchRepository(context.Background(), repo, []int{9}, WatchOptions{Comments: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(query, "...talk") != 1 || w.At.IsZero() {
		t.Errorf("at %v, query = %s", w.At, query)
	}
	got := w.Asked[9].Comments
	if len(got) != 3 || got[0].Key != "comment:1" || got[0].Person || got[1].Key != "line:3" || got[1].Path != "a.go" || !got[1].Hidden || !got[1].Mine || got[1].Person ||
		got[2].AuthorID != 1001 || !got[2].Person || !got[2].Edited {
		t.Errorf("comments = %+v", got)
	}
	for _, opts := range []WatchOptions{{}, {Comments: true}} {
		numbers := []int{9}
		if opts.Comments {
			numbers = nil // GitHub refuses a fragment nothing uses
		}
		if _, err := c.WatchRepository(context.Background(), repo, numbers, opts); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(query, "talk") {
			t.Errorf("%+v asked for comments: %s", opts, query)
		}
	}
}

// Comments has reviews and their comments on the diff with the conversation,
// in the order they were written.
func TestCommentsReadsReviews(t *testing.T) {
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/hello/issues/9/comments":
			_, _ = w.Write([]byte(`[{"id":1,"body":"hi","created_at":"2026-12-24T12:00:00Z","user":{"login":"a"}}]`))
		case "/repos/acme/hello/pulls/9/reviews":
			_, _ = w.Write([]byte(`[{"id":2,"body":"fix it","state":"CHANGES_REQUESTED","submitted_at":"2026-12-24T11:00:00Z","user":{"login":"b"}},
				{"id":3,"body":"","state":"COMMENTED","submitted_at":"2026-12-24T11:00:00Z"},{"id":4,"body":"draft","state":"PENDING"}]`))
		case "/repos/acme/hello/pulls/9/comments":
			_, _ = w.Write([]byte(`[{"id":5,"body":"here","path":"a.go","line":4,"created_at":"2026-12-24T10:00:00Z","user":{"login":"b"}}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer stub.Close()
	got, err := Client{BaseURL: stub.URL}.Comments(context.Background(), Repo{Owner: "acme", Name: "hello"}, 9)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Path != "a.go" || got[1].Review != "changes_requested" || got[2].Body != "hi" {
		t.Errorf("comments = %+v", got)
	}
}
