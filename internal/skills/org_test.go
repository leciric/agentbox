package skills

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(content))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeAnthropic answers as Anthropic does for a token from claude setup-token:
// no profile (scope), the organization on count_tokens' header, and the
// listing and downloads under any organization in the path.
func fakeAnthropic(t *testing.T, listed []map[string]any, zips map[string][]byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/api/oauth/profile":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"type":"permission_error","details":{"error_code":"oauth_scope_insufficient"}}}`))
		case r.URL.Path == "/v1/messages/count_tokens":
			w.Header().Set("anthropic-organization-id", "org-1")
			_, _ = w.Write([]byte(`{"input_tokens":3}`))
		case r.URL.Path == "/api/oauth/organizations/org-1/skills/list-skills":
			if r.URL.Query().Get("include_wiggle_skills") != "true" || r.Header.Get("x-organization-uuid") != "org-1" {
				t.Errorf("listing asked as %s with org header %q", r.URL, r.Header.Get("x-organization-uuid"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"skills": listed})
		case strings.HasPrefix(r.URL.Path, "/api/oauth/organizations/org-1/skills/") && strings.HasSuffix(r.URL.Path, "/download"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/oauth/organizations/org-1/skills/"), "/download")
			z, ok := zips[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(z)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOrgSkillsKeepsTheOrganizationsOwnAndOnOnes(t *testing.T) {
	off := false
	listed := []map[string]any{
		{"id": "skill_1", "name": "release-notes", "description": "listed", "creator_type": "user", "partition_by": "organization", "updated_at": "2026-11-02T10:00:00.123456Z"},
		{"id": "skill_2", "name": "turned-off", "creator_type": "user", "partition_by": "organization", "enabled": off},
		{"id": "pdf", "name": "pdf", "creator_type": "anthropic", "partition_by": "workspace"},
		{"id": "skill_3", "name": "mine", "creator_type": "user", "partition_by": "account"},
		{"id": "skill_4", "name": "shared-one", "creator_type": "user", "partition_by": "organization", "is_shared": true},
		{"id": "skill_5", "name": "broken", "creator_type": "user", "partition_by": "organization"},
		{"id": "skill_6", "name": "model-only", "creator_type": "user", "partition_by": "organization", "user_invocable": false},
	}
	zips := map[string][]byte{
		"skill_1": zipOf(t, map[string]string{
			"release-notes/SKILL.md":         "---\nname: release-notes\ndescription: Write the release notes.\n---\nDo it.\n",
			"release-notes/templates/a.md":   "a",
			"elsewhere/not-this-skill/x.txt": "x",
		}),
		"skill_5": []byte("not a zip"),
		"skill_6": zipOf(t, map[string]string{"SKILL.md": "---\nname: model-only\ndescription: Only for the model.\n---\n"}),
	}
	srv := fakeAnthropic(t, listed, zips)
	got, err := OrgClient{Base: srv.URL}.OrgSkills(context.Background(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d skills, want release-notes and model-only: %+v", len(got), got)
	}
	rn := got[0]
	if rn.Name != "release-notes" || rn.Description != "Write the release notes." || !rn.UserInvocable || rn.UpdatedAt.IsZero() {
		t.Errorf("release-notes = %+v", rn)
	}
	var paths []string
	for _, f := range rn.Files {
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, ",") != "SKILL.md,templates/a.md" && strings.Join(paths, ",") != "templates/a.md,SKILL.md" {
		t.Errorf("files = %v, want SKILL.md and templates/a.md from its own folder", paths)
	}
	if got[1].Name != "model-only" || got[1].UserInvocable {
		t.Errorf("model-only = %+v, want it not user-invocable", got[1])
	}
}

func TestOrgSkillsUsesTheProfilesOrganizationWhenItMay(t *testing.T) {
	var counted bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/oauth/profile":
			_, _ = w.Write([]byte(`{"organization":{"uuid":"org-9"}}`))
		case "/v1/messages/count_tokens":
			counted = true
		case "/api/oauth/organizations/org-9/skills/list-skills":
			_, _ = w.Write([]byte(`{"skills":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	got, err := OrgClient{Base: srv.URL}.OrgSkills(context.Background(), "tok")
	if err != nil || len(got) != 0 || counted {
		t.Fatalf("got %v, %v (count_tokens asked: %v)", got, err, counted)
	}
}

func TestOrgSkillsFailsQuietlyForAnUnknownToken(t *testing.T) {
	srv := fakeAnthropic(t, nil, nil)
	if got, err := (OrgClient{Base: srv.URL}).OrgSkills(context.Background(), "other"); err == nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want an error and no skills", got, err)
	}
	if _, err := (OrgClient{Base: srv.URL}).OrgSkills(context.Background(), " "); err == nil {
		t.Fatal("an empty token was asked about")
	}
}

func TestUnzipFindsTheSkillsFolder(t *testing.T) {
	if _, err := Unzip(zipOf(t, map[string]string{"a/readme.md": "x"})); err == nil {
		t.Error("a zip with no SKILL.md was read")
	}
	files, err := Unzip(zipOf(t, map[string]string{"SKILL.md": "s", "a/SKILL.md": "nested", "../evil": "e", "b.txt": "b"}))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range files {
		got[f.Path] = string(f.Content)
	}
	if got["SKILL.md"] != "s" || got["b.txt"] != "b" || got["a/SKILL.md"] != "nested" || len(got) != 3 {
		t.Errorf("files = %v", got)
	}
}
