import { createContext } from 'react';

// ChatRefContext is the chat a timeline is of, for a publish_page line to
// find its page among the project's, and a rich block to publish on Hatch
// from.
export const ChatRefContext = createContext('');

// ReadOnlyChatContext says the chat is only looked back at: a past agent's, a
// closed session's, or one on a computer that is offline (ChatTab).
export const ReadOnlyChatContext = createContext(false);
