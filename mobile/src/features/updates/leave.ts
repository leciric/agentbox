// Restarting out of trouble: into the same version after a fatal error, and
// out of an update that keeps crashing (connection/boot.ts) or that should
// not have been taken (updates.ts).
import * as Updates from 'expo-updates';
import { UpdateRecovery } from '../../../modules/update-recovery/index.ts';

export const reloadScreen = { reloadScreenOptions: { backgroundColor: '#0b0b10', fade: false, spinner: { color: '#a78bfa', size: 'medium' as const } } };

// canRestart: not in development nor on the web, where expo-updates does nothing.
export const canRestart = Updates.isEnabled && !__DEV__;

// runningUpdate is the id of the update over the air this start runs, and
// undefined for the version in the APK.
export const runningUpdate = (): string | undefined => (canRestart && !Updates.isEmbeddedLaunch ? (Updates.updateId ?? undefined) : undefined);

// disown makes expo-updates neither launch nor take that update again.
export async function disown(id: string): Promise<boolean> {
  try {
    return (await UpdateRecovery?.markFailed(id)) ?? false;
  } catch {
    return false;
  }
}

// leaveUpdate restarts into the newest version that isn't this one. It
// returns only if that didn't happen, and the caller goes on without it.
export async function leaveUpdate(): Promise<void> {
  const id = runningUpdate();
  if (!id || !(await disown(id))) return;
  try {
    await Updates.reloadAsync(reloadScreen);
    // The restart is on its way: don't start the app meanwhile.
    await new Promise((done) => setTimeout(done, 10_000));
  } catch {
    // Said above.
  }
}
