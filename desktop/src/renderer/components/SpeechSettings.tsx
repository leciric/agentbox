// Settings → Speech: what dictation transcribes with (a local model the
// daemon runs, or a cloud provider with the user's key), the language it
// listens for, and the voice read aloud speaks with. The models download into
// the daemon's data directory (internal/speech); the keys are stored sealed
// there and never read back.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, Download, LoaderCircle, Play, Square, Trash2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useLanguage, useT, type MessageKey } from '../lib/i18n';
import { readAloud, stopReading, useReading } from '../lib/readAloud';
import { formatBytes, localVoices } from '../lib/speech';
import { cn, errorMessage } from '../lib/utils';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Input } from './ui/input';
import { Select, SelectOption } from './ui/select';
import { SettingNote, SettingRow } from './ui/settings';

// The catalog's descriptions, in the app's words.
const modelDescription: Record<string, MessageKey> = {
  'whisper-tiny': 'speech.model.whisperTiny',
  'whisper-small': 'speech.model.whisperSmall',
  'whisper-large-v3-turbo': 'speech.model.whisperTurbo',
  'parakeet-tdt-0.6b-v3': 'speech.model.parakeet',
  'silero-vad': 'speech.model.silero',
  'kokoro-v1.0': 'speech.model.kokoro',
  'piper-en-us-lessac': 'speech.model.piperEn',
  'piper-pt-br-faber': 'speech.model.piperPt',
};

// The languages dictation offers to listen for; "" lets the model tell.
const languages = ['', 'en', 'pt', 'es', 'fr', 'de', 'it', 'nl', 'pl', 'ja', 'zh'] as const;

export function useSpeech() {
  return useQuery({ queryKey: ['speech'], queryFn: api.speech, staleTime: 30_000 });
}

function useSpeechChange() {
  const queryClient = useQueryClient();
  return (status: T.SpeechStatus) => queryClient.setQueryData(['speech'], status);
}

function useUpdate() {
  const set = useSpeechChange();
  return useMutation({ mutationFn: api.updateSpeech, onSuccess: set, onError: (err) => toast.error(errorMessage(err)) });
}

// DictationEngine picks what transcribes: a local model or a cloud provider.
export function DictationEngine() {
  const t = useT();
  const speech = useSpeech();
  const update = useUpdate();
  const s = speech.data;
  if (!s) return null;
  return (
    <SettingRow
      label={t('speech.engine.label')}
      description={t('speech.engine.description')}
      data-speech-engine
      control={
        <Select value={s.settings.engine} onChange={(engine) => update.mutate({ engine })} aria-label={t('speech.engine.label')} className="w-full">
          <SelectOption value="local">{t('speech.engine.local')}</SelectOption>
          {s.cloud.map((c) => (
            <SelectOption key={c.provider} value={c.provider}>
              {t('speech.engine.cloud', { name: c.name })}
            </SelectOption>
          ))}
        </Select>
      }
    >
      {!s.dictation && (
        <SettingNote tone="warning">
          {s.settings.engine === 'local' ? t('speech.engine.needModel') : t('speech.engine.needKey')}
        </SettingNote>
      )}
    </SettingRow>
  );
}

// SpeechLanguage is what dictation listens for.
export function SpeechLanguage() {
  const t = useT();
  const speech = useSpeech();
  const update = useUpdate();
  if (!speech.data) return null;
  return (
    <SettingRow
      label={t('speech.language.label')}
      description={t('speech.language.description')}
      data-speech-language
      control={
        <Select value={speech.data.settings.language} onChange={(language) => update.mutate({ language })} aria-label={t('speech.language.label')} className="w-full">
          {languages.map((l) => (
            <SelectOption key={l} value={l}>
              {l === '' ? t('speech.language.auto') : languageName(l)}
            </SelectOption>
          ))}
        </Select>
      }
    />
  );
}

function languageName(code: string): string {
  try {
    const name = new Intl.DisplayNames([document.documentElement.lang || 'en'], { type: 'language' }).of(code);
    return name ? name.charAt(0).toLocaleUpperCase() + name.slice(1) : code;
  } catch {
    return code;
  }
}

