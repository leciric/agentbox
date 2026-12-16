// Package gitlabtest is a fake GitLab, over httptest: the slice of REST API
// v4 that internal/gitlab reads and writes, with state that writes change,
// for tests of the client and of the daemon's forge layer.
package gitlabtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MR is a merge request the fake holds.
type MR struct {
	IID          int
	Title        string
	Description  string
	State        string // opened, closed, merged
	Source       string
	Target       string
	SHA          string
	Draft        bool
	Labels       []string
	Author       string
	UpdatedAt    time.Time
	MergedAt     *time.Time
	MergeStatus  string // detailed_merge_status; "" is mergeable
	HasConflicts bool
	Pipeline     *Pipeline
	Notes        []Note
	Squashed     bool
	// Commits are the commits on its branch, for the commit lookup.
	Commits []string
	// Files are its diffs.
	Files []File
}

// Pipeline is a merge request's head pipeline.
type Pipeline struct {
	ID     int64
	Status string
	Jobs   []Job
}

// Job is one of a pipeline's jobs.
type Job struct {
	Name, Status string
	AllowFailure bool
}

// Note is a comment; System notes are GitLab's own.
type Note struct {
	ID     int64
	Body   string
	Author string
	System bool
}

// File is one changed file.
type File struct{ OldPath, NewPath, Diff string }

// Issue is an issue the fake holds.
type Issue struct {
	IID    int
	Title  string
	Body   string
	Labels []string
	Notes  []Note
}

// Label is a project label.
type Label struct{ Name, Color string }

// Server is the fake. Token is the only token it accepts; Project is the
// one project path it knows (like group/sub/app), and AccessLevel the
// token's role in it.
type Server struct {
	*httptest.Server
	mu            sync.Mutex
	Token         string
	Username      string
	Project       string
	DefaultBranch string
	AccessLevel   int
	SquashOption  string
	MRs           map[int]*MR
	Issues        []*Issue
	ProjectLabels []Label
	// Uploads are the names of the files uploaded, in order.
	Uploads []string
	// Requests counts requests by "METHOD path".
	Requests map[string]int
	nextID   int64
}

