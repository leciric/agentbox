package transfer

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agentbox/internal/gitrepo"
	"agentbox/internal/portable"
)

// One agent, moved to another AgentBox it is paired with (internal/daemon/
// movepeer.go): not a project's data but a live agent's, in the same archive
// format, encrypted the same way. It holds what the agent is (AgentMeta), its
// rows of state.db (agentTables), a git bundle of its branch, its work in
// progress and its checkpoints, and its AI tool's session, when one came
// along. The machine is made again on the other side, as for any import.

// Entries of an agent's archive.
const (
	agentMetaEntry    = "agent/meta"
	agentRecordsEntry = "agent/records"
	agentBundleEntry  = "agent/repo"
	agentSessionEntry = "agent/session"
)

// AgentMeta is what an agent's archive says about it.
type AgentMeta struct {
	// From is the AgentBox it comes from, by the name it goes by.
	From string `json:"from"`
	// Project and Name are the agent's there, and ID its own, which it keeps.
	Project string `json:"project"`
	Name    string `json:"name"`
	ID      string `json:"id"`
	Title   string `json:"title,omitempty"`
	AI      string `json:"ai"`
	// Interface is chat or cli.
	Interface    string    `json:"interface,omitempty"`
	Autonomous   bool      `json:"autonomous,omitempty"`
	FinishNotice string    `json:"finishNotice,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	// Branch is its branch, BaseRef and BaseCommit where it started, Head the
	// branch's commit and WIP the commit of its whole worktree on Head
	// (uncommitted changes and untracked files), all in the bundle.
	Branch     string `json:"branch"`
	BaseRef    string `json:"baseRef,omitempty"`
	BaseCommit string `json:"baseCommit"`
	Head       string `json:"head"`
	WIP        string `json:"wip"`
	// Refs are the bundle's other refs, its checkpoints, by their names
	// there (refs/agentbox/snapshots/<name>/…).
	Refs []string `json:"refs,omitempty"`
	// Files are the gitignored files that go with it, when its project sends
	// them off the computer, and NoFiles an agent made to have none. An
	// AgentBox from before them leaves both out.
	Files   []gitrepo.CarriedFile `json:"files,omitempty"`
	NoFiles bool                  `json:"noFiles,omitempty"`
	// Worktree is where its worktree was, which its session's files name.
	Worktree string `json:"worktree"`
	// SessionID is its AI tool's session, whose files are in the session
	// entry when they came along.
	SessionID string `json:"sessionId,omitempty"`
	// MidTurn says a turn was running when it was moved: it carries on.
	MidTurn bool `json:"midTurn,omitempty"`
}

// agentTables is which rows of state.db are one agent's, each where clause's
// ?s being its project and then its name: its conversation, timeline, memory
// events, checkpoints, tokens, reports, goal and task, questions, and what
// watches and reviews its pull request. Its secrets and connectors stay
// behind (they are the sending machine's), and so does its media, which is
// files.
var agentTables = []tableSpec{
	{table: "chats", where: agentOf, omit: []string{"account", "tool_accounts"}},
	{table: "chat_items", where: agentOf},
	{table: "agent_events", where: agentOf},
	{table: "events", where: agentOf},
	{table: "checkpoints", where: agentOf},
	{table: "token_usage", where: agentOf, omit: []string{"id"}},
	{table: "agent_reports", where: agentOf},
	{table: "agent_goals", where: agentOf},
	{table: "agent_tasks", where: agentOf},
	{table: "questions", where: agentOf},
	{table: "pr_watches", where: agentOf},
	{table: "pr_merge_when_green", where: agentOf},
	{table: "agent_reviews", where: agentOf},
	{table: "review_notes", where: agentOf, omit: []string{"id"}},
	{table: "notifications", where: agentOf + " AND media_id = ''"},
	{table: "issue_agents", where: agentOf},
}

const agentOf = "project = ? AND agent = ?"

// AgentRows is the number of rows an agent's archive carried, by table.
type AgentRows map[string]int

// WriteAgent writes an agent's archive to out, encrypted with passphrase:
// meta, its rows here, the git bundle at bundle, and the directory session
// (its AI tool's session files, as they are under its home) when not "".
func (in Instance) WriteAgent(ctx context.Context, out io.Writer, meta AgentMeta, bundle, session, passphrase string) (AgentRows, error) {
	w, err := portable.NewWriter(in.Tmp)
	if err != nil {
		return nil, err
	}
	defer w.Discard()
	if _, err := w.AddJSON(portable.Entry{ID: agentMetaEntry, Kind: "agent", Path: "agent/meta.json", Items: 1}, meta); err != nil {
		return nil, err
	}
	ts := make([]tableRows, 0, len(agentTables))
	rows := AgentRows{}
	for _, spec := range agentTables {
		t, err := dumpWhere(ctx, in.Store.DB(), spec, meta.Project, meta.Name)
		if errors.Is(err, errNoTable) {
			continue // one this AgentBox no longer has
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", spec.table, err)
		}
		ts = append(ts, t)
		rows[spec.table] = len(t.Rows)
	}
	if _, err := w.AddJSON(portable.Entry{ID: agentRecordsEntry, Kind: "records", Path: "agent/records.json", Items: len(ts)}, tablesEntry{Tables: ts}); err != nil {
		return nil, err
	}
	if _, err := w.Add(portable.Entry{ID: agentBundleEntry, Kind: "bundle", Path: "agent/repo.bundle"}, "", func(out io.Writer) error {
		f, err := os.Open(bundle)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		_, err = io.Copy(out, f)
		return err
	}); err != nil {
		return nil, err
	}
	if session != "" {
		if _, err := w.Add(portable.Entry{ID: agentSessionEntry, Kind: "session", Path: "agent/session.tar"}, "", func(out io.Writer) error {
			return writeTar(out, session)
		}); err != nil {
			return nil, err
		}
	}
	_, err = w.Finish(out, in.Version, passphrase)
	return rows, err
}

// AgentArchive is an agent's archive as read: its meta, and where its bundle
// and session were put.
type AgentArchive struct {
	Meta AgentMeta
	// Bundle is the git bundle's path, and Session the directory its
	// session's files are in, laid out as under its home: "" when none came.
	Bundle  string
	Session string

	records importedTables
}

// ReadAgent opens the archive at path, encrypted with passphrase, and puts
// its bundle and session under dir.
func (in Instance) ReadAgent(path, passphrase, dir string) (AgentArchive, error) {
	var out AgentArchive
	r, err := portable.Open(path, passphrase, in.Tmp)
	if err != nil {
		return out, err
	}
	defer r.Close()
	m := r.Manifest
	if _, ok := m.Find(agentMetaEntry); !ok {
		return out, errors.New("this isn't an agent's archive")
	}
	if err := r.DecodeJSON(agentMetaEntry, &out.Meta); err != nil {
		return out, err
	}
	if err := r.DecodeJSON(agentRecordsEntry, &out.records); err != nil {
		return out, err
	}
	out.Bundle = filepath.Join(dir, "repo.bundle")
	if err := r.Extract(agentBundleEntry, out.Bundle); err != nil {
		return out, err
	}
	if _, ok := m.Find(agentSessionEntry); ok {
		rc, err := r.Open(agentSessionEntry)
		if err != nil {
			return out, err
		}
		out.Session = filepath.Join(dir, "session")
		err = readTar(rc, out.Session)
		_ = rc.Close()
		if err != nil {
			return out, fmt.Errorf("its session: %w", err)
		}
	}
	return out, nil
}

// ImportAgentRecords writes an archive's rows here, for the agent it is now:
// project/name with the id it kept, its checkpoints' refs under refs, which
// maps each of AgentMeta.Refs to the ref it was put on here. Its chat's row
// replaces what was made for it on arrival; the rest only adds.
func (in Instance) ImportAgentRecords(ctx context.Context, a AgentArchive, project, name string, refs map[string]string) (AgentRows, error) {
	rows := AgentRows{}
	err := in.inTx(ctx, false, func(tx execer) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM chats WHERE project = ? AND agent = ?`, project, name); err != nil {
			return err
		}
		rewrite := func(row map[string]any) bool {
			if _, ok := row["project"]; ok {
				row["project"] = project
			}
			if _, ok := row["agent"]; ok {
				row["agent"] = name
			}
			if id, ok := row["agent_id"].(string); ok && id != "" {
				row["agent_id"] = a.Meta.ID
			}
			if ref, ok := row["ref"].(string); ok {
				if to, ok := refs[ref]; ok {
					row["ref"] = to
				}
			}
			return true
		}
		for _, t := range a.records.Tables {
			if !isAgentTable(t.Table) {
				continue
			}
			var c Counts
			if err := merge(ctx, tx, t, rewrite, &c); errors.Is(err, errNoTable) {
				continue // the sender's AgentBox has a table this one doesn't
			} else if err != nil {
				return err
			}
			rows[t.Table] = c.Added
		}
		return nil
	})
	return rows, err
}

func isAgentTable(table string) bool {
	for _, spec := range agentTables {
		if spec.table == table {
			return true
		}
	}
	return false
}

// writeTar writes dir's directories and regular files to out.
func writeTar(out io.Writer, dir string) error {
	tw := tar.NewWriter(out)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == "." {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: filepath.ToSlash(rel) + "/", Mode: 0o700, ModTime: info.ModTime()})
		case !d.Type().IsRegular():
			return nil
		}
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: filepath.ToSlash(rel), Mode: 0o600, Size: info.Size(), ModTime: info.ModTime()}); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		_, err = io.CopyN(tw, f, info.Size())
		return err
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

// readTar puts what writeTar wrote under dir: directories and regular files
// only, and nothing outside dir.
func readTar(in io.Reader, dir string) error {
	tr := tar.NewReader(in)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.FromSlash(strings.TrimSuffix(h.Name, "/"))
		if name == "" || filepath.IsAbs(name) || !filepath.IsLocal(name) {
			return fmt.Errorf("%q isn't a path inside it", h.Name)
		}
		target := filepath.Join(dir, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, tr)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		}
	}
}
