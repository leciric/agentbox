import { session } from 'electron';
import { microphoneOnly } from './microphone';

// denyMedia refuses the camera and screen capture to the app's own page, and
// lets it have the microphone alone: the composer records dictation and
// sends it to the daemon, which transcribes it (internal/speech). Every other
// permission is granted as Electron grants it with no handler at all.
export function denyMedia(): void {
  session.defaultSession.setPermissionRequestHandler((_contents, permission, callback, details) => {
    if (permission !== 'media') return callback(true);
    callback(microphoneOnly((details as { mediaTypes?: string[] }).mediaTypes));
  });
}
