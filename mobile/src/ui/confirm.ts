// confirmThen asks a yes-or-no question before something that can't be taken
// back (a merge, deleting a todo): the system's alert on a phone, and the
// browser's own confirm() on Expo's web build, where react-native-web's
// Alert.alert shows nothing at all and the question would never be asked.
import { Alert, Platform } from 'react-native';

export function confirmThen(title: string, message: string, yes: string, no: string, onYes: () => void, destructive = false): void {
  if (Platform.OS === 'web') {
    if (globalThis.confirm?.(message ? `${title}\n\n${message}` : title)) onYes();
    return;
  }
  Alert.alert(title, message, [
    { text: no, style: 'cancel' },
    { text: yes, style: destructive ? 'destructive' : 'default', onPress: onYes },
  ]);
}
