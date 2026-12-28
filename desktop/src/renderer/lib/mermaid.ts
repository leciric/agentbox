import type { Mermaid } from 'mermaid';

// drawMermaid draws a ```mermaid block as SVG, in the window's mode. mermaid
// is a megabyte or two of JavaScript, so it loads the first time a chat has a
// diagram to draw. It runs at securityLevel strict (no click handlers), which a
// diagram's text can't change; labels are SVG text, never HTML, since mermaid
// 13 has HTML labels only in a plugin we don't install; and the chat shows what it draws as an
// <img>, where nothing in it runs or loads.
//
// One diagram is drawn at a time, since mermaid keeps one configuration, and
// the last ones drawn are kept: a chat redraws its history as it scrolls.

const KEEP = 64;

// MermaidLoadError is mermaid itself not loading, rather than a diagram it
// couldn't draw: worth a retry, which loads it again.
export class MermaidLoadError extends Error {}
const drawn = new Map<string, Promise<string>>();
let mermaid: Promise<Mermaid> | undefined;
let queue: Promise<unknown> = Promise.resolve();
let next = 0;

const darkTheme = {
  background: '#18181b',
  primaryColor: '#312e81',
  primaryTextColor: '#e4e4e7',
  primaryBorderColor: '#818cf8',
  secondaryColor: '#3f3f46',
  tertiaryColor: '#27272a',
  lineColor: '#a1a1aa',
  textColor: '#e4e4e7',
  noteBkgColor: '#422006',
  noteTextColor: '#fde68a',
  pie1: '#6366f1',
  pie2: '#f59e0b',
  pie3: '#10b981',
  pie4: '#ec4899',
  pie5: '#06b6d4',
  pie6: '#a3e635',
  pie7: '#f97316',
  pie8: '#8b5cf6',
  pieStrokeColor: '#18181b',
  pieOuterStrokeColor: '#3f3f46',
  pieSectionTextColor: '#ffffff',
  pieTitleTextColor: '#e4e4e7',
  pieLegendTextColor: '#d4d4d8',
};

// withoutOutsideImages takes the address off every image a drawing would load:
// a flowchart's `@{ img: … }` node writes one. The chat's <img> loads nothing,
// but a published page holds the SVG itself, where a viewer's browser would.
// An image inside the drawing (data:) stays, and so do links, which load
// nothing until they are clicked. Attributes are read whole, so one's text
// can't pass for another.
function withoutOutsideImages(svg: string): string {
  return svg.replace(/<(?!a[\s>])[a-z](?:[^>"']|"[^"]*"|'[^']*')*>/gi, (tag) =>
    tag.replace(/\s+([\w:.-]+)\s*=\s*("[^"]*"|'[^']*')/g, (attr, name: string, value: string) =>
      /^(xlink:)?href$/i.test(name) && !/^["'](#|data:image\/)/i.test(value) ? '' : attr,
    ),
  );
}

export function drawMermaid(source: string, mode: 'dark' | 'light'): Promise<string> {
  const key = `${mode}\0${source}`;
  const had = drawn.get(key);
  if (had) {
    drawn.delete(key);
    drawn.set(key, had);
    return had;
  }
  const svg = queue.then(async () => {
    mermaid ??= import('mermaid').then((m) => m.default);
    let m: Mermaid;
    try {
      m = await mermaid;
    } catch (err) {
      mermaid = undefined;
      throw new MermaidLoadError(err instanceof Error ? err.message : String(err));
    }
    m.initialize({
      startOnLoad: false,
      securityLevel: 'strict',
      // mermaid's own dark theme draws a pie's first slices near black: the
      // base theme, dark, with the app's colours, keeps every slice and
      // label readable on the chat's background.
      ...(mode === 'dark' ? { theme: 'base' as const, darkMode: true, themeVariables: darkTheme } : { theme: 'default' as const }),
      // Pinned, so a new default in mermaid can't rearrange every diagram. It
      // is also a layout mermaid has built in: the others are packages we
      // don't install.
      layout: 'dagre',
      // A font every machine has: the SVG is measured here and drawn as an
      // <img>, which can't use the app's own fonts.
      fontFamily: 'ui-sans-serif, system-ui, sans-serif',
      // Colours written out, not as CSS variables and color(from …): nothing
      // can restyle an <img>, and an older phone's browser can't read those.
      output: { cssVariables: false },
    });
    const { svg } = await m.render(`agentbox-mermaid-${next++}`, source);
    return withoutOutsideImages(svg);
  });
  queue = svg.catch(() => {});
  drawn.set(key, svg);
  svg.catch(() => drawn.delete(key));
  for (const k of drawn.keys()) {
    if (drawn.size <= KEEP) break;
    drawn.delete(k);
  }
  return svg;
}