// New starts a fake with one project and no merge requests.
func New(project string) *Server {
	s := &Server{
		Token: "glpat-test", Username: "agent", Project: project, DefaultBranch: "main",
		AccessLevel: 30, SquashOption: "default_off", MRs: map[int]*MR{}, Requests: map[string]int{},
		nextID: 1000,
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// API is the root to give gitlab.Client as BaseURL.
func (s *Server) API() string { return s.URL + "/api/v4" }

// Add puts a merge request in, filling in what's left out.
func (s *Server) Add(mr *MR) *MR {
	s.mu.Lock()
	defer s.mu.Unlock()
	if mr.IID == 0 {
		mr.IID = len(s.MRs) + 1
	}
	if mr.State == "" {
		mr.State = "opened"
	}
	if mr.Target == "" {
		mr.Target = s.DefaultBranch
	}
	if mr.UpdatedAt.IsZero() {
		mr.UpdatedAt = time.Date(2026, 12, 1, 0, 0, mr.IID, 0, time.UTC)
	}
	if mr.Author == "" {
		mr.Author = s.Username
	}
	s.MRs[mr.IID] = mr
	return mr
}

// MR returns a merge request by iid, under the lock.
func (s *Server) MR(iid int) MR {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *s.MRs[iid]
}

func (s *Server) id() int64 { s.nextID++; return s.nextID }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) webURL(kind string, iid int) string {
	return fmt.Sprintf("%s/%s/-/%s/%d", s.URL, s.Project, kind, iid)
}

func (s *Server) mrJSON(mr *MR, full bool) map[string]any {
	out := map[string]any{
		"iid": mr.IID, "title": mr.Title, "description": mr.Description, "state": mr.State,
		"web_url": s.webURL("merge_requests", mr.IID), "draft": mr.Draft || strings.HasPrefix(mr.Title, "Draft: "),
		"source_branch": mr.Source, "target_branch": mr.Target, "sha": mr.SHA,
		"labels": append([]string{}, mr.Labels...), "author": map[string]any{"username": mr.Author, "avatar_url": "https://avatars/" + mr.Author},
		"updated_at": mr.UpdatedAt, "merged_at": mr.MergedAt, "has_conflicts": mr.HasConflicts,
		"detailed_merge_status": firstOf(mr.MergeStatus, "mergeable"), "user_notes_count": countUserNotes(mr.Notes),
	}
	if full {
		out["changes_count"] = strconv.Itoa(len(mr.Files))
		if mr.Pipeline != nil {
			out["head_pipeline"] = map[string]any{"id": mr.Pipeline.ID, "status": mr.Pipeline.Status, "web_url": fmt.Sprintf("%s/%s/-/pipelines/%d", s.URL, s.Project, mr.Pipeline.ID)}
		}
	}
	return out
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func countUserNotes(notes []Note) int {
	n := 0
	for _, note := range notes {
		if !note.System {
			n++
		}
	}
	return n
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := r.URL.EscapedPath()
	s.Requests[r.Method+" "+path]++
	if r.Header.Get("Authorization") != "Bearer "+s.Token {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"message": "401 Unauthorized"})
		return
	}
	rest, ok := strings.CutPrefix(path, "/api/v4")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if rest == "/user" {
		writeJSON(w, http.StatusOK, map[string]any{"username": s.Username})
		return
	}
	prefix := "/projects/" + url.PathEscape(s.Project)
	tail, ok := strings.CutPrefix(rest, prefix)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"message": "404 Project Not Found"})
		return
	}
	parts := strings.Split(strings.Trim(tail, "/"), "/")
	if tail == "" {
		parts = nil
	}
	q := r.URL.Query()
	switch {
	case len(parts) == 0:
		writeJSON(w, http.StatusOK, map[string]any{
			"default_branch": s.DefaultBranch, "merge_method": "merge", "squash_option": s.SquashOption,
			"permissions": map[string]any{"project_access": map[string]any{"access_level": s.AccessLevel}, "group_access": nil},
		})
	case parts[0] == "labels":
		out := []map[string]any{}
		for _, l := range s.ProjectLabels {
			out = append(out, map[string]any{"name": l.Name, "color": "#" + l.Color})
		}
		writeJSON(w, http.StatusOK, out)
	case parts[0] == "merge_requests" && len(parts) == 1 && r.Method == http.MethodGet:
		s.listMRs(w, q)
	case parts[0] == "merge_requests" && len(parts) == 1 && r.Method == http.MethodPost:
		s.createMR(w, r)
	case parts[0] == "merge_requests":
		s.oneMR(w, r, parts[1:])
	case parts[0] == "pipelines" && len(parts) == 3 && parts[2] == "jobs":
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		for _, mr := range s.MRs {
			if mr.Pipeline != nil && mr.Pipeline.ID == id {
				out := []map[string]any{}
				for i, j := range mr.Pipeline.Jobs {
					out = append(out, map[string]any{"name": j.Name, "status": j.Status, "allow_failure": j.AllowFailure, "web_url": fmt.Sprintf("%s/%s/-/jobs/%d", s.URL, s.Project, int(id)*100+i)})
				}
				writeJSON(w, http.StatusOK, out)
				return
			}
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"message": "404 Not found"})
	case parts[0] == "repository" && len(parts) == 4 && parts[1] == "commits" && parts[3] == "merge_requests":
		found := false
		out := []map[string]any{}
		for _, mr := range s.sorted() {
			for _, c := range append([]string{mr.SHA}, mr.Commits...) {
				if c == parts[2] {
					found = true
					out = append(out, s.mrJSON(mr, false))
					break
				}
			}
		}
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]any{"message": "404 Commit Not Found"})
			return
		}
		writeJSON(w, http.StatusOK, out)
	case parts[0] == "uploads" && r.Method == http.MethodPost:
		file, header, err := r.FormFile("file")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "file is missing"})
			return
		}
		_ = file.Close()
		s.Uploads = append(s.Uploads, header.Filename)
		u := fmt.Sprintf("/uploads/%032d/%s", len(s.Uploads), header.Filename)
		writeJSON(w, http.StatusCreated, map[string]any{"url": u, "markdown": "![" + header.Filename + "](" + u + ")"})
	case parts[0] == "issues" && len(parts) == 1 && r.Method == http.MethodGet:
		out := []map[string]any{}
		for _, is := range s.Issues {
			if l := q.Get("labels"); l != "" && !contains(is.Labels, l) {
				continue
			}
			out = append(out, s.issueJSON(is))
		}
		writeJSON(w, http.StatusOK, out)
	case parts[0] == "issues" && len(parts) >= 2 && r.Method == http.MethodGet:
		iid, _ := strconv.Atoi(parts[1])
		if iid < 1 || iid > len(s.Issues) {
			writeJSON(w, http.StatusNotFound, map[string]any{"message": "404 Not found"})
			return
		}
		is := s.Issues[iid-1]
		if len(parts) == 2 {
			writeJSON(w, http.StatusOK, s.issueJSON(is))
			return
		}
		out := []map[string]any{}
		for _, n := range is.Notes {
			out = append(out, map[string]any{"id": n.ID, "body": n.Body, "system": n.System, "author": map[string]any{"username": n.Author}, "created_at": time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)})
		}
		writeJSON(w, http.StatusOK, out)
	case parts[0] == "issues" && r.Method == http.MethodPost:
		var body struct{ Title, Description, Labels string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		is := &Issue{IID: len(s.Issues) + 1, Title: body.Title, Body: body.Description}
		if body.Labels != "" {
			is.Labels = strings.Split(body.Labels, ",")
		}
		s.Issues = append(s.Issues, is)
		writeJSON(w, http.StatusCreated, s.issueJSON(is))
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"message": "404 Not found"})
	}
}

