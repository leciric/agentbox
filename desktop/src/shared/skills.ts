import type * as T from './api.ts';

// Finding a skill while a message is typed: the composer's / and $ menus, the
// desktop's and the phone app's. A skill is found by its name first, then its
// title, then its description, as in T3 Code (providerSkillSearch.ts), and a
// picked one goes into the message as `$name`, which the daemon turns into
// what the chat's AI tool runs (internal/chat/skills.go).

// skillTitle is a skill's name as words: review-pr is "Review Pr".
export function skillTitle(name: string): string {
  return name
    .split(/[\s:_-]+/)
    .filter(Boolean)
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
    .join(' ');
}

// scoreMatch ranks one field against a query, lower being better: the whole
// field, its start, the start of one of its words, anywhere in it, or (for
// names) its letters in order. null is no match.
function scoreMatch(value: string, query: string, base: number, fuzzy: boolean): number | null {
  if (!value) return null;
  if (value === query) return base;
  if (value.startsWith(query)) return base + 2;
  if (new RegExp(`(^|[\\s/_:-])${query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}`).test(value)) return base + 4;
  if (value.includes(query)) return base + 6;
  if (fuzzy) {
    let at = 0;
    for (const ch of query) {
      at = value.indexOf(ch, at);
      if (at < 0) return null;
      at++;
    }
    return base + 100;
  }
  return null;
}

export function scoreSkill(skill: Pick<T.Skill, 'name' | 'description'>, query: string): number | null {
  const scores = [
    scoreMatch(skill.name.toLowerCase(), query, 0, true),
    scoreMatch(skillTitle(skill.name).toLowerCase(), query, 1, false),
    scoreMatch(skill.description.toLowerCase(), query, 30, false),
  ].filter((score): score is number => score !== null);
  return scores.length === 0 ? null : Math.min(...scores);
}

// searchSkills is the skills a query finds, best first; all of them, by name,
// for an empty one. A leading $ or / is the trigger, not the query.
export function searchSkills<S extends Pick<T.Skill, 'name' | 'description'>>(skills: readonly S[], query: string, limit = Infinity): S[] {
  const q = query.trim().toLowerCase().replace(/^[$/]+/, '');
  if (!q) return [...skills].sort((a, b) => a.name.localeCompare(b.name)).slice(0, limit);
  return skills
    .map((skill) => ({ skill, score: scoreSkill(skill, q) }))
    .filter((it): it is { skill: S; score: number } => it.score !== null)
    .sort((a, b) => a.score - b.score || a.skill.name.localeCompare(b.skill.name))
    .slice(0, limit)
    .map((it) => it.skill);
}

// composerSkills is what the composer offers: the skills the chat's agent
// has (a project's list says so in active; AgentBox-wide's in enabled), and
// that a user may invoke.
export function composerSkills(skills: readonly T.Skill[] | undefined, perProject: boolean): T.Skill[] {
  return (skills ?? []).filter((s) => (perProject ? s.active : s.enabled) && s.userInvocable);
}

// skillMentionAt finds the $word the cursor is in, for the $ menu: a $ at the
// start or after whitespace, and what's typed after it so far.
export function skillMentionAt(text: string, cursor: number): { start: number; query: string } | undefined {
  const before = text.slice(0, cursor);
  const match = /(^|\s)\$([a-zA-Z0-9:_-]*)$/.exec(before);
  if (!match) return undefined;
  const after = text.slice(cursor);
  if (/^[a-zA-Z0-9:_-]/.test(after)) return undefined;
  return { start: before.length - match[2].length - 1, query: match[2] };
}
