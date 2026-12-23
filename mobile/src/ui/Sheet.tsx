// A bottom sheet of choices, for the composer's pickers and its attach menu:
// the phone's form of the desktop's dropdown menus (components/ui/menu.tsx).
// Tapping outside it, or Back, closes it.
import type { ReactNode } from 'react';
import { KeyboardAvoidingView, Modal, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { useT } from '../lib/i18n.tsx';
import { ArrowLeft } from './lucide.tsx';
import { colors } from './theme.ts';

// label names the sheet for a screen reader; title, when given, also shows.
// onBack, for a choice behind another's row, puts a way back before the title.
// A field in it stays above the keyboard.
export function Sheet({ open, onClose, label, title, onBack, children, footer }: { open: boolean; onClose: () => void; label: string; title?: string; onBack?: () => void; children: ReactNode; footer?: string }) {
  const t = useT();
  const insets = useSafeAreaInsets();
  return (
    <Modal visible={open} transparent animationType="slide" onRequestClose={onClose} statusBarTranslucent accessibilityLabel={label}>
      <KeyboardAvoidingView behavior="padding" style={styles.flex}>
        <Pressable style={styles.backdrop} onPress={onClose} accessibilityRole="button" accessibilityLabel={t('common.close')} />
        <View style={[styles.sheet, { paddingBottom: insets.bottom + 10 }]}>
          <View style={styles.grip} />
          {title ? (
            <View style={styles.head}>
              {onBack && (
                <Pressable accessibilityRole="button" accessibilityLabel={t('common.back')} onPress={onBack} hitSlop={6} style={styles.back} testID="sheet-back">
                  <ArrowLeft size={20} color={colors.secondary} />
                </Pressable>
              )}
              <Text style={styles.title} numberOfLines={2}>
                {title}
              </Text>
            </View>
          ) : null}
          <ScrollView style={styles.scroll} bounces={false} keyboardShouldPersistTaps="handled">
            {children}
            {footer ? <Text style={styles.footer}>{footer}</Text> : null}
          </ScrollView>
        </View>
      </KeyboardAvoidingView>
    </Modal>
  );
}

// SheetHeading names a group of rows within a sheet.
export const SheetHeading = ({ children }: { children: string }) => <Text style={styles.heading}>{children}</Text>;

// SheetRow is one choice: its name, what it says under it, and a tick when
// it's the current one. One that can't be chosen says why, readable.
export function SheetRow({
  label,
  detail,
  note,
  selected,
  disabled,
  badge,
  icon,
  onPress,
  testID,
}: {
  label: string;
  detail?: string;
  note?: string;
  selected?: boolean;
  disabled?: boolean;
  badge?: string;
  icon?: ReactNode;
  onPress: () => void;
  testID?: string;
}) {
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityState={{ selected: !!selected, disabled: !!disabled }}
      disabled={disabled}
      onPress={onPress}
      testID={testID}
      style={({ pressed }) => [styles.row, pressed && { backgroundColor: colors.raised }]}
    >
      {icon ? <View style={styles.icon}>{icon}</View> : null}
      <View style={styles.rowText}>
        <View style={styles.rowLine}>
          <Text style={[styles.label, disabled && { color: colors.subtle }]} numberOfLines={1}>
            {label}
          </Text>
          {detail ? (
            <Text style={styles.detail} numberOfLines={1}>
              · {detail}
            </Text>
          ) : null}
          {badge ? <Text style={styles.badge}>{badge}</Text> : null}
        </View>
        {note ? <Text style={[styles.note, disabled && { color: colors.amber }]}>{note}</Text> : null}
      </View>
      {selected ? <Text style={styles.tick}>✓</Text> : null}
    </Pressable>
  );
}

const styles = StyleSheet.create({
  flex: { flex: 1 },
  backdrop: { flex: 1, backgroundColor: 'rgba(0,0,0,0.5)' },
  sheet: { maxHeight: '75%', backgroundColor: '#18181b', borderTopLeftRadius: 18, borderTopRightRadius: 18, borderTopWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, paddingTop: 8 },
  grip: { alignSelf: 'center', width: 36, height: 4, borderRadius: 2, backgroundColor: colors.faint, marginBottom: 8 },
  head: { flexDirection: 'row', alignItems: 'center', gap: 6, paddingHorizontal: 18, paddingBottom: 6 },
  back: { width: 36, height: 36, marginLeft: -8, alignItems: 'center', justifyContent: 'center', borderRadius: 18 },
  title: { flexShrink: 1, color: colors.title, fontSize: 15, fontWeight: '600' },
  scroll: { flexGrow: 0 },
  heading: { color: colors.subtle, fontSize: 12, fontWeight: '600', textTransform: 'uppercase', letterSpacing: 0.5, paddingHorizontal: 18, paddingTop: 12, paddingBottom: 4 },
  row: { flexDirection: 'row', alignItems: 'center', gap: 12, paddingHorizontal: 18, paddingVertical: 12, minHeight: 48 },
  icon: { width: 22, alignItems: 'center' },
  rowText: { flex: 1, minWidth: 0, gap: 2 },
  rowLine: { flexDirection: 'row', alignItems: 'center', gap: 6, minWidth: 0 },
  label: { flexShrink: 1, color: colors.primary, fontSize: 15 },
  detail: { flexShrink: 1, color: colors.subtle, fontSize: 14 },
  badge: { color: colors.brand300, fontSize: 11, backgroundColor: colors.brandSoft, borderRadius: 6, paddingHorizontal: 6, paddingVertical: 1, overflow: 'hidden' },
  note: { color: colors.subtle, fontSize: 12, lineHeight: 16 },
  tick: { color: colors.brand300, fontSize: 16, fontWeight: '700' },
  footer: { color: colors.subtle, fontSize: 12, lineHeight: 17, paddingHorizontal: 18, paddingTop: 10, paddingBottom: 4 },
});