func (s *Server) issueJSON(is *Issue) map[string]any {
	return map[string]any{"iid": is.IID, "title": is.Title, "description": is.Body, "state": "opened", "web_url": s.webURL("issues", is.IID),
		"labels": append([]string{}, is.Labels...), "author": map[string]any{"username": s.Username}, "updated_at": time.Now(),
		"user_notes_count": countUserNotes(is.Notes)}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func (s *Server) sorted() []*MR {
	list := make([]*MR, 0, len(s.MRs))
	for _, mr := range s.MRs {
		list = append(list, mr)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].UpdatedAt.After(list[j].UpdatedAt) })
	return list
}

func (s *Server) listMRs(w http.ResponseWriter, q url.Values) {
	state := q.Get("state")
	per, _ := strconv.Atoi(q.Get("per_page"))
	page, _ := strconv.Atoi(q.Get("page"))
	if per == 0 {
		per = 20
	}
	if page == 0 {
		page = 1
	}
	var matched []map[string]any
	for _, mr := range s.sorted() {
		if state != "" && state != "all" && mr.State != state {
			continue
		}
		if b := q.Get("source_branch"); b != "" && mr.Source != b {
			continue
		}
		matched = append(matched, s.mrJSON(mr, false))
	}
	start := min((page-1)*per, len(matched))
	end := min(start+per, len(matched))
	w.Header().Set("RateLimit-Remaining", "1999")
	writeJSON(w, http.StatusOK, append([]map[string]any{}, matched[start:end]...))
}

func (s *Server) createMR(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SourceBranch string `json:"source_branch"`
		TargetBranch string `json:"target_branch"`
		Title        string `json:"title"`
		Description  string `json:"description"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	for _, mr := range s.MRs {
		if mr.Source == body.SourceBranch && mr.State == "opened" {
			writeJSON(w, http.StatusConflict, map[string]any{"message": []string{"Another open merge request already exists for this source branch: !" + strconv.Itoa(mr.IID)}})
			return
		}
	}
	if body.SourceBranch == "" || body.Title == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "title, source_branch are missing"})
		return
	}
	mr := &MR{IID: len(s.MRs) + 1, Title: body.Title, Description: body.Description, State: "opened",
		Source: body.SourceBranch, Target: body.TargetBranch, SHA: "sha-" + body.SourceBranch, Author: s.Username,
		UpdatedAt: time.Now()}
	s.MRs[mr.IID] = mr
	writeJSON(w, http.StatusCreated, s.mrJSON(mr, true))
}

func (s *Server) oneMR(w http.ResponseWriter, r *http.Request, parts []string) {
	iid, _ := strconv.Atoi(parts[0])
	mr := s.MRs[iid]
	if mr == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"message": "404 Not found"})
		return
	}
	switch {
	case len(parts) == 1 && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.mrJSON(mr, true))
	case len(parts) == 1 && r.Method == http.MethodPut:
		var body struct {
			Labels *string `json:"labels"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Labels != nil {
			mr.Labels = nil
			if *body.Labels != "" {
				mr.Labels = strings.Split(*body.Labels, ",")
			}
		}
		writeJSON(w, http.StatusOK, s.mrJSON(mr, true))
	case parts[1] == "merge" && r.Method == http.MethodPut:
		if s.AccessLevel < 30 {
			writeJSON(w, http.StatusForbidden, map[string]any{"message": "403 Forbidden"})
			return
		}
		if mr.State != "opened" || mr.HasConflicts || (mr.Pipeline != nil && mr.Pipeline.Status != "success") {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"message": "405 Method Not Allowed"})
			return
		}
		var body struct {
			Squash bool `json:"squash"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		now := time.Now()
		mr.State, mr.MergedAt, mr.Squashed = "merged", &now, body.Squash
		writeJSON(w, http.StatusOK, s.mrJSON(mr, true))
	case parts[1] == "notes" && r.Method == http.MethodGet:
		out := []map[string]any{}
		for _, n := range mr.Notes {
			out = append(out, map[string]any{"id": n.ID, "body": n.Body, "system": n.System, "author": map[string]any{"username": n.Author}, "created_at": time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)})
		}
		writeJSON(w, http.StatusOK, out)
	case parts[1] == "notes" && r.Method == http.MethodPost:
		var body struct{ Body string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		n := Note{ID: s.id(), Body: body.Body, Author: s.Username}
		mr.Notes = append(mr.Notes, n)
		writeJSON(w, http.StatusCreated, map[string]any{"id": n.ID, "body": n.Body, "author": map[string]any{"username": n.Author}, "created_at": time.Now()})
	case parts[1] == "diffs":
		out := []map[string]any{}
		for _, f := range mr.Files {
			out = append(out, map[string]any{"old_path": f.OldPath, "new_path": f.NewPath, "diff": f.Diff,
				"new_file": f.OldPath == "", "deleted_file": f.NewPath == "", "renamed_file": f.OldPath != "" && f.NewPath != "" && f.OldPath != f.NewPath})
		}
		writeJSON(w, http.StatusOK, out)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"message": "404 Not found"})
	}
}
