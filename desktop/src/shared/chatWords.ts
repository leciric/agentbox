// What a person wrote in a message of the chat, for both apps (the phone app
// imports it too). A message from a pull request comment (T.ChatItem.steer) has
// in its text what the agent reads: the comment, and what AgentBox says of it.
import type * as T from './api.ts';

export const ownWords = (item: Pick<T.ChatItem, 'text' | 'steer'>): string => item.steer?.text ?? item.text ?? '';
