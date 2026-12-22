// Going back to the version that came in the APK, on the phone's own
// decision: an update that keeps crashing (connection/boot.ts), or one that
// should not have been taken (updates.ts).
//
// expo-updates has no call for it, but it only launches updates that were
// downloaded with the request headers it has now, and falls back to the one
// in the APK. Changing the value of a header declared for this in app.json
// ("agentbox-rolled-back", which the server ignores) makes every update
// downloaded so far unlaunchable, at the next start or reload, for good;
// updates downloaded after it carry the new value and launch as usual.
import * as Updates from 'expo-updates';
import { keep, kept } from './kept.ts';
import { withCrashed } from './rules.ts';

export const reloadScreen = { reloadScreenOptions: { backgroundColor: '#0b0b10', fade: false } };

// runningUpdate is the id of the update over the air this start runs, and
// undefined for the version in the APK.
export const runningUpdate = (): string | undefined => (Updates.isEnabled && !Updates.isEmbeddedLaunch ? (Updates.updateId ?? undefined) : undefined);

// disown makes what was downloaded so far unlaunchable, from the next start.
export function disown(id: string): void {
  Updates.setUpdateRequestHeadersOverride({ 'expo-channel-name': Updates.channel ?? 'production', 'agentbox-rolled-back': id });
}

// leaveUpdate restarts into the APK's version and never takes this update
// again. It returns only if the restart didn't happen.
export async function leaveUpdate(): Promise<void> {
  const id = runningUpdate();
  if (!id) return;
  try {
    await keep({ crashed: withCrashed(kept().crashed, id) });
    disown(id);
    await Updates.reloadAsync(reloadScreen);
    // The restart is on its way: don't start the app meanwhile.
    await new Promise((done) => setTimeout(done, 10_000));
  } catch {
    // The caller goes on without it.
  }
}
