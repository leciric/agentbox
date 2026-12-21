import { useQuery } from '@tanstack/react-query';
import { LoaderCircle, Square, Volume2 } from 'lucide-react';
import { toast } from 'sonner';
import { api } from '../../lib/api';
import { useLanguage, useT } from '../../lib/i18n';
import { readAloud, stopReading, useReading } from '../../lib/readAloud';
import { Tip } from '../ui/tooltip';

// ReadAloudButton reads an assistant message aloud, with the voice chosen in
// Settings → Speech (the system's when the local one isn't downloaded), and
// stops it on a second click.
export function ReadAloudButton({ id, text }: { id: string; text: string }) {
  const t = useT();
  const language = useLanguage();
  const status = useQuery({ queryKey: ['speech'], queryFn: api.speech, staleTime: 30_000, retry: false });
  const reading = useReading();
  const mine = reading?.id === id;
  const label = mine ? t('chat.readAloud.stop') : t('chat.readAloud.read');
  return (
    <Tip label={label}>
      <button
        aria-label={label}
        aria-pressed={mine}
        data-read-aloud
        className="flex size-6 items-center justify-center rounded-md transition hover:bg-surface-raised hover:text-tertiary aria-pressed:text-brand-400"
        onClick={() => {
          if (mine) return stopReading();
          const settings = status.data?.settings;
          readAloud(id, text, {
            settings: settings && !status.data?.readAloud ? { ...settings, voice: 'system' } : settings,
            language,
            codeBlock: t('chat.readAloud.codeBlock'),
            noVoice: t('chat.readAloud.noVoice'),
            onError: (message) => toast.error(t('chat.readAloud.failed', { message })),
          });
        }}
      >
        {mine && reading.loading ? <LoaderCircle className="size-3.5 animate-spin" /> : mine ? <Square className="size-3 fill-current" /> : <Volume2 className="size-3.5" />}
      </button>
    </Tip>
  );
}
