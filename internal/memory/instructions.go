package memory

import "context"

// The lead's standing instructions: what the user told a project's chat to
// always (or never) do about how it works — "always merge my PRs", "one agent
// at a time", "use the work account". A search finds a memory only when
// something asks for it, and an instruction has to be followed on the turn
// nobody thought to ask, so every live one is rendered into the lead's brief
// (brief.LeadData.Instructions) instead. Superseding or resolving one is how
// it leaves that section, as it leaves every listing.
//
// They are the lead's, not the agents': a rule every agent should follow is
// a note (package notes), and a fact about the project is a plain memory. So
// an agent's context leaves them out (context.go).

// MaxInstructions is how many a lead's brief carries. The brief is resent
// with every model call, and a user who has given more than this many is
// better served by the newest and the most important than by all of them;
// the rest stay searchable.
const MaxInstructions = 10

// Instructions are the live instructions a project's lead follows — the
// project's own and those for every project (Global) — the most important
// first, then the newest, at most MaxInstructions of them. More reports how
// many were left out.
func (s *Store) Instructions(ctx context.Context, project string) (shown []Memory, more int, err error) {
	if err := requireProject(project); err != nil {
		return nil, 0, err
	}
	all, err := s.queryMemories(ctx, `WHERE m.project IN (?, ?) AND m.kind = ? AND `+live+
		` ORDER BY `+standingSQL+` DESC, max(m.created_at, m.updated_at) DESC, m.rowid DESC`,
		project, Global, KindInstruction)
	if err != nil {
		return nil, 0, err
	}
	if len(all) > MaxInstructions {
		return all[:MaxInstructions], len(all) - MaxInstructions, nil
	}
	return all, 0, nil
}
