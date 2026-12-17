// The app's entry: what must be defined before anything renders, then
// Expo Router's own entry. expo-task-manager runs the background tasks from
// this bundle, so they are defined here (answering from a notification, and
// projectProgress.ts).
import './src/features/notifications/answer.ts';
import './src/features/notifications/projectProgress.ts';
import 'expo-router/entry';
