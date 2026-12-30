package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"agentbox/internal/skills"
	"agentbox/internal/state"
)

// Org skills: the skills a Claude Team or Enterprise organization provisions,
// which claude.ai and Claude Code get from it (skills.OrgClient says how they
// are found). Claude Code inside an agent can't fetch them itself, so AgentBox
// does, per Claude account, and installs them beside the stored skills into
// every agent and lead running Claude Code on that account. They are the
// organization's: read-only here, never stored among the user's, and gone from
// an agent when the organization drops them. The daemon keeps only the list it
// last showed, for when Anthropic can't be reached.

const (
	// orgSkillsFresh is how long a fetch is used before asking again; a
	// stale one is still used while the next is fetched in the background.
	orgSkillsFresh = 30 * time.Minute
	// orgSkillsRetry is how long an account whose fetch failed has none,
	// before it is tried again.
	orgSkillsRetry = 10 * time.Minute
)

// orgSkillCache holds each token's org skills, by the token's hash: an
// account renamed keeps them, and two accounts on one token share them. It is
// the process's, not a Manager's, since Managers are copied.
var orgCache = &orgSkillCache{entries: map[string]*orgSkillEntry{}}

type orgSkillCache struct {
	mu      sync.Mutex
	entries map[string]*orgSkillEntry
}

func (c *orgSkillCache) entry(token string) *orgSkillEntry {
	sum := sha256.Sum256([]byte(token))
	key := hex.EncodeToString(sum[:])
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil {
		e = &orgSkillEntry{}
		c.entries[key] = e
	}
	return e
}

type orgSkillEntry struct {
	mu      sync.Mutex
	skills  []skills.OrgSkill
	digest  string
	at      time.Time
	ok      bool
	fetched chan struct{} // closed as the fetch under way ends; nil when none is
	begun   int           // fetches begun, and the newest whose answer is in (take)
	taken   int
	late    bool // somebody didn't wait for the first fetch, and has none of it
}

// FetchOrgSkills, when set, replaces the call to Anthropic: tests set it.
var FetchOrgSkills = func(ctx context.Context, token string) ([]skills.OrgSkill, error) {
	return skills.OrgClient{}.OrgSkills(ctx, token)
}

// OrgSkills is the org skills of a Claude account ("" for the default one),
// or none when it has no token, no organization with skills, or they can't be
// fetched. The first ask for an account waits for Anthropic (bounded by ctx);
// later ones answer from what was fetched, fetching again in the background
// once it is old.
func (m *Manager) OrgSkills(ctx context.Context, account string) []skills.OrgSkill {
	token, err := m.Creds.ClaudeToken(account)
	if err != nil || token == "" {
		return nil
	}
	e := orgCache.entry(token)
	e.mu.Lock()
	defer e.mu.Unlock()
	first, age := e.at.IsZero(), time.Since(e.at)
	if !first && (e.ok && age < orgSkillsFresh || !e.ok && age < orgSkillsRetry) {
		return e.skills
	}
	if e.fetched == nil {
		e.fetched = make(chan struct{})
		go m.refreshOrgSkills(e, token, e.begin())
	}
	if first {
		// One that ctx doesn't wait for is installed as it comes
		// (refreshOrgSkills).
		fetched := e.fetched
		e.mu.Unlock()
		select {
		case <-fetched:
		case <-ctx.Done():
		}
		e.mu.Lock()
		e.late = e.late || e.at.IsZero()
	}
	return e.skills
}

