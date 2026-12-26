// A bottom sheet with a form in it: a title, its fields, and its buttons,
// which stay in view over the keyboard. The web phone app's PhoneSheet and
// PhoneFields. One Modal holds every view of a screen's sheets, as a Modal
// opened over a Modal, or as another closes, is unreliable on iOS: a choice
// opens in its place in the form, not in a sheet of its own.
import { useState, type ReactNode } from 'react';
import { KeyboardAvoidingView, Modal, Pressable, ScrollView, StyleSheet, Text, TextInput, View, type TextInputProps } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { useT } from '../lib/i18n.tsx';
import { Check, ChevronDown } from './lucide.tsx';
import { colors } from './theme.ts';

export function FormSheet({ open, onClose, children }: { open: boolean; onClose: () => void; children: ReactNode }) {
  const t = useT();
  const insets = useSafeAreaInsets();
  return (
    <Modal visible={open} transparent animationType="fade" onRequestClose={onClose} statusBarTranslucent>
      <KeyboardAvoidingView behavior="padding" style={styles.backdrop}>
        <Pressable style={[styles.outside, { minHeight: insets.top + 24 }]} onPress={onClose} accessibilityRole="button" accessibilityLabel={t('common.close')} />
        <View style={[styles.sheet, { paddingBottom: insets.bottom + 14 }]}>{open && children}</View>
      </KeyboardAvoidingView>
    </Modal>
  );
}

// SheetBody is one view of a sheet: its title, what scrolls, and its buttons.
export function SheetBody({ title, children, footer }: { title: string; children?: ReactNode; footer?: ReactNode }) {
  return (
    <>
      <Text style={styles.title} accessibilityRole="header" numberOfLines={2}>
        {title}
      </Text>
      {children && (
        <ScrollView style={styles.scroll} contentContainerStyle={styles.body} keyboardShouldPersistTaps="handled">
          {children}
        </ScrollView>
      )}
      {footer && <View style={styles.footer}>{footer}</View>}
    </>
  );
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <View style={styles.field}>
      <Text style={styles.label}>{label}</Text>
      {children}
      {hint ? <Text style={styles.hint}>{hint}</Text> : null}
    </View>
  );
}

export function TextField({ label, hint, style, ...props }: { label: string; hint?: string } & TextInputProps) {
  return (
    <Field label={label} hint={hint}>
      <TextInput accessibilityLabel={label} placeholderTextColor={colors.subtle} style={[styles.input, props.multiline && styles.area, style]} {...props} />
    </Field>
  );
}

export interface Choice<V extends string = string> {
  value: V;
  label: string;
}

// ChipField is a choice among a few, all in view.
export function ChipField<V extends string>({ label, value, options, onChange }: { label: string; value: V; options: readonly Choice<V>[]; onChange: (value: V) => void }) {
  return (
    <Field label={label}>
      <View style={styles.chips} accessibilityRole="radiogroup">
        {options.map((o) => (
          <Chip key={o.value} label={o.label} on={o.value === value} role="radio" onPress={() => onChange(o.value)} />
        ))}
      </View>
    </Field>
  );
}

export function Chip({ label, on, role = 'button', onPress, wide }: { label: string; on?: boolean; role?: 'radio' | 'checkbox' | 'button'; onPress: () => void; wide?: boolean }) {
  return (
    <Pressable accessibilityRole={role} accessibilityState={role === 'button' ? undefined : { checked: !!on }} onPress={onPress} style={({ pressed }) => [styles.chip, wide && styles.chipWide, on && styles.chipOn, pressed && { opacity: 0.7 }]}>
      <Text style={[styles.chipText, on && { color: colors.brand300 }]} numberOfLines={1}>
        {label}
      </Text>
    </Pressable>
  );
}

// A menu this long gets a filter, and no more than so many rows at once: an
// OpenCode account can offer hundreds of models.
const filterFrom = 9;
const rowsShown = 40;