// SpeechModels lists the catalog's models of a kind, each with its download.
export function SpeechModels({ kind }: { kind: 'transcription' | 'voice' }) {
  const t = useT();
  const speech = useSpeech();
  const update = useUpdate();
  const set = useSpeechChange();
  const download = useMutation({ mutationFn: api.downloadSpeechModel, onSuccess: set, onError: (err) => toast.error(errorMessage(err)) });
  const remove = useMutation({ mutationFn: api.removeSpeechModel, onSuccess: set, onError: (err) => toast.error(errorMessage(err)) });
  const s = speech.data;
  if (!s) return null;
  const models = s.models.filter((m) => m.kind === kind);
  const firstDownload = s.runtime.state !== 'ready';
  return (
    <div className="grid gap-2 px-5 py-4" data-speech-models={kind}>
      {!s.local && <SettingNote tone="warning">{t('speech.models.noLocal')}</SettingNote>}
      {s.local && firstDownload && <SettingNote>{t('speech.models.engineNote', { size: formatBytes(s.runtime.size) })}</SettingNote>}
      {s.runtime.state === 'downloading' && <Progress model={s.runtime} label={t('speech.models.engine')} />}
      {models.map((m) => {
        const inUse = kind === 'transcription' ? s.settings.engine === 'local' && s.model === m.id : s.settings.voice.startsWith(`${m.id}/`);
        return (
          <div key={m.id} className="grid gap-2 rounded-lg border border-line-faint px-3 py-2.5" data-speech-model={m.id} data-state={m.state}>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2 text-ui font-medium text-primary">
                  {m.name}
                  {m.recommended && <Badge variant="brand">{t('speech.models.recommended')}</Badge>}
                  {inUse && m.state === 'ready' && (
                    <Badge variant="success">
                      <Check />
                      {t('speech.models.inUse')}
                    </Badge>
                  )}
                </div>
                <div className="text-caption leading-relaxed text-subtle">
                  {modelDescription[m.id] ? t(modelDescription[m.id]) : m.description} · {formatBytes(m.size)}
                </div>
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                {m.state === 'ready' && kind === 'transcription' && !inUse && (
                  <Button size="sm" variant="secondary" onClick={() => update.mutate({ model: m.id, engine: 'local' })} data-speech-use={m.id}>
                    {t('speech.models.use')}
                  </Button>
                )}
                {m.state === 'missing' && (
                  <Button size="sm" variant="secondary" disabled={!s.local || download.isPending} onClick={() => download.mutate(m.id)} data-speech-download={m.id}>
                    <Download />
                    {t('speech.models.download')}
                  </Button>
                )}
                {m.state !== 'missing' && (
                  <Button
                    size="sm"
                    variant="danger"
                    aria-label={m.state === 'downloading' ? t('speech.models.cancel') : t('speech.models.remove')}
                    onClick={() => remove.mutate(m.id)}
                    data-speech-remove={m.id}
                  >
                    {m.state === 'downloading' ? <Square /> : <Trash2 />}
                    {m.state === 'downloading' ? t('speech.models.cancel') : t('speech.models.remove')}
                  </Button>
                )}
              </div>
            </div>
            {m.state === 'downloading' && <Progress model={m} />}
            {m.error && <SettingNote tone="error">{t('speech.models.failed', { error: m.error })}</SettingNote>}
          </div>
        );
      })}
    </div>
  );
}

function Progress({ model, label }: { model: T.SpeechModel; label?: string }) {
  const t = useT();
  const pct = model.size ? Math.min(100, Math.round((model.downloaded / model.size) * 100)) : 0;
  return (
    <div className="grid gap-1" data-speech-progress={model.id}>
      <div className="h-1.5 overflow-hidden rounded-full bg-surface-strong">
        <div className="h-full rounded-full bg-brand-500 transition-[width]" style={{ width: `${pct}%` }} />
      </div>
      <div className="text-caption tabular-nums text-faint">
        {label ? `${label} · ` : ''}
        {t('speech.models.progress', { done: formatBytes(model.downloaded), total: formatBytes(model.size), pct })}
      </div>
    </div>
  );
}

