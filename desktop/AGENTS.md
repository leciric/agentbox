# Desktop app

## Translation

**The app's text is translated** (`desktop/src/shared/i18n`): every user-visible string in the
desktop app is a key in `en-US.ts` and `pt-BR.ts`, shown with `useT()`/`t()` from
`renderer/lib/i18n.tsx`; `i18n.test.ts` and the typecheck fail when pt-BR lacks a key. A language
is a catalog file plus a line in `languages.ts`. The CLI, the brief and the chats stay in English.

## Previewing the rail and the sidebar

Both are narrow fixed-width columns, prone to overflow: a `<pre>`, an unbroken URL, or any flex/grid
child without `min-w-0` widens them. `desktop/src/renderer/dev/preview.tsx` renders both against
fixtures built to trigger that (`dev/fixtures.ts`); it isn't part of the app build.

```bash
npm --prefix desktop run preview                                    # serve it, print the URL
npm --prefix desktop run preview -- --shots out                     # screenshot every scenario in dev/scenarios.json
npm --prefix desktop run preview -- --shots out --against HEAD~1    # and before/after against another commit
npm --prefix desktop run preview -- --shots out --lang pt-BR           # in another language; overflow is reported
npm --prefix desktop run preview -- --shots out --only window-         # only the whole app at window sizes (1920×1080, portrait, 800×600, 480)
```

`?app=project` (or `home`, `pulls`, `agent-99`, `settings`) renders the whole App, where below `lg`
the sidebar and below `xl` the rail become drawers; a page wider than its window is reported too.

A scenario is a URL (`?open=agent-99&theme=light`, see the comment atop `preview.tsx`). `--against`
checks the ref out into a throwaway worktree (refs after #82 only). It uses `/usr/bin/chromium` when
present, else `npx playwright install chromium` once.

`--shots` is for overflow and before/after checks. Proof for a PR is a recording plus `agentbox media
screenshot` of the preview in the agent's display, made by the desktop subagent.
