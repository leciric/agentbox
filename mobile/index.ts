// The app's entry: what must be defined before anything renders, then
// Expo Router's own entry. expo-task-manager runs the background tasks from
// this bundle, so they are defined here (answering from a notification, and
// projectProgress.ts). All of it loads inside guarded, so that an update that
// can't load is left for the version before it: require, as an import would
// run before the guard.
import { guarded } from './src/features/updates/guard.ts';

guarded(() => {
  require('./src/features/notifications/answer.ts');
  require('./src/features/notifications/projectProgress.ts');
  require('expo-router/entry');
});
