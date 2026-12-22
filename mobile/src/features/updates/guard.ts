// An update over the air that can't even load: a module that throws as it is
// read, or the first render failing before connection/boot.ts is watching.
// expo-updates rolls it back too, but once the bundle itself has failed its
// restart draws nothing: the user is left at the splash screen until they
// close the app. Caught here, the restart is an ordinary one. It is the
// first thing in the bundle and needs little else of it (index.ts).
import { AppRegistry } from 'react-native';
import { leaveUpdate, runningUpdate } from './leave.ts';

type Handler = (error: unknown, fatal?: boolean) => void;
const errors = (globalThis as { ErrorUtils?: { getGlobalHandler(): Handler; setGlobalHandler(h: Handler): void } }).ErrorUtils;

let watching = true;
let leaving = false;

// stopGuarding hands the errors that follow to boot.ts, which counts them
// rather than give an update up for one.
export function stopGuarding(): void {
  watching = false;
}

function leave(error: unknown, otherwise: () => void): void {
  if (leaving) return;
  leaving = true;
  console.error(error);
  void leaveUpdate().then(otherwise);
}

// guarded loads the app. In the APK's own version there is nothing to go
// back to, and an error does what it always did.
export function guarded(load: () => void): void {
  if (!runningUpdate()) return load();
  const previous = errors?.getGlobalHandler();
  errors?.setGlobalHandler((error, fatal) => {
    if (watching && fatal) leave(error, () => previous?.(error, fatal));
    else previous?.(error, fatal);
  });
  try {
    load();
  } catch (error) {
    // Android starts the app's root whether or not it was registered.
    AppRegistry.registerComponent('main', () => () => null);
    leave(error, () => previous?.(error, true));
  }
}
