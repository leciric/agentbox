// What the composer offers over the input as "/" or "$" is typed, as the
// desktop's does (renderer/components/chat/Composer.tsx): "/" at the start
// lists the project's skills, then the AI tool's own commands; "$" anywhere
// lists the skills. A skill goes in as $name, which AgentBox turns into what
// the chat's tool runs (internal/chat/skills.go).
import type * as T from '../../shared/api.ts';
import { composerSkills, searchSkills, skillMentionAt } from '../../shared/skills.ts';

export interface MenuItem {
  kind: 'skill' | 'command';
  name: string;
  description: string;
}

// Trigger is what is being typed that asks for the menu, and where it is.
export interface Trigger {
  kind: 'slash' | 'mention';
  start: number;
  end: number;
  query: string;
}

export function triggerAt(text: string, cursor: number): Trigger | undefined {
  const slash = /^\/(\S*)$/.exec(text);
  if (slash) return { kind: 'slash', start: 0, end: text.length, query: slash[1] };
  const mention = skillMentionAt(text, cursor);
  return mention && { kind: 'mention', start: mention.start, end: cursor, query: mention.query };
}

export function menuItems(trigger: Trigger, skills: readonly T.Skill[] | undefined, commands: readonly T.ChatCommand[] | undefined): MenuItem[] {
  const mine = composerSkills(skills, true);
  const found = searchSkills(mine, trigger.query, 8).map((s): MenuItem => ({ kind: 'skill', name: s.name, description: s.description }));
  if (trigger.kind === 'mention') return found;
  // Claude Code lists the skills among its commands too: those show once.
  const names = new Set(mine.map((s) => s.name));
  const query = trigger.query.toLowerCase();
  const tools = (commands ?? []).filter((c) => !names.has(c.name) && c.name.toLowerCase().includes(query)).slice(0, Math.max(3, 9 - found.length));
  return [...found, ...tools.map((c): MenuItem => ({ kind: 'command', name: c.name, description: c.description ?? '' }))];
}

// withPicked is the message with the item picked in place of what was typed.
export const withPicked = (text: string, trigger: Trigger, item: MenuItem): string =>
  `${text.slice(0, trigger.start)}${item.kind === 'skill' ? '$' : '/'}${item.name} ${text.slice(trigger.end).replace(/^ /, '')}`;
