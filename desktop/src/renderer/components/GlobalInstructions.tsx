import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { toast } from 'sonner';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { Button } from './ui/button';
import { Panel } from './ui/card';
import { Textarea } from './ui/input';

// GlobalInstructions is Settings → Instructions: one text the user writes once,
// folded into the brief of every agent and every project's chat, in every
// project, before the project's notes (state.GlobalInstructions). The daemon
// caps its length, since it is resent with every model call; the counter says
// so before a save is refused.
export function GlobalInstructions() {
  const t = useT();
  const queryClient = useQueryClient();
  const instructions = useQuery({ queryKey: ['instructions'], queryFn: api.instructions });
  const saved = instructions.data?.text ?? '';
  const limit = instructions.data?.limit ?? 0;
  const [draft, setDraft] = useState<string | null>(null);
  const text = draft ?? saved;
  const dirty = draft !== null && draft.trim() !== saved;
  const length = [...text.trim()].length;
  const over = limit > 0 && length > limit;
  const save = useMutation({
    mutationFn: () => api.saveInstructions(text),
    onSuccess: async (updated) => {
      setDraft(null);
      queryClient.setQueryData(['instructions'], updated);
      await queryClient.invalidateQueries({ queryKey: ['brief'] });
      toast(updated.text ? t('settings.instructions.saved') : t('settings.instructions.cleared'));
    },
  });

  return (
    <Panel className="p-4" data-global-instructions>
      <Textarea
        aria-label={t('settings.section.instructions.title')}
        className="min-h-44 font-mono text-ui"
        spellCheck={false}
        value={text}
        placeholder={t('settings.instructions.placeholder')}
        onChange={(event) => setDraft(event.target.value)}
      />
      <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-subtle">
        <span>
          {dirty
            ? t('settings.instructions.unsaved')
            : instructions.data?.updatedAt
              ? t('settings.instructions.savedAgo', { when: timeAgo(instructions.data.updatedAt) })
              : instructions.isPending
                ? t('common.loading')
                : t('settings.instructions.none')}
        </span>
        {limit > 0 && (
          <>
            <span>·</span>
            <span className={cn('tabular-nums', over && 'text-rose-300')}>{t('settings.instructions.count', { n: length, limit })}</span>
          </>
        )}
        <span className="ml-auto flex gap-2">
          <Button variant="ghost" size="sm" disabled={!dirty || save.isPending} onClick={() => setDraft(null)}>
            {t('project.notes.revert')}
          </Button>
          <Button size="sm" disabled={!dirty || over || save.isPending} onClick={() => save.mutate()}>
            {save.isPending ? t('common.saving') : t('common.save')}
          </Button>
        </span>
      </div>
      {over && <p className="mt-2 text-xs text-rose-300">{t('settings.instructions.tooLong', { over: length - limit, limit })}</p>}
      {instructions.error && <p className="mt-2 text-xs text-rose-300">{errorMessage(instructions.error)}</p>}
      {save.error && <p className="mt-2 text-xs text-rose-300">{errorMessage(save.error)}</p>}
    </Panel>
  );
}
