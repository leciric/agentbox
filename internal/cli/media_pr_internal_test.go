package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPRArtifact(t *testing.T) {
	var put map[string]string
	var putPath, uploadQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		switch {
		case r.Method == "POST" && r.URL.Path == "/user-attachments/assets":
			uploadQuery = r.URL.RawQuery
			_, _ = io.Copy(io.Discard, r.Body)
			_, _ = w.Write([]byte(`{"url":"https://github.com/user-attachments/assets/abc"}`))
		case r.Method == "PUT":
			putPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&put)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	tg := prTarget{Owner: "o", Repo: "r", Number: 7, RepoID: 42, Token: "tok", API: srv.URL, Uploads: srv.URL, HTTP: srv.Client()}
	open := func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("png")), nil }
	var warns []string
	md, err := tg.renderArtifact(context.Background(), "Proof", []prAsset{
		{Name: "shot", Kind: "screenshot", Mime: "image/png", Size: 3, Open: open},
		{Name: "huge", Kind: "screenshot", Mime: "image/png", Size: 11 << 20, Open: open},
		{Name: "report", Kind: "report", Mime: "text/html", Size: 3, Open: open},
		{Name: "summary", Kind: "note", Text: "all good"},
	}, func(m string) { warns = append(warns, m) })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Proof", "![shot](https://github.com/user-attachments/assets/abc)", "over GitHub's 10 MiB", "can't be uploaded", "all good"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	if len(warns) != 2 || !strings.Contains(uploadQuery, "repository_id=42") || !strings.Contains(uploadQuery, "content_type=image%2Fpng") {
		t.Errorf("warns %v, query %q", warns, uploadQuery)
	}
	created, err := tg.put(context.Background(), "agentbox-proof", md, "deadbeef")
	if err != nil || !created || putPath != "/repos/o/r/pulls/7/artifacts/agentbox-proof" || put["commit_oid"] != "deadbeef" || put["type"] != "generic" {
		t.Errorf("put: %v %v %q %v", created, err, putPath, put)
	}
	if _, err := tg.renderArtifact(context.Background(), "P", []prAsset{{Name: "x", Kind: "report", Mime: "text/html"}}, func(string) {}); err == nil {
		t.Error("expected an error when nothing uploads")
	}
}

func TestArtifactName(t *testing.T) {
	for n, ok := range map[string]bool{"agentbox-proof": true, "a": true, "My proof 1": true, "-x": false, "x-": false, "a/b": false, "": false} {
		if artifactNameRE.MatchString(n) != ok {
			t.Errorf("%q: want %v", n, ok)
		}
	}
}
