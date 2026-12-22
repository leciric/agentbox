import type * as T from '../../shared/api';

// Presentation for a tool's model menu. The menu itself is never composed
// here: it arrives over ACP and differs per account, so everything below only
// arranges choices the adapter really sent (see internal/acp/types.go).

// A group of choices under the heading the tool gave them. Choices the tool
// didn't group keep their order in one unnamed group, so a tool that groups
// nothing looks exactly as it did before.
export type ChoiceGroup = { name: string; choices: T.ChatOptionChoice[] };

export function groupChoices(choices: T.ChatOptionChoice[]): ChoiceGroup[] {
  const groups: ChoiceGroup[] = [];
  for (const choice of choices) {
    const name = choice.group ?? '';
    const last = groups.at(-1);
    if (last && last.name === name) last.choices.push(choice);
    else groups.push({ name, choices: [choice] });
  }
  return groups;
}

// currentFirst moves the chosen model to the top of its group and that group to
// the top of the menu, so the first row is the one the chip reads. The tool's
// "Default" would otherwise sit above the ticked model it resolves to.
export function currentFirst(groups: ChoiceGroup[], value: string): ChoiceGroup[] {
  const at = groups.findIndex((g) => g.choices.some((c) => c.value === value));
  if (at < 0) return groups;
  const choices = [...groups[at].choices];
  const [current] = choices.splice(choices.findIndex((c) => c.value === value), 1);
  return [{ name: groups[at].name, choices: [current, ...choices] }, ...groups.slice(0, at), ...groups.slice(at + 1)];
}

// isRecommended marks the choice the tool itself calls its default, so the
// menu can say "Default" once instead of leaving it in the choice's name on
// every screen. Claude Code sends value "default" named "Default
// (recommended)"; another tool saying "recommended" is treated the same.
export function isRecommended(choice: T.ChatOptionChoice): boolean {
  return choice.value === 'default' || /\brecommended\b/i.test(choice.name);
}

// choiceName is a choice's name without the "(recommended)" the badge already
// says, so the two don't appear together.
export function choiceName(choice: T.ChatOptionChoice): string {
  return choice.name.replace(/\s*\(recommended\)$/i, '');
}

// matchesQuery filters on what you can see: the name, the description and the
// value you'd have typed yourself.
export function matchesQuery(choice: T.ChatOptionChoice, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return [choice.name, choice.description ?? '', choice.value].some((s) => s.toLowerCase().includes(q));
}

// searchWorthwhile: a filter box earns its space only once a menu is long
// enough to scan. Most accounts offer four models, where it would be noise.
export const searchThreshold = 8;

// claudeChoices is the Claude model menu, plus any of the models in use that
// the user has hidden from it: hiding is about what menus offer, so what runs
// on a hidden model keeps its name and its tick.
export function claudeChoices(settings: T.Settings | undefined, ...inUse: string[]): T.ChatOptionChoice[] {
  const menu = settings?.claudeModelChoices ?? [];
  const hidden = (settings?.claudeModels ?? []).filter((m) => m.hidden && inUse.includes(m.value) && !menu.some((c) => c.value === m.value));
  return [...menu, ...hidden.map(({ value, name, description }) => ({ value, name, description }))];
}

// fullWindow is the 1M context window, stored as its count of tokens.
export const fullWindow = '1000000';

// losesFullWindow says whether a role on the 1M window has to go back to the
// compact one to start on model: the daemon refuses the pair. A model nobody
// has seen run, like one added by id, is taken to have the short window.
export function losesFullWindow(settings: T.Settings | undefined, window: string, model: string): boolean {
  if (!settings || window !== fullWindow) return false;
  const all = settings.claudeContextWindows ?? {};
  const windows = all[model] ?? (all.default ?? []).slice(0, 1);
  return !windows.includes(Number(fullWindow));
}

// unavailableValue reports a chosen model the tool no longer offers — an
// account that lost an entitlement, or a preference typed for another
// account. It returns the value so the menu can keep showing it, marked,
// rather than silently presenting the tool's default as though you'd picked
// it. "" (never chosen) and a value that is on the menu both give undefined.
export function unavailableValue(choices: T.ChatOptionChoice[], value: string): string | undefined {
  if (!value) return undefined;
  return choices.some((c) => c.value === value) ? undefined : value;
}
