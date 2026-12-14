import { ChevronLeft, ChevronRight } from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';
import { Markdown } from './chat/Markdown';
import { Button } from './ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from './ui/dialog';
import { useT } from '../lib/i18n';
import { arrowMove, movePage, type PageMove } from '../lib/changelog';
import { releaseNotesPages } from '../lib/whatsnew';
import { revealFeature, usePendingFeatures } from './FeatureDot';

// One page of notes at a time: opens on the running version (the newest when
// it isn't in the notes) and steps through the others. Page 1 is the newest,
// so Newer is on the left and Older on the right, and → (like the button on
// its side) counts up through older versions. `since`, the version What's new
// was last seen at before an update, makes the first page every version since
// it, so skipping several nightlies shows all of them.
export function WhatsNewDialog({ open, onOpenChange, version, since }: { open: boolean; onOpenChange: (open: boolean) => void; version: string; since?: string }) {
  const t = useT();
  const { pages, start } = useMemo(() => releaseNotesPages(version, since), [version, since]);
  const [index, setIndex] = useState(start);
  useEffect(() => {
    if (open) setIndex(start);
  }, [open, start]);
  const page = pages[index];
  const go = (move: PageMove) => setIndex((i) => movePage(i, pages.length, move));
  // The new features not used yet, each with a dot where it lives: a row
  // here closes the dialog and points at that dot.
  const marked = usePendingFeatures();
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="max-w-xl"
        onKeyDown={(e) => {
          // Plain arrows only: ← to Newer, → to Older, as the buttons sit.
          if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
          const move = arrowMove(e.key);
          if (!move) return;
          e.preventDefault();
          go(move);
        }}
      >
        <DialogHeader>
          <DialogTitle>{t('shell.whatsNew.title')}</DialogTitle>
          <DialogDescription>
            {!page
              ? t('shell.whatsNew.empty')
              : page.length > 1
                ? t('shell.whatsNew.since', { version: page[0].version, since: since ?? '' })
                : t('shell.whatsNew.version', { version: page[0].version })}
          </DialogDescription>
        </DialogHeader>
        {marked.length > 0 && (
          <div className="rounded-lg border border-line bg-surface-faint px-3 py-2.5" data-whats-new-dots>
            <p className="flex items-center gap-2 text-ui text-secondary">
              <span className="size-2 shrink-0 rounded-full bg-brand-400" />
              {t('featureDots.whatsNew', { count: marked.length })}
            </p>
            <ul className="mt-1.5 grid gap-0.5">
              {marked.map((f) => (
                <li key={f.id}>
                  <button
                    type="button"
                    className="w-full rounded-md px-2 py-1 text-left text-caption text-tertiary hover:bg-surface hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400/50"
                    onClick={() => {
                      onOpenChange(false);
                      revealFeature(f);
                    }}
                    data-whats-new-dot={f.id}
                  >
                    {t(f.hint)}
                    <span className="ml-1.5 font-mono text-micro text-faint">{f.version}</span>
                  </button>
                </li>
              ))}
            </ul>
          </div>
        )}
        {open && page && (
          <>
            <div className="grid max-h-[50vh] gap-5 overflow-y-auto pr-1" data-whats-new-page>
              {page.map((section) => (
                <div key={section.version}>
                  {page.length > 1 && <h3 className="mb-1 font-mono text-caption font-semibold text-faint">{section.version}</h3>}
                  {section.body ? <Markdown text={section.body} /> : <p className="text-ui text-subtle">{t('shell.whatsNew.nothingUserFacing')}</p>}
                </div>
              ))}
            </div>
            <div className="flex items-center justify-between gap-2">
              <Button variant="ghost" size="sm" disabled={index <= 0} onClick={() => go('newer')} data-whats-new-newer>
                <ChevronLeft className="size-4" />
                {t('shell.whatsNew.newer')}
              </Button>
              <span className="font-mono text-[12px] text-faint">{index + 1} / {pages.length}</span>
              <Button variant="ghost" size="sm" disabled={index >= pages.length - 1} onClick={() => go('older')} data-whats-new-older>
                {t('shell.whatsNew.older')}
                <ChevronRight className="size-4" />
              </Button>
            </div>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
