import type * as T from '../../shared/api';
import { skillTitle } from '../../shared/skills.ts';

// Skills in the app: the composer's slash menu and $ mentions, and the
// Settings pages that manage them. The search and the display names follow
// T3 Code's (providerSkillSearch.ts, inlineSkills.ts): a skill is found by its
// name first, then its title, then its description, and a picked skill goes
// into the message as `$name`, which the daemon turns into what the chat's AI
// tool runs (internal/chat/skills.go).

export * from '../../shared/skills.ts';

// ComposerSkill is one skill the composer offers: a stored one, or one from
// the chat's Claude organization (org).
export type ComposerSkill = Pick<T.Skill, 'name' | 'description'> & { org?: boolean };

// withOrgSkills adds the skills of the chat's Claude organization that a user
// may invoke to its stored ones. A stored skill of the same name is the one
// the agent has (internal/agent/orgskills.go), so it stays.
export function withOrgSkills(stored: readonly T.Skill[], org: readonly T.OrgSkill[] | undefined): ComposerSkill[] {
  const names = new Set(stored.map((s) => s.name));
  const extra = (org ?? []).filter((s) => s.userInvocable && !names.has(s.name)).map((s) => ({ name: s.name, description: s.description, org: true }));
  return [...stored, ...extra];
}

// frontmatter splits a SKILL.md into its frontmatter's top-level fields and
// the instructions after it, for the preview.
export function frontmatter(content: string): { fields: [string, string][]; body: string } {
  const match = /^﻿?---\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)/.exec(content);
  if (!match) return { fields: [], body: content };
  const fields: [string, string][] = [];
  const lines = match[1].split(/\r?\n/);
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const kv = /^([A-Za-z0-9_-]+):\s*(.*)$/.exec(line);
    if (!kv) continue;
    let value = kv[2].trim();
    const block: string[] = [];
    while (i + 1 < lines.length && (lines[i + 1] === '' || /^\s/.test(lines[i + 1]))) block.push(lines[++i].trim());
    if (/^[>|]/.test(value) || (value === '' && block.length > 0)) value = block.filter(Boolean).join(value.startsWith('|') ? '\n' : ' ');
    else if (block.length > 0) value = [value, ...block.filter(Boolean)].join(' ');
    value = value.replace(/^(['"])([\s\S]*)\1$/, '$2');
    fields.push([kv[1], value]);
  }
  return { fields, body: content.slice(match[0].length) };
}

// skillHue is a stable hue for a skill's tile, from its name.
export function skillHue(name: string): number {
  let h = 0;
  for (const ch of name) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return h % 360;
}

// The places a skill can come from, in the order the import dialog lists them.
export const skillOrigins = ['claude', 'claude-plugin', 'codex', 'agents', 'opencode', 'cursor', 'gemini', 'copilot', 'folder', 'git'] as const;
export type SkillOrigin = (typeof skillOrigins)[number];

// originOf reads a stored skill's source back into where it came from.
export function originOf(source: string): SkillOrigin | 'agentbox' {
  if (!source) return 'agentbox';
  const prefix = source.split(':')[0];
  if ((skillOrigins as readonly string[]).includes(prefix) && prefix !== 'folder' && prefix !== 'git') return prefix as SkillOrigin;
  if (/^(https?:|ssh:|git@|github\.com\/)/.test(source)) return 'git';
  return 'folder';
}

// formatBytes is a skill's size, short.
export function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10 * 1024 ? 1 : 0)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

// skillNameOf makes a valid skill name of anything typed: lowercase, digits,
// single hyphens, 64 at most. While typing, a hyphen may end it: the next
// word is on its way.
export function skillNameOf(text: string, typing = false): string {
  const name = text
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+/, '')
    .slice(0, 64);
  return typing ? name : name.replace(/-+$/, '');
}

export function skillTemplate(name: string, description: string): string {
  return `---\nname: ${name}\ndescription: ${description || 'What this skill does, and when to use it.'}\n---\n\n# ${skillTitle(name)}\n\nSay here, step by step, what the agent should do when it uses this skill.\n`;
}
