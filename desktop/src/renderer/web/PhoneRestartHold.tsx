// What waits for you after AgentBox stopped unexpectedly, on the phone's
// Home: the same hold the desktop's notice shows
// (components/RestartHoldNotice.tsx), and Resume all with the "chat" scope.
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { LoaderCircle, Play } from 'lucide-react';
import { useRestartHold, waitingText } from '../components/RestartHoldNotice';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { errorMessage } from '../lib/utils';
import { SheetButton } from './PhoneSheet';

export function PhoneRestartHold({ control }: { control: boolean }) {
  const t = useT();
  const hold = useRestartHold();
  const queryClient = useQueryClient();
  const resume = useMutation({ mutationFn: api.resumeAll, onSettled: () => void queryClient.invalidateQueries({ queryKey: ['restartHold'] }) });
  const waiting = hold && waitingText(t, hold);
  if (!waiting) return null;
  return (
    <section className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-1.5 rounded-2xl border border-amber-500/40 bg-amber-500/10 px-3 py-3" role="status" data-phone-restart-hold={hold.unexpected ? 'unexpected' : 'too-often'}>
      <p className="text-body font-medium text-primary">{t(hold.unexpected ? 'shell.app.restartHoldUnexpected' : 'shell.app.restartHoldTooOften')}</p>
      <p className="text-caption text-secondary">{waiting}</p>
      {hold.why && <p className="break-words text-caption text-secondary">{t('shell.app.restartHoldWhy', { why: hold.why })}</p>}
      {resume.error && <p className="break-words text-caption text-rose-300">{errorMessage(resume.error)}</p>}
      {control ? (
        <div className="mt-1 flex">
          <SheetButton primary disabled={resume.isPending} icon={resume.isPending ? <LoaderCircle className="size-4 animate-spin" /> : <Play className="size-4" />} onClick={() => resume.mutate()} data-phone-resume-all>
            {t(resume.isPending ? 'shell.app.restartHoldResuming' : 'shell.app.restartHoldResumeAll')}
          </SheetButton>
        </div>
      ) : (
        <p className="text-caption text-subtle">{t('web.phone.restartHoldOnComputer')}</p>
      )}
    </section>
  );
}
