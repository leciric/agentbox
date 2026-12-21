// A sidebar folder's icon: the folder in its colour, or what the user chose
// for it (lib/sectionIcons.ts): an emoji, one of the app's symbols, drawn in
// the folder's colour, or an image, fetched on its own and kept by its
// iconVersion. The sidebar's header, the folder's menu, the project's folder
// picker and the phone's list all draw it.
import { useQuery } from '@tanstack/react-query';
import {
  Archive,
  BookOpen,
  Bookmark,
  Briefcase,
  Bug,
  Building2,
  Camera,
  Cloud,
  Code,
  Database,
  Flag,
  Flame,
  FlaskConical,
  Folder,
  Gamepad2,
  Globe,
  GraduationCap,
  Heart,
  House,
  Layers,
  Lock,
  Music,
  Package,
  Palette,
  Rocket,
  Server,
  Shield,
  Smartphone,
  Star,
  Terminal,
  Wrench,
  Zap,
  type LucideIcon,
} from 'lucide-react';
import type * as T from '../../../shared/api';
import { api } from '../../lib/api';
import type { IconDraft, SectionSymbol } from '../../lib/sectionIcons';
import { cn } from '../../lib/utils';

// SYMBOLS draws each of SECTION_ICON_SYMBOLS; the type makes a name with no
// icon, or an icon with no name, fail the typecheck.
export const SYMBOLS: Record<SectionSymbol, LucideIcon> = {
  folder: Folder,
  star: Star,
  heart: Heart,
  bookmark: Bookmark,
  flag: Flag,
  rocket: Rocket,
  zap: Zap,
  flame: Flame,
  briefcase: Briefcase,
  building: Building2,
  home: House,
  globe: Globe,
  code: Code,
  terminal: Terminal,
  bug: Bug,
  flask: FlaskConical,
  package: Package,
  layers: Layers,
  database: Database,
  server: Server,
  cloud: Cloud,
  smartphone: Smartphone,
  book: BookOpen,
  'graduation-cap': GraduationCap,
  palette: Palette,
  music: Music,
  camera: Camera,
  gamepad: Gamepad2,
  shield: Shield,
  lock: Lock,
  wrench: Wrench,
  archive: Archive,
};

// symbolGlyph draws one symbol in the colour, or quiet with none: the way
// the folder has always been drawn.
export function SymbolGlyph({ symbol, color, className }: { symbol: string; color: string; className?: string }) {
  const Icon = SYMBOLS[symbol as SectionSymbol] ?? Folder;
  return (
    <span data-session-color={color || undefined} className="inline-flex shrink-0">
      <Icon
        aria-hidden
        className={cn('size-3', !color && 'text-faint', className)}
        style={color ? { color: 'var(--session)', fill: 'color-mix(in oklab, var(--session) 30%, transparent)' } : undefined}
      />
    </span>
  );
}

// useSectionIconImage is a folder's image, fetched once per version.
export function useSectionIconImage(section: Pick<T.Section, 'id' | 'iconKind' | 'iconVersion'>) {
  return useQuery({
    queryKey: ['sectionIcon', section.id, section.iconVersion ?? 0],
    queryFn: () => api.sectionIcon(section.id),
    enabled: section.iconKind === 'image',
    staleTime: Infinity,
    retry: false,
    select: (ic) => ic.image,
  });
}

// SectionIcon is a folder's icon at className's size (size-3 by default).
export function SectionIcon({ section, className }: { section: Pick<T.Section, 'id' | 'color' | 'iconKind' | 'icon' | 'iconVersion'>; className?: string }) {
  const image = useSectionIconImage(section).data;
  return <IconGlyph draft={{ kind: (section.iconKind ?? '') as IconDraft['kind'], icon: section.icon ?? '', image }} color={section.color} className={className} />;
}

// IconGlyph draws an icon from its parts: what the list says, or a draft in
// the Edit folder dialog. An image not yet loaded shows the folder.
export function IconGlyph({ draft, color, className }: { draft: IconDraft; color: string; className?: string }) {
  if (draft.kind === 'image' && draft.image) {
    return (
      <span className={cn('inline-flex size-3 shrink-0 overflow-hidden rounded-sm', className)} data-section-icon="image" aria-hidden>
        <img src={draft.image} alt="" className="size-full object-contain" draggable={false} />
      </span>
    );
  }
  if (draft.kind === 'emoji' && draft.icon) {
    return (
      <span className={cn('inline-flex size-3 shrink-0 items-center justify-center text-caption leading-none', className)} data-section-icon="emoji" aria-hidden>
        {draft.icon}
      </span>
    );
  }
  return <SymbolGlyph symbol={draft.kind === 'symbol' ? draft.icon : 'folder'} color={color} className={className} />;
}
