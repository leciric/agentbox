// The files cache.ts writes, in the app's own cache folder: private to the
// app, and what Android leaves out of its backups and of a copy to a new
// phone (as iOS does), which a chat, with the code in it, must not be in. The
// system may empty it when the phone is out of space; the computer has it all.
import { Directory, File, Paths } from 'expo-file-system';
import { Platform } from 'react-native';
import type { Files } from './cache.ts';

const root = 'computers';
const dir = (path: string) => new Directory(Paths.cache, root, ...path.split('/').filter(Boolean));
const file = (path: string) => new File(Paths.cache, root, ...path.split('/'));

const quiet = <R>(fn: () => R, otherwise: R): R => {
  try {
    return fn();
  } catch {
    return otherwise;
  }
};

const disk: Files = {
  read: (path) =>
    quiet(() => {
      const f = file(path);
      return f.exists ? f.textSync() : undefined;
    }, undefined),
  write: (path, text) =>
    quiet(() => {
      const f = file(path);
      if (!f.exists) f.create({ intermediates: true });
      f.write(text);
      return true;
    }, false),
  remove: (path) =>
    quiet(() => {
      const f = file(path);
      if (f.exists) f.delete();
      else if (dir(path).exists) dir(path).delete();
    }, undefined),
  list: (path) => quiet(() => (dir(path).exists ? dir(path).list().map((x) => x.name) : []), []),
};

// Expo's web build, for development, keeps nothing.
export const files: Files | undefined = Platform.OS === 'web' ? undefined : disk;

// clearFiles removes everything kept, of every computer (boot.ts).
export function clearFiles(): void {
  if (files) quiet(() => dir('').exists && dir('').delete(), undefined);
}
