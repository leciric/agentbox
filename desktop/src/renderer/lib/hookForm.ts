// What the hook editor (components/ProjectHooks.tsx) checks itself, and where
// it shows what the daemon refuses.

// HookField is one of the hook form's fields, or the form as a whole.
export type HookField = 'name' | 'connector' | 'tool' | 'arguments' | 'when' | 'timeout' | 'required' | 'form';

// errorField places one of applyHookRequest's refusals (internal/daemon/hooks.go)
// under the field it is about, by what it says; anything else goes under the
// form. The messages are the daemon's own, in English.
export function errorField(message: string): HookField {
  if (/\{\{|argument|JSON/i.test(message)) return 'arguments';
  if (/timeout|seconds/i.test(message)) return 'timeout';
  if (/^when\b|vars\.<name>/i.test(message)) return 'when';
  if (/required/i.test(message)) return 'required';
  if (/\btool\b/i.test(message)) return 'tool';
  if (/connector/i.test(message)) return 'connector';
  if (/\bhook\b|name/i.test(message)) return 'name';
  return 'form';
}

// argumentsProblem is what's wrong with an arguments template before it is
// sent: it must be a JSON object. Its placeholders are the daemon's to check.
export function argumentsProblem(text: string): 'json' | 'object' | null {
  if (!text.trim()) return null;
  try {
    const v: unknown = JSON.parse(text);
    return v && typeof v === 'object' && !Array.isArray(v) ? null : 'object';
  } catch {
    return 'json';
  }
}

// maxHookTimeout is the daemon's maxHookTimeout, in seconds.
export const maxHookTimeout = 300;

// timeoutProblem says a timeout typed in isn't a whole number of seconds
// from 1 to maxHookTimeout.
export function timeoutProblem(text: string): boolean {
  const seconds = Number(text);
  return text.trim() === '' || !Number.isInteger(seconds) || seconds < 1 || seconds > maxHookTimeout;
}
