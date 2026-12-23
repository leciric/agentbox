// A folder of Home's: its icon, its name, and how many projects it holds with
// how many of them need you while it is folded. A tap folds or opens it.
import { useQuery } from '@tanstack/react-query';
import { Image } from 'expo-image';
import { memo } from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import { api, background } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import type * as T from '../../shared/api.ts';
import { groupName, type HomeGroup, type SectionSymbol } from '../../shared/homeGroups.ts';
import * as L from '../../ui/lucide.tsx';
import { colors, folderColor } from '../../ui/theme.ts';

// The app's symbols, as the desktop's SectionIcon.tsx draws them; the type
// makes one with no icon fail the typecheck.
const symbols: Record<SectionSymbol, L.LucideIcon> = {
  folder: L.Folder,
  star: L.Star,
  heart: L.Heart,
  bookmark: L.Bookmark,
  flag: L.Flag,
  rocket: L.Rocket,
  zap: L.Zap,
  flame: L.Flame,
  briefcase: L.Briefcase,
  building: L.Building2,
  home: L.House,
  globe: L.Globe,
  code: L.Code,
  terminal: L.Terminal,
  bug: L.Bug,
  flask: L.FlaskConical,
  package: L.Package,
  layers: L.Layers,
  database: L.Database,
  server: L.Server,
  cloud: L.Cloud,
  smartphone: L.Smartphone,
  book: L.BookOpen,
  'graduation-cap': L.GraduationCap,
  palette: L.Palette,
  music: L.Music,
  camera: L.Camera,
  gamepad: L.Gamepad2,
  shield: L.Shield,
  lock: L.Lock,
  wrench: L.Wrench,
  archive: L.Archive,
};

// FolderIcon is the emoji, symbol or image the user chose, else a folder in
// its colour. An image not yet loaded shows the folder.
function FolderIcon({ section }: { section: T.Section }) {
  const image = useQuery({
    queryKey: ['sectionIcon', section.id, section.iconVersion ?? 0],
    queryFn: () => background(`sectionIcon:${section.id}`, () => api.sectionIcon(section.id)),
    enabled: section.iconKind === 'image',
    staleTime: Infinity,
    retry: false,
  }).data?.image;
  if (section.iconKind === 'image' && image) return <Image source={{ uri: image }} style={styles.image} contentFit="contain" accessibilityIgnoresInvertColors />;
  if (section.iconKind === 'emoji' && section.icon) return <Text style={styles.emoji}>{section.icon}</Text>;
  const Icon = (section.iconKind === 'symbol' && symbols[section.icon as SectionSymbol]) || L.Folder;
  const color = folderColor(section.color);
  return <Icon size={16} color={color ?? colors.subtle} fill={color ? `${color}4d` : 'none'} />;
}

export const FolderHeader = memo(function FolderHeader({ group, folded, toggle, count, needs, onToggle }: { group: HomeGroup; folded: boolean; toggle?: string; count: number; needs: number; onToggle: (key: string) => void }) {
  const t = useT();
  const name = groupName(t, group);
  const holds = t('web.phone.summaryProjects', { count });
  const asks = needs > 0 ? t('web.phone.summaryNeed', { count: needs }) : '';
  return (
    <Pressable
      onPress={toggle ? () => onToggle(toggle) : undefined}
      disabled={!toggle}
      accessibilityRole="button"
      accessibilityState={{ expanded: !folded }}
      accessibilityLabel={[t(folded ? 'web.phone.expand' : 'web.phone.collapse', { name }), holds, asks].filter(Boolean).join(', ')}
      style={({ pressed }) => [styles.row, pressed && { backgroundColor: colors.raised }]}
      testID={`folder-${group.id}`}
    >
      {folded ? <L.ChevronRight size={16} color={colors.subtle} /> : <L.ChevronDown size={16} color={colors.subtle} />}
      {group.section && (
        <View style={styles.icon}>
          <FolderIcon section={group.section} />
        </View>
      )}
      <Text style={styles.name} numberOfLines={1}>
        {name}
      </Text>
      {folded && (
        <Text style={styles.summary} numberOfLines={1}>
          {asks ? <Text style={{ color: colors.amber }}>{asks} · </Text> : null}
          {holds}
        </Text>
      )}
    </Pressable>
  );
});

const styles = StyleSheet.create({
  // Closer to the next folder than a project is to the next.
  row: { flexDirection: 'row', alignItems: 'center', gap: 8, minHeight: 44, marginVertical: -8, borderRadius: 12, paddingHorizontal: 8 },
  icon: { width: 20, height: 20, alignItems: 'center', justifyContent: 'center' },
  image: { width: 18, height: 18, borderRadius: 4 },
  emoji: { fontSize: 15, lineHeight: 20 },
  name: { flexShrink: 1, color: colors.secondary, fontSize: 15, fontWeight: '600' },
  summary: { flex: 1, textAlign: 'right', color: colors.subtle, fontSize: 12 },
});
