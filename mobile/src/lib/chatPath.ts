// chatPath is the screen of a chat, by its ref: "web", "web/lead.prod", "web/agent-3".
export const chatPath = (ref: string) => `/chat/${ref.split('/').map(encodeURIComponent).join('/')}`;
