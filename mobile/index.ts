// The app's entry: answering from a notification first (its background task
// has to be defined as the JavaScript loads, screens or not), then the router.
import './src/features/notifications/answer.ts';
import 'expo-router/entry';
