// The Android progress notification of a project (ProjectProgressModule.kt):
// expo-notifications can't draw a progress bar, so this posts it itself. It
// is null on iOS, on the web and in a build without the module (Expo Go).
import { requireOptionalNativeModule } from 'expo-modules-core';

export interface ProgressNotification {
  // tag names the project's notification: the same tag updates it.
  tag: string;
  title: string;
  text: string;
  // subText is the small line by the app's name in its header.
  subText: string;
  done: number;
  total: number;
  // url opens on a tap (agentbox://…).
  url: string;
  // What the channel and the group summary are called, in the app's language.
  channelName: string;
  channelDescription: string;
  summary: string;
}

interface ProjectProgressModule {
  show(n: ProgressNotification): void;
  clear(tag: string, summary: string): void;
  shown(): string[];
}

export const ProjectProgress = requireOptionalNativeModule<ProjectProgressModule>('ProjectProgress');
