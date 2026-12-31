// The privacy policy, in the language the app speaks: the page the stores are
// given too (RELEASING.md). It is also on the first screen, to be read before
// signing in.
import { Linking, Pressable, StyleSheet, Text } from 'react-native';
import { useT } from '../../lib/i18n.tsx';
import { ExternalLink } from '../../ui/lucide.tsx';
import { colors } from '../../ui/theme.ts';

const docs = 'https://github.com/leciric/agentbox/blob/main/docs';

export function PrivacyLink() {
  const t = useT();
  const url = `${docs}/${t.lang === 'pt-BR' ? 'privacy-policy.pt-BR.md' : 'privacy-policy.md'}`;
  return (
    <Pressable accessibilityRole="link" onPress={() => void Linking.openURL(url).catch(() => {})} style={styles.link} testID="privacy-policy">
      <Text style={styles.text}>{t('mobile.settings.privacyPolicy')}</Text>
      <ExternalLink size={14} color={colors.subtle} />
    </Pressable>
  );
}

const styles = StyleSheet.create({
  link: { flexDirection: 'row', alignItems: 'center', gap: 8, minHeight: 44, marginTop: 6 },
  text: { color: colors.secondary, fontSize: 14 },
});
