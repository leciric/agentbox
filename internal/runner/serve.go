//go:build linux

package runner

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/runnerapi"
)

func (r *runner) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(http.MethodGet+" "+runnerapi.PathInfo, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, r.info())
	})
	mux.HandleFunc(http.MethodPost+" "+runnerapi.PathSetup, r.serveSetup)
	mux.HandleFunc(http.MethodGet+" "+runnerapi.PathUsage, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, r.usage.usage())
	})
	mux.HandleFunc(http.MethodGet+" "+runnerapi.PathExec, r.serveExec)
	mux.HandleFunc(http.MethodGet+" "+runnerapi.PathFiles, r.serveRead)
	mux.HandleFunc(http.MethodPut+" "+runnerapi.PathFiles, r.serveWrite)
	mux.HandleFunc(http.MethodGet+" "+runnerapi.PathDial, r.serveDial)
	mux.HandleFunc(http.MethodGet+" "+runnerapi.PathListen, r.serveListen)
	mux.HandleFunc(http.MethodGet+" "+runnerapi.PathMux, r.serveMux)
	mux.HandleFunc(http.MethodPost+" "+runnerapi.PathPush, func(w http.ResponseWriter, req *http.Request) {
		p, err := r.pushWIP(req.Context())
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, p)
	})
	mux.HandleFunc(http.MethodPost+" "+runnerapi.PathRelease, func(w http.ResponseWriter, req *http.Request) {
		// The push happens here, so the daemon knows what was saved before
		// the pod goes; Run's own push after it finds nothing new.
		p, err := r.pushWIP(req.Context())
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		// Said before answering: its daemon ends the placement once it has
		// the answer, but the tunnel may drop first (this runner exiting
		// before that end reaches the hub), and a runner that said nothing
		// is recorded as vanished.
		r.leaving(hubapi.PoolLeftReleased, p.Pushed || r.everPushed())
		writeJSON(w, http.StatusOK, p)
		r.release.Do(func() { close(r.released) })
	})
	mux.HandleFunc(http.MethodPost+" "+runnerapi.PathRestore, func(w http.ResponseWriter, req *http.Request) {
		var in runnerapi.Restore
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		p, err := r.restore(req.Context(), in)
		switch {
		case errors.Is(err, errNotSetUp):
			fail(w, http.StatusConflict, err.Error())
		case err != nil:
			fail(w, http.StatusInternalServerError, err.Error())
		default:
			writeJSON(w, http.StatusOK, p)
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		// The daemon reads the usage on a timer whether anyone works in the
		// pod or not: that is no sign of life, or a runner would never idle.
		if req.URL.Path != runnerapi.PathUsage {
			r.touch()
		}
		w.Header().Set(runnerapi.HeaderRunner, r.cfg.Version)
		mux.ServeHTTP(w, req)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// fail answers an error in the shape the daemon and the hub use.
func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, struct {
		Error string `json:"error"`
	}{msg})
}

func (r *runner) info() runnerapi.Info {
	r.mu.Lock()
	defer r.mu.Unlock()
	info := runnerapi.Info{
		Version:         r.cfg.Version,
		Hostname:        r.cfg.Hostname,
		Arch:            runtime.GOARCH,
		Node:            r.cfg.Node,
		Workspace:       r.cfg.Workspace,
		Branch:          r.claim.Request.Branch,
		Ready:           r.setup != nil,
		Detach:          true,
		Encrypted:       r.identity != nil,
		Head:            r.head,
		Restored:        r.restored,
		SessionRestored: r.sessionRestored,
		IdleSince:       time.Unix(0, r.lastActive.Load()).UTC().Format(time.RFC3339),
	}
	return info
}

func (r *runner) serveSetup(w http.ResponseWriter, req *http.Request) {
	var s runnerapi.Setup
	if err := json.NewDecoder(io.LimitReader(req.Body, 32<<20)).Decode(&s); err != nil {
		fail(w, http.StatusBadRequest, "a setup in JSON: "+err.Error())
		return
	}
	r.mu.Lock()
	done := r.setup != nil
	r.mu.Unlock()
	if done {
		fail(w, http.StatusConflict, "this runner is set up already")
		return
	}
	// What to clone is the placement's: the daemon can't point a runner it
	// was handed at another repository.
	want := r.claim.Request
	if s.Repo != want.Repo || s.Branch != want.Branch {
		fail(w, http.StatusBadRequest, fmt.Sprintf("this runner was claimed for %s on %s", want.Branch, want.Repo))
		return
	}
	if s.User.Name == "" {
		fail(w, http.StatusBadRequest, "the setup has no user")
		return
	}
	head, restored, err := r.doSetup(req.Context(), s)
	if err != nil {
		r.logf("setup: %v", err)
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	// The chat starts once the setup answers: the session it resumes is
	// back by then, or it starts a new one, as it did before sessions
	// came back.
	session, err := r.restoreSession(req.Context(), s)
	if err != nil {
		r.logf("not bringing session %s back: %v", s.Session, err)
	} else if session {
		r.logf("brought session %s back from the hub", s.Session)
	}
	r.mu.Lock()
	r.setup, r.head, r.restored, r.sessionRestored = &s, head, restored, session
	r.mu.Unlock()
	r.logf("set up: %s at %s%s", s.Branch, short(head), map[bool]string{true: ", its work in progress restored"}[restored])
	writeJSON(w, http.StatusOK, r.info())
}

func (r *runner) doSetup(ctx context.Context, s runnerapi.Setup) (head string, restored bool, err error) {
	if err := os.MkdirAll(r.cfg.SecretsDir, 0o711); err != nil {
		return "", false, err
	}
	// The agent's user follows the links into it to files of its own, and
	// lists nothing.
	if err := os.Chmod(r.cfg.SecretsDir, 0o711); err != nil {
		return "", false, err
	}
	if err := ensureUser(s.User); err != nil {
		return "", false, err
	}
	for _, f := range s.Files {
		if err := r.writeFile(f.Path, f.Content, s.User.UID, s.User.GID, os.FileMode(f.Mode)); err != nil {
			return "", false, fmt.Errorf("%s: %w", f.Path, err)
		}
	}
	if s.GitToken != "" {
		if err := os.WriteFile(r.gitTokenPath(), []byte(s.GitToken), 0o600); err != nil {
			return "", false, err
		}
	}
	return r.clone(ctx, s)
}

func (r *runner) gitTokenPath() string { return filepath.Join(r.cfg.SecretsDir, "git-token") }

// ensureUser makes the agent's user in a pod that runs as root and doesn't
// have it. Not as root — a runner under test — it uses whoever it runs as.
func ensureUser(u runnerapi.User) error {
	if os.Geteuid() != 0 {
		return nil
	}
	if _, err := user.Lookup(u.Name); err != nil {
		if err := addUser(u); err != nil {
			return err
		}
	}
	return writeSudoers(sudoersDir, u.Name)
}

// sudoersDir is where writeSudoers puts the agent's rule; a variable for tests.
var sudoersDir = "/etc/sudoers.d"

// writeSudoers gives the agent's user passwordless sudo, as personalise.sh
// does on Incus: the pod is one agent's, so root in it is the agent's too.
func writeSudoers(dir, name string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	path := filepath.Join(dir, "90-agentbox")
	tmp := filepath.Join(dir, ".90-agentbox.tmp") // sudo skips names with a dot
	if err := os.WriteFile(tmp, []byte(name+" ALL=(ALL) NOPASSWD:ALL\n"), 0o440); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func addUser(u runnerapi.User) error {
	if _, err := user.LookupGroupId(strconv.Itoa(u.GID)); err != nil {
		if out, err := exec.Command("groupadd", "-g", strconv.Itoa(u.GID), u.Name).CombinedOutput(); err != nil {
			return fmt.Errorf("groupadd: %v: %s", err, strings.TrimSpace(string(out)))
		}
	}
	out, err := exec.Command("useradd", "-m", "-u", strconv.Itoa(u.UID), "-g", strconv.Itoa(u.GID), "-s", "/bin/bash", u.Name).CombinedOutput()
	if err != nil {
		return fmt.Errorf("useradd: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// writeFile writes content to path, owned by uid:gid with mode, making its
// directories. What only its owner may read goes to the tmpfs, and path links
// to it: credentials, tokens and secrets stay in the pod's memory.
func (r *runner) writeFile(path string, content []byte, uid, gid int, mode os.FileMode) error {
	if !filepath.IsAbs(path) {
		return errors.New("the path isn't absolute")
	}
	path = filepath.Clean(path)
	if err := mkdirOwned(filepath.Dir(path), uid, gid); err != nil {
		return err
	}
	target := path
	secret := mode.Perm()&0o077 == 0 && !strings.HasPrefix(path, r.cfg.SecretsDir+"/")
	if secret {
		sum := sha256.Sum256([]byte(path))
		target = filepath.Join(r.cfg.SecretsDir, hex.EncodeToString(sum[:8])+"-"+filepath.Base(path))
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, content, mode.Perm()); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode.Perm()); err != nil { // past the umask
		return err
	}
	chown(tmp, uid, gid)
	if err := os.Rename(tmp, target); err != nil {
		return err
	}
	if !secret {
		return nil
	}
	if cur, err := os.Readlink(path); err == nil && cur == target {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Symlink(target, path); err != nil {
		return err
	}
	_ = os.Lchown(path, uid, gid)
	return nil
}

// mkdirOwned makes dir and its missing parents, owned by uid:gid as an
// agent's home and what is under it should be.
func mkdirOwned(dir string, uid, gid int) error {
	var missing []string
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil || d == "/" || d == "." {
			break
		}
		missing = append(missing, d)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, d := range missing {
		chown(d, uid, gid)
	}
	return nil
}

// chown changes owners as root; a runner under test owns what it writes.
func chown(path string, uid, gid int) {
	if os.Geteuid() == 0 {
		_ = os.Chown(path, uid, gid)
	}
}

func (r *runner) serveRead(w http.ResponseWriter, req *http.Request) {
	path := req.URL.Query().Get("path")
	if !filepath.IsAbs(path) {
		fail(w, http.StatusBadRequest, "path must be absolute")
		return
	}
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		fail(w, http.StatusNotFound, path+" isn't there")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.URL.Query().Get("dir") == "1" {
		if !fi.IsDir() {
			fail(w, http.StatusBadRequest, path+" isn't a directory")
			return
		}
		w.Header().Set("Content-Type", "application/x-tar")
		w.WriteHeader(http.StatusOK)
		if err := writeTar(w, path); err != nil {
			r.logf("sending %s: %v", path, err)
		}
		return
	}
	if fi.IsDir() {
		fail(w, http.StatusBadRequest, path+" is a directory: ask for it with dir=1")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	w.Header().Set("X-Mode", strconv.FormatUint(uint64(fi.Mode().Perm()), 8))
	_, _ = io.Copy(w, f)
}

// writeTar writes what is under dir as a tar stream, its names relative to
// dir.
func writeTar(w io.Writer, dir string) error {
	tw := tar.NewWriter(w)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		if fi.Mode()&fs.ModeSymlink != 0 {
			if link, err = os.Readlink(path); err != nil {
				return err
			}
		}
		hdr, err := tar.FileInfoHeader(fi, link)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		hdr.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

func (r *runner) serveWrite(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	path := q.Get("path")
	if !filepath.IsAbs(path) {
		fail(w, http.StatusBadRequest, "path must be absolute")
		return
	}
	mode, err := strconv.ParseUint(q.Get("mode"), 8, 32)
	if err != nil {
		fail(w, http.StatusBadRequest, "mode must be octal, like 0644")
		return
	}
	uid, err1 := strconv.Atoi(q.Get("uid"))
	gid, err2 := strconv.Atoi(q.Get("gid"))
	if err1 != nil || err2 != nil {
		fail(w, http.StatusBadRequest, "uid and gid must be numbers")
		return
	}
	content, err := io.ReadAll(io.LimitReader(req.Body, 1<<30))
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := r.writeFile(path, content, uid, gid, os.FileMode(mode)); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}