// CloudKeys sets each provider's key: written, never shown again.
export function CloudKeys() {
  const t = useT();
  const speech = useSpeech();
  const set = useSpeechChange();
  const [draft, setDraft] = useState<Record<string, string>>({});
  const save = useMutation({
    mutationFn: ({ provider, value }: { provider: string; value: string }) => api.setSpeechKey(provider, value),
    onSuccess: (status, { provider }) => {
      set(status);
      setDraft((d) => ({ ...d, [provider]: '' }));
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  if (!speech.data) return null;
  return (
    <div className="grid gap-3 px-5 py-4" data-speech-keys>
      <div className="text-caption leading-relaxed text-subtle">{t('speech.keys.description')}</div>
      {speech.data.cloud.map((c) => (
        <div key={c.provider} className="flex flex-wrap items-center gap-2" data-speech-key={c.provider}>
          <span className="w-24 shrink-0 text-ui font-medium text-primary">{c.name}</span>
          <Input
            type="password"
            autoComplete="off"
            className="min-w-0 flex-1 basis-48"
            placeholder={c.keySet ? t('speech.keys.replace') : t('speech.keys.placeholder')}
            aria-label={t('speech.keys.label', { name: c.name })}
            value={draft[c.provider] ?? ''}
            onChange={(e) => setDraft((d) => ({ ...d, [c.provider]: e.target.value }))}
          />
          <Button size="sm" variant="secondary" disabled={!draft[c.provider]?.trim() || save.isPending} onClick={() => save.mutate({ provider: c.provider, value: draft[c.provider].trim() })}>
            {t('common.save')}
          </Button>
          {c.keySet && (
            <>
              <Badge variant="success">
                <Check />
                {t('speech.keys.set')}
              </Badge>
              <Button size="sm" variant="danger" onClick={() => save.mutate({ provider: c.provider, value: '' })}>
                {t('speech.models.remove')}
              </Button>
            </>
          )}
        </div>
      ))}
    </div>
  );
}

// useSystemVoices is the browser's voices, which arrive after a moment, and
// whether they have had that moment (voiceschanged, or a short wait), so a
// computer with none isn't told so before they could load.
function useSystemVoices(): { voices: SpeechSynthesisVoice[]; loaded: boolean } {
  const [voices, setVoices] = useState<SpeechSynthesisVoice[]>(() => window.speechSynthesis?.getVoices() ?? []);
  const [waited, setWaited] = useState(false);
  useEffect(() => {
    const synth = window.speechSynthesis;
    if (!synth) {
      setWaited(true);
      return;
    }
    const load = () => {
      setVoices(synth.getVoices());
      setWaited(true);
    };
    const timer = setTimeout(load, 1000);
    synth.addEventListener('voiceschanged', load);
    setVoices(synth.getVoices());
    return () => {
      clearTimeout(timer);
      synth.removeEventListener('voiceschanged', load);
    };
  }, []);
  return { voices, loaded: voices.length > 0 || waited };
}

// ReadAloudVoice picks read aloud's voice, with a sample to hear it.
export function ReadAloudVoice() {
  const t = useT();
  const language = useLanguage();
  const speech = useSpeech();
  const update = useUpdate();
  const { voices: system, loaded: voicesLoaded } = useSystemVoices();
  const reading = useReading();
  const s = speech.data;
  if (!s) return null;
  const local = localVoices(s);
  const sampling = reading?.id === 'speech-sample';
  const sample = () => {
    if (sampling) return stopReading();
    readAloud('speech-sample', t('speech.voice.sampleText'), {
      settings: s.settings,
      language,
      codeBlock: '',
      noVoice: t('chat.readAloud.noVoice'),
      onError: (message) => toast.error(t('chat.readAloud.failed', { message })),
    });
  };
  return (
    <SettingRow
      label={t('speech.voice.label')}
      description={t('speech.voice.description')}
      data-speech-voice
      control={
        <div className="flex w-full items-center gap-1.5">
          <Select value={s.settings.voice} onChange={(voice) => update.mutate({ voice })} aria-label={t('speech.voice.label')} className="min-w-0 flex-1">
            <SelectOption value="system">{t('speech.voice.system')}</SelectOption>
            {local.map((v) => (
              <SelectOption key={v.ref} value={v.ref}>
                {`${v.name} · ${v.language} · ${v.model}`}
              </SelectOption>
            ))}
          </Select>
          <Button size="icon-sm" variant="secondary" aria-label={sampling ? t('chat.readAloud.stop') : t('speech.voice.sample')} onClick={sample} data-speech-sample>
            {sampling && reading?.loading ? <LoaderCircle className="animate-spin" /> : sampling ? <Square /> : <Play />}
          </Button>
        </div>
      }
    >
      {s.settings.voice === 'system' && system.length > 0 && (
        <div className={cn('flex flex-wrap items-center gap-2')}>
          <span className="text-caption text-subtle">{t('speech.voice.systemPick')}</span>
          <Select
            value={s.settings.systemVoice}
            onChange={(systemVoice) => update.mutate({ systemVoice })}
            aria-label={t('speech.voice.systemPick')}
            className="min-w-0 flex-1 basis-48"
          >
            <SelectOption value="">{t('speech.voice.systemDefault')}</SelectOption>
            {system.map((v) => (
              <SelectOption key={v.voiceURI} value={v.voiceURI}>
                {`${v.name} (${v.lang})`}
              </SelectOption>
            ))}
          </Select>
        </div>
      )}
      {s.settings.voice === 'system' && voicesLoaded && system.length === 0 && <SettingNote tone="warning">{t('speech.voice.noSystem')}</SettingNote>}
      {s.settings.voice !== 'system' && !s.readAloud && <SettingNote tone="warning">{t('speech.voice.notReady')}</SettingNote>}
    </SettingRow>
  );
}