// SelectField is a choice among many: its list opens under it.
export function SelectField<V extends string>({ label, hint, value, options, onChange, testID }: { label: string; hint?: string; value: V; options: readonly Choice<V>[]; onChange: (value: V) => void; testID?: string }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState('');
  const chosen = options.find((o) => o.value === value)?.label ?? value;
  const q = filter.trim().toLowerCase();
  const found = q ? options.filter((o) => `${o.label} ${o.value}`.toLowerCase().includes(q)) : options;
  return (
    <Field label={label} hint={hint}>
      <Pressable accessibilityRole="button" accessibilityLabel={`${label}: ${chosen}`} accessibilityState={{ expanded: open }} onPress={() => setOpen(!open)} style={({ pressed }) => [styles.input, styles.select, pressed && { opacity: 0.7 }]} testID={testID}>
        <Text style={styles.selectText} numberOfLines={1}>
          {chosen}
        </Text>
        <ChevronDown size={18} color={colors.muted} style={open ? styles.flipped : undefined} />
      </Pressable>
      {open && (
        <View style={styles.options}>
          {options.length >= filterFrom && <TextInput value={filter} onChangeText={setFilter} placeholder={t('common.search')} placeholderTextColor={colors.subtle} accessibilityLabel={t('common.search')} autoCapitalize="none" autoCorrect={false} style={styles.filter} />}
          {found.slice(0, rowsShown).map((o) => (
            <Pressable
              key={o.value}
              accessibilityRole="radio"
              accessibilityState={{ checked: o.value === value }}
              onPress={() => {
                onChange(o.value);
                setOpen(false);
                setFilter('');
              }}
              style={({ pressed }) => [styles.option, pressed && { backgroundColor: colors.raised }]}
            >
              <Text style={styles.optionText}>{o.label}</Text>
              {o.value === value && <Check size={16} color={colors.brand300} strokeWidth={2.4} />}
            </Pressable>
          ))}
        </View>
      )}
    </Field>
  );
}

const styles = StyleSheet.create({
  backdrop: { flex: 1, backgroundColor: 'rgba(0,0,0,0.6)' },
  outside: { flexGrow: 1 },
  sheet: { flexShrink: 1, backgroundColor: '#18181b', borderTopLeftRadius: 20, borderTopRightRadius: 20, borderTopWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, paddingTop: 16 },
  title: { color: colors.title, fontSize: 16, fontWeight: '600', paddingHorizontal: 16, paddingBottom: 10 },
  scroll: { flexGrow: 0, flexShrink: 1 },
  body: { gap: 14, paddingHorizontal: 16, paddingBottom: 12 },
  footer: { flexDirection: 'row', gap: 10, paddingHorizontal: 16, paddingTop: 10 },
  field: { gap: 6 },
  label: { color: colors.muted, fontSize: 13, fontWeight: '500' },
  hint: { color: colors.subtle, fontSize: 12.5, lineHeight: 17 },
  input: { minHeight: 44, borderRadius: 12, paddingHorizontal: 12, backgroundColor: colors.raised, color: colors.primary, fontSize: 15 },
  area: { minHeight: 110, maxHeight: 220, paddingVertical: 11, textAlignVertical: 'top' },
  chips: { flexDirection: 'row', flexWrap: 'wrap', gap: 8 },
  chip: { minHeight: 40, paddingHorizontal: 14, borderRadius: 20, alignItems: 'center', justifyContent: 'center', backgroundColor: colors.raised, borderWidth: 1, borderColor: 'transparent' },
  chipWide: { flex: 1, paddingHorizontal: 2, borderRadius: 12 },
  chipOn: { backgroundColor: colors.brandSoft, borderColor: colors.brand400 },
  chipText: { color: colors.secondary, fontSize: 13.5 },
  select: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  selectText: { flex: 1, color: colors.primary, fontSize: 15 },
  flipped: { transform: [{ rotate: '180deg' }] },
  options: { borderRadius: 12, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, overflow: 'hidden' },
  filter: { minHeight: 44, paddingHorizontal: 12, color: colors.primary, fontSize: 15, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.lineStrong },
  option: { minHeight: 44, flexDirection: 'row', alignItems: 'center', gap: 8, paddingHorizontal: 12, paddingVertical: 8 },
  optionText: { flex: 1, color: colors.primary, fontSize: 14.5 },
});
