// The list over the message box while "/" or "$" is typed (skillMenu.ts): the
// project's skills, then the AI tool's commands. Not a sheet: typing goes on
// under it, and narrows it.
import { useQuery } from '@tanstack/react-query';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import * as T from '../../shared/api.ts';
import { api, ApiError } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { SheetHeading } from '../../ui/Sheet.tsx';
import { colors, mono } from '../../ui/theme.ts';
import { menuItems, type MenuItem, type Trigger } from './skillMenu.ts';

export function SkillMenu({ project, trigger, commands, onPick }: { project: string; trigger: Trigger; commands?: T.ChatCommand[]; onPick: (item: MenuItem) => void }) {
  const t = useT();
  // The Home chat is no project's: its skills aren't a phone's to read.
  const home = project === T.HomeProject;
  // Read as the menu first opens, and kept on the phone (cacheRules.ts).
  const skills = useQuery({ queryKey: ['skills', project], queryFn: () => api.skills(project), enabled: !home, staleTime: 60_000 });
  const items = menuItems(trigger, skills.data, commands);
  // An AgentBox too old to give a phone its skills has none to offer.
  const refused = skills.error instanceof ApiError && (skills.error.status === 403 || skills.error.status === 404);
  const note = skills.data || home || refused ? undefined : skills.error ? t('mobile.chat.skillsFailed', { error: skills.error.message }) : t('common.loading');
  if (items.length === 0 && !note) return null;
  const headed = items.some((i) => i.kind === 'skill') || !!note;
  return (
    <View style={styles.menu} testID="skill-menu">
      <ScrollView keyboardShouldPersistTaps="always" style={styles.scroll}>
        {note && (
          <>
            <SheetHeading>{t('chat.composer.skills')}</SheetHeading>
            <Text style={styles.note}>{note}</Text>
          </>
        )}
        {items.map((it, i) => (
          <View key={`${it.kind}:${it.name}`}>
            {headed && (i === 0 || items[i - 1].kind !== it.kind) && <SheetHeading>{t(it.kind === 'skill' ? 'chat.composer.skills' : 'chat.composer.commandsGroup')}</SheetHeading>}
            <Pressable accessibilityRole="button" accessibilityLabel={[it.name, it.description].filter(Boolean).join(', ')} onPress={() => onPick(it)} style={({ pressed }) => [styles.item, pressed && { backgroundColor: colors.raised }]}>
              <Text style={[styles.name, mono]} numberOfLines={1}>
                {it.kind === 'skill' ? '$' : '/'}
                {it.name}
              </Text>
              {it.description ? (
                <Text style={styles.description} numberOfLines={1}>
                  {it.description}
                </Text>
              ) : null}
            </Pressable>
          </View>
        ))}
      </ScrollView>
    </View>
  );
}

const styles = StyleSheet.create({
  menu: { backgroundColor: colors.overlay, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.lineStrong },
  scroll: { maxHeight: 236, flexGrow: 0 },
  item: { minHeight: 48, justifyContent: 'center', gap: 2, paddingHorizontal: 18, paddingVertical: 6 },
  name: { color: colors.primary, fontSize: 14 },
  description: { color: colors.subtle, fontSize: 12 },
  note: { color: colors.subtle, fontSize: 13, paddingHorizontal: 18, paddingVertical: 8 },
});
