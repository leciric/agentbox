// What the phone keeps about its updates, beside the app's other keys in
// expo-secure-store. Read once, at once: the first screen needs the drafts.
import * as SecureStore from 'expo-secure-store';
import { Platform } from 'react-native';

export interface Kept {
  // issuedAt of the newest policy read: an older one is a replay.
  policySeen?: string;
  // createdAt of the newest update or rollback taken: likewise.
  newest?: string;
  // The update last restarted into without asking (rules.ts, mayForce).
  tried?: string;
  // Text typed in chats, across a restart this app made.
  drafts?: Record<string, string>;
}

const key = 'agentbox.updates';

function read(): Kept {
  try {
    return Platform.OS === 'web' ? {} : ((JSON.parse(SecureStore.getItem(key) ?? '{}') as Kept | null) ?? {});
  } catch {
    // Unreadable: start over. It only ever makes the app more careful.
    return {};
  }
}

let now: Kept | undefined;

export const kept = (): Kept => (now ??= read());

export async function keep(change: Partial<Kept>): Promise<void> {
  now = { ...kept(), ...change };
  if (Platform.OS !== 'web') await SecureStore.setItemAsync(key, JSON.stringify(now)).catch(() => {});
}
