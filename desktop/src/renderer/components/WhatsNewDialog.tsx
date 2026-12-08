import { ChevronLeft, ChevronRight } from 'lucide-react';
import { useEffect, useState } from 'react';
import { Markdown } from './chat/Markdown';
import { Button } from './ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from './ui/dialog';
import { useT } from '../lib/i18n';
import { releaseNotes, releaseNotesStart } from '../lib/whatsnew';
import { revealFeature, usePendingFeatures } from './FeatureDot';

// One version's notes at a time: opens on the running version (the newest when
// it isn't in the changelog) and steps through the others with prev/next, so
// only one section's markdown is ever rendered.
export function WhatsNewDialog({ open, onOpenChange, version }: { open: boolean; onOpenChange: (open: boolean) => void; version: string }) {
  const t = useT();
  const [index, setIndex] = useState(() => releaseNotesStart(version));
  useEffect(() => {
    if (open) setIndex(releaseNotesStart(version));
  }, [open, version]);
  const section = releaseNotes[index];
  // The new features not used yet, each with a dot where it lives: a row
  // here closes the dialog and points at that dot.
  const marked = usePendingFeatures();
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{t('shell.whatsNew.title')}</DialogTitle>
          <DialogDescription>{section ? t('shell.whatsNew.version', { version: section.version }) : t('shell.whatsNew.empty')}</DialogDescription>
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
        {open && section && (
          <>
            <div className="max-h-[50vh] overflow-y-auto pr-1">
              <Markdown text={section.body} />
            </div>
            <div className="flex items-center justify-between gap-2">
              <Button variant="ghost" size="sm" disabled={index >= releaseNotes.length - 1} onClick={() => setIndex(index + 1)}>
                <ChevronLeft className="size-4" />
                {t('shell.whatsNew.older')}
              </Button>
              <span className="font-mono text-[12px] text-faint">{index + 1} / {releaseNotes.length}</span>
              <Button variant="ghost" size="sm" disabled={index <= 0} onClick={() => setIndex(index - 1)}>
                {t('shell.whatsNew.newer')}
                <ChevronRight className="size-4" />
              </Button>
            </div>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
