// What a mouse or key event asks of the navigation history (lib/navHistory.ts).

export type NavDirection = 'back' | 'forward';

interface Target {
  tagName?: string;
  isContentEditable?: boolean;
  closest?: (selector: string) => unknown;
}

// Where typing goes: a field, a rich editor or a terminal, whose keys are its own.
export function isEditable(target: Target | null | undefined): boolean {
  if (!target) return false;
  const tag = (target.tagName ?? '').toUpperCase();
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  if (target.isContentEditable) return true;
  return !!target.closest?.('.xterm, [contenteditable="true"], [contenteditable=""]');
}

// Mouse side buttons: 3 is back, 4 is forward.
export function mouseDirection(button: number): NavDirection | undefined {
  return button === 3 ? 'back' : button === 4 ? 'forward' : undefined;
}

export interface NavKey {
  key: string;
  altKey: boolean;
  metaKey: boolean;
  ctrlKey: boolean;
  shiftKey: boolean;
  target?: Target | null;
}

// Alt+←/→ on Linux and Windows, ⌘[ / ⌘] on a Mac; none while typing.
export function keyDirection(e: NavKey, platform: string): NavDirection | undefined {
  if (isEditable(e.target) || e.shiftKey) return undefined;
  if (platform === 'darwin') {
    if (!e.metaKey || e.altKey || e.ctrlKey) return undefined;
    return e.key === '[' ? 'back' : e.key === ']' ? 'forward' : undefined;
  }
  if (!e.altKey || e.metaKey || e.ctrlKey) return undefined;
  return e.key === 'ArrowLeft' ? 'back' : e.key === 'ArrowRight' ? 'forward' : undefined;
}
