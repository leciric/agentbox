// What a person wrote in a message of the chat, for both apps (the phone app
// imports it too). A message from a pull request comment (T.ChatItem.steer) has
// in its text what the agent reads: the comment, and what AgentBox says of it.
import type * as T from './api.ts';

export const ownWords = (item: Pick<T.ChatItem, 'text' | 'steer'>): string => item.steer?.text ?? item.text ?? '';

// isYours says a message is one this app's own user sent: what "you" means in a
// chat, for both apps. The daemon has settled whose it is before the app
// sees it: a message with no author is this app's user's, on the computer
// that has the project and on a paired AgentBox alike, whose own daemon takes
// its author off its messages and puts the owner on the owner's (remapPeople,
// internal/daemon/sharepeople.go). A comment on the agent's pull request is
// never yours.
export const isYours = (it: Pick<T.ChatItem, 'kind' | 'author'> & { steer?: T.ChatSteer }): boolean =>
  (it.kind === 'user' || it.kind === 'aside') && !it.author?.id && !it.steer;
