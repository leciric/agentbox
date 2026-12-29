package state

import (
	"context"
	"fmt"
	"strings"

	"agentbox/internal/redact"
	"agentbox/internal/trace"
)

// Restoring a past agent makes a live agent of the same name (agent.Create
// with Restore), which AddAgent refuses while a past agent has the name, and
// whose failure removes whatever chat its name has. So the past agent and its
// conversation are held aside first, under a name no agent can have
// (RestoringName), and either handed to the restored agent (FinishRestore) or
// put back (UndoRestore). A daemon that stopped in between sorts it out as it
// starts (RecoverRestores).

// restoringSuffix marks a past agent held aside while it is restored: "~"
// is in no agent's name.
const restoringSuffix = "~restoring"

// RestoringName is the name a past agent is held under while it is restored.
func RestoringName(name string) string { return name + restoringSuffix }

// chatTables are the tables a conversation is filed in by agent name.
var chatTables = []string{"chat_items", "chats", "running_turns", "chat_reads"}

// HoldForRestore holds the past agent project/name, and its conversation,
// aside under RestoringName, and returns it as it was.
func (s *Store) HoldForRestore(ctx context.Context, project, name string) (ArchivedAgent, error) {
	past, err := s.ArchivedAgentByName(ctx, project, name)
	if err != nil {
		return ArchivedAgent{}, err
	}
	err = s.renameArchived(ctx, project, name, RestoringName(name), false)
	return past, err
}

// UndoRestore puts back a past agent HoldForRestore held aside, when its
// restore failed: whatever the failed restore left under its name goes first.
func (s *Store) UndoRestore(ctx context.Context, project, name string) error {
	return s.renameArchived(ctx, project, RestoringName(name), name, true)
}

// FinishRestore hands a past agent's conversation, held aside, to the live
// agent restored under its name, and forgets the past agent. The chat's
// settings are the past agent's, with no session — it lived in the machine
// that went — and handoff, what the new session is told of the
// conversation it continues.
func (s *Store) FinishRestore(ctx context.Context, project, name, handoff string) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	held := RestoringName(name)
	if err := moveChat(ctx, tx, project, held, name); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO chats (project, agent, handoff) VALUES (?, ?, ?)
		ON CONFLICT (project, agent) DO UPDATE SET session_id = '', session_cost = 0, handoff = excluded.handoff, idle_since = 0, idle_context = 0`, project, name, redact.Mask(handoff)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM archived_agents WHERE project = ? AND name = ?`, project, held); err != nil {
		return err
	}
	return tx.Commit()
}

// RecoverRestores finishes or undoes the restores a daemon that stopped left
// half done: a past agent held aside whose live agent exists hands it its
// chat, with no handoff, and one whose live agent doesn't is put back. It
// returns the names it put back or handed on, as project/name.
func (s *Store) RecoverRestores(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project, name FROM archived_agents WHERE name LIKE ?`, "%"+restoringSuffix)
	if err != nil {
		return nil, err
	}
	type held struct{ project, name string }
	var found []held
	for rows.Next() {
		var h held
		if err := rows.Scan(&h.project, &h.name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		found = append(found, h)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []string
	for _, h := range found {
		name := strings.TrimSuffix(h.name, restoringSuffix)
		// Run as the daemon starts, when no restore is under way: a live
		// agent of the name, however far it got, is the restored one, and
		// is handed its chat to be archived with should it be removed.
		if _, err = s.Agent(ctx, h.project, name); err == nil {
			err = s.FinishRestore(ctx, h.project, name, "")
		} else {
			err = s.UndoRestore(ctx, h.project, name)
		}
		if err != nil {
			return out, fmt.Errorf("recovering the restore of %s/%s: %w", h.project, name, err)
		}
		out = append(out, h.project+"/"+name)
	}
	return out, nil
}

// renameArchived files a past agent and its conversation under another
// name, in one transaction; clear first removes any conversation filed
// under that name.
func (s *Store) renameArchived(ctx context.Context, project, from, to string, clear bool) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE archived_agents SET name = ? WHERE project = ? AND name = ?`, to, project, from)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("past agent %s/%s: %w", project, from, ErrNotFound)
	}
	if clear {
		for _, table := range chatTables {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE project = ? AND agent = ?`, project, to); err != nil {
				return err
			}
		}
	}
	if err := moveChat(ctx, tx, project, from, to); err != nil {
		return err
	}
	return tx.Commit()
}

// moveChat files a conversation under another name. What the name already
// has is replaced: a chat's settings a create wrote, say.
func moveChat(ctx context.Context, tx *trace.Tx, project, from, to string) error {
	for _, table := range chatTables {
		var has int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM `+table+` WHERE project = ? AND agent = ?`, project, from).Scan(&has); err != nil {
			return err
		}
		if has == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE project = ? AND agent = ?`, project, to); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET agent = ? WHERE project = ? AND agent = ?`, to, project, from); err != nil {
			return err
		}
	}
	return nil
}
