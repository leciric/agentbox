// A sidebar folder's icon (state/sectionicons.go): the folder, an emoji,
// one of the app's symbols, or an image. The list of sections carries the
// kind and the emoji or symbol; an image is fetched on its own, keyed by
// iconVersion (components/v2/SectionIcon.tsx).
import type * as T from '../../shared/api';

// SECTION_ICON_SYMBOLS are the symbols a folder can show, by name: exactly
// state.SectionIconSymbols, which sectionIcons.test.ts checks. Each is drawn
// by a lucide icon (SectionIcon.tsx).
export const SECTION_ICON_SYMBOLS = [
  'folder', 'star', 'heart', 'bookmark', 'flag', 'rocket', 'zap', 'flame',
  'briefcase', 'building', 'home', 'globe', 'code', 'terminal', 'bug', 'flask',
  'package', 'layers', 'database', 'server', 'cloud', 'smartphone', 'book', 'graduation-cap',
  'palette', 'music', 'camera', 'gamepad', 'shield', 'lock', 'wrench', 'archive',
] as const;

export type SectionSymbol = (typeof SECTION_ICON_SYMBOLS)[number];

// IconDraft is the icon the Edit folder dialog is showing: kind '' is the
// folder. image is a data: URL only for an image picked in this dialog; an
// image the folder already had has none, and isn't sent again.
export type IconDraft = { kind: '' | 'emoji' | 'symbol' | 'image'; icon: string; image?: string };

// iconDraftOf is the icon a section has, as a draft.
export function iconDraftOf(s: Pick<T.Section, 'iconKind' | 'icon'>): IconDraft {
  const kind = s.iconKind === 'emoji' || s.iconKind === 'symbol' || s.iconKind === 'image' ? s.iconKind : '';
  return { kind, icon: kind === 'emoji' || kind === 'symbol' ? (s.icon ?? '') : '' };
}

// IconChange is what saving the dialog does to the icon.
export type IconChange = { reset: true } | { reset?: false; req: T.SetSectionIconRequest };

// iconChange is what to send for the icon, or undefined when the user left
// it as the dialog opened with it.
export function iconChange(opened: IconDraft, draft: IconDraft): IconChange | undefined {
  if (draft.kind === 'image') {
    return draft.image ? { req: { image: draft.image } } : undefined;
  }
  if (draft.kind === opened.kind && draft.icon === opened.icon) return undefined;
  switch (draft.kind) {
    case '':
      return { reset: true };
    case 'emoji':
      return draft.icon.trim() ? { req: { emoji: draft.icon.trim() } } : undefined;
    case 'symbol':
      return { req: { symbol: draft.icon } };
  }
}

// sectionWithIcon is the section as the list shows it once change is
// saved, for drawing it before the daemon answers. An image keeps the
// version it had until the answer gives the new one.
export function sectionWithIcon(s: T.Section, change: IconChange): T.Section {
  if (change.reset) return { ...s, iconKind: undefined, icon: undefined, iconVersion: undefined };
  const { emoji, symbol } = change.req;
  if (emoji) return { ...s, iconKind: 'emoji', icon: emoji };
  if (symbol) return { ...s, iconKind: 'symbol', icon: symbol };
  return s;
}
