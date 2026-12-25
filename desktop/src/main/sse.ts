// Parsing for the daemon's event stream (server-sent events). Kept apart from
// events.ts, which also imports electron and can't be loaded outside it.

// An event's data, and its id when it has one: the daemon gives both, or an id
// alone, to say where the stream is (api.EventsResume).
export interface StreamEvent {
  data?: string;
  id?: string;
}

// parseEvents splits the complete events off the front of buf and returns
// them, plus the incomplete rest.
export function parseEvents(buf: string): { events: StreamEvent[]; rest: string } {
  const events: StreamEvent[] = [];
  for (let end = buf.indexOf('\n\n'); end >= 0; end = buf.indexOf('\n\n')) {
    const fields = buf.slice(0, end).split('\n');
    const field = (name: string) => fields.filter((line) => line.startsWith(`${name}:`)).map((line) => line.slice(name.length + 1).replace(/^ /, ''));
    const data = field('data');
    const id = field('id').at(-1);
    if (data.length > 0 || id !== undefined) events.push({ ...(data.length > 0 ? { data: data.join('\n') } : {}), ...(id === undefined ? {} : { id }) });
    buf = buf.slice(end + 2);
  }
  return { events, rest: buf };
}