// ListOrgSkills fetches an account's org skills for the list the app shows, and
// says why when it can't. The daemon keeps what it last answered
// (internal/daemon/orgskills.go), so it is asked again only when that is old.
func (m *Manager) ListOrgSkills(ctx context.Context, account string) ([]skills.OrgSkill, error) {
	token, err := m.Creds.ClaudeToken(account)
	if err != nil || token == "" {
		return nil, err
	}
	e := orgCache.entry(token)
	e.mu.Lock()
	fetch := e.begin()
	e.mu.Unlock()
	list, err := FetchOrgSkills(ctx, token)
	e.mu.Lock()
	first := e.at.IsZero()
	// An agent that didn't wait for the first fetch (OrgSkills) has none of
	// them; this one ending first, that fetch finds nothing changed.
	changed := e.take(fetch, list, err) && (!first || e.late)
	if err == nil {
		list = e.skills // or a newer fetch's
	}
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if changed {
		go func() { _ = m.RewriteSkills(context.WithoutCancel(ctx), "") }()
	}
	return list, nil
}

// begin numbers a fetch, for take. The caller holds mu.
func (e *orgSkillEntry) begin() int {
	e.begun++
	return e.begun
}

// take is store for the fetch begin numbered: one that began before another
// whose answer is in already is older than it, and is left out.
func (e *orgSkillEntry) take(fetch int, list []skills.OrgSkill, err error) bool {
	if fetch < e.taken {
		return false
	}
	if err == nil {
		e.taken = fetch
	}
	return e.store(list, err)
}

// store records a fetch. A failure keeps what an earlier fetch found: a
// network blip mustn't take an organization's skills out of every agent.
// It reports whether the skills changed.
func (e *orgSkillEntry) store(list []skills.OrgSkill, err error) bool {
	e.at = time.Now()
	e.ok = err == nil
	if err != nil {
		return false
	}
	d := orgDigest(list)
	changed := d != e.digest
	e.skills, e.digest = list, d
	return changed
}

// orgSkillsTimeout bounds a fetch nobody waits for.
const orgSkillsTimeout = time.Minute

// refreshOrgSkills fetches an entry and, when the organization's skills
// changed from what was installed, installs them again wherever they go.
func (m *Manager) refreshOrgSkills(e *orgSkillEntry, token string, fetch int) {
	ctx, cancel := context.WithTimeout(context.Background(), orgSkillsTimeout)
	defer cancel()
	list, err := FetchOrgSkills(ctx, token)
	e.mu.Lock()
	first := e.at.IsZero()
	changed := e.take(fetch, list, err) && (!first || e.late)
	close(e.fetched)
	e.fetched = nil
	e.mu.Unlock()
	if changed {
		_ = m.RewriteSkills(context.Background(), "")
	}
}

func orgDigest(list []skills.OrgSkill) string {
	h := sha256.New()
	for _, sk := range list {
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00%d\x00", sk.ID, sk.Name, len(sk.Files))
		for _, f := range sk.Files {
			_, _ = fmt.Fprintf(h, "%s\x00%o\x00%d\x00", f.Path, f.Mode, len(f.Content))
			_, _ = h.Write(f.Content)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// orgSkillsWait bounds how long installing skills waits for a first fetch:
// starting an agent, or opening a project's chat, mustn't hang on Anthropic.
// Offline that fetch takes a whole DNS timeout, about ten seconds.
const orgSkillsWait = 3 * time.Second

// AgentOrgSkills is the org skills an agent or lead gets: its Claude
// account's, when it runs Claude Code.
func (m *Manager) AgentOrgSkills(ctx context.Context, a state.Agent) []skills.OrgSkill {
	if a.AI != "claude" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, orgSkillsWait)
	defer cancel()
	return m.OrgSkills(ctx, a.ClaudeAccount)
}

// withOrgSkills adds an agent's org skills to the stored ones it gets. A
// stored skill of the same name wins: it is the one the user chose here.
func (m *Manager) withOrgSkills(ctx context.Context, a state.Agent, list []skills.Installed) []skills.Installed {
	org := m.AgentOrgSkills(ctx, a)
	if len(org) == 0 {
		return list
	}
	taken := map[string]bool{}
	for _, sk := range list {
		taken[sk.Name] = true
	}
	for _, sk := range org {
		if !taken[sk.Name] {
			taken[sk.Name] = true
			list = append(list, skills.Installed{Name: sk.Name, Files: sk.Files})
		}
	}
	return list
}
