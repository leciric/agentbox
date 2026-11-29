import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { RotateCcw, ShieldAlert, ShieldCheck, ShieldQuestion, ShieldX } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT, type MessageKey } from '../lib/i18n';
import { cn, errorMessage } from '../lib/utils';
import { Input } from './ui/input';
import { Select, SelectOption } from './ui/select';
import { SettingRow } from './ui/settings';
import { Switch } from './ui/switch';
import { Tip } from './ui/tooltip';

const severityKeys: Record<string, MessageKey> = { high: 'adversarial.severity.high', medium: 'adversarial.severity.medium', low: 'adversarial.severity.low' };

// findingText is one finding as a line: how serious (in the app's language),
// where, what, and what would fix it. The summary and fix are the
// reviewer's own words.
export function findingText(t: (key: MessageKey) => string, f: T.AdversarialFinding): string {
  const at = f.file ? (f.line ? `${f.file}:${f.line}` : f.file) : '';
  const severity = severityKeys[f.severity] ? t(severityKeys[f.severity]) : f.severity;
  return [`[${severity}]`, at && `${at}:`, f.summary, f.fix && `(${f.fix})`].filter(Boolean).join(' ');
}

// AdversarialChip is the verdict of an agent's adversarial review
// (internal/daemon/adversarial.go) as a small pill, on its row in the agent
// list and on its finish card: ok, concerns, fail (or sent back to fix), or
// couldn't run. Its tooltip lists what the reviewer and the diff check found,
// and what the reviewer ran.
export function AdversarialChip({ review, className }: { review: T.AdversarialReview; className?: string }) {
  const t = useT();
  const findings = review.findings ?? [];
  const checks = review.checks ?? [];
  let Icon = ShieldCheck;
  let tone = 'bg-emerald-400/10 text-emerald-300 ring-emerald-400/25';
  let label = t('adversarial.ok');
  if (review.verdict === 'fail' && review.sentBack) {
    Icon = RotateCcw;
    tone = 'bg-amber-400/10 text-amber-300 ring-amber-400/25';
    label = t('adversarial.sentBack', { count: findings.length });
  } else if (review.verdict === 'fail') {
    Icon = ShieldX;
    tone = 'bg-rose-400/10 text-rose-300 ring-rose-400/30';
    label = t('adversarial.fail', { count: findings.length });
  } else if (review.verdict === 'concerns') {
    Icon = ShieldAlert;
    tone = 'bg-amber-400/10 text-amber-300 ring-amber-400/25';
    label = t('adversarial.concerns', { count: findings.length });
  } else if (review.verdict !== 'ok') {
    Icon = ShieldQuestion;
    tone = 'bg-surface-raised text-muted ring-line-strong';
    label = t('adversarial.error');
  }
  const lines = [
    t('adversarial.title') + (review.model ? ` · ${review.model}` : '') + (review.round > 1 ? ` · ${t('adversarial.secondRound')}` : ''),
    review.note,
    ...(findings.length ? [t('adversarial.findings'), ...findings.map((f) => `• ${findingText(t, f)}`)] : []),
    ...(checks.length ? [t('adversarial.checks', { count: checks.length }), ...checks.slice(0, 6).map((f) => `• ${findingText(t, f)}`)] : []),
    ...(review.ran?.length ? [t('adversarial.ran'), ...review.ran.slice(0, 4).map((c) => `• ${c}`)] : []),
  ].filter(Boolean);
  return (
    <Tip label={<span className="block max-w-96 whitespace-pre-line">{lines.join('\n')}</span>}>
      {/* A button, so the keyboard reaches it and its tooltip. */}
      <button
        type="button"
        className={cn('inline-flex shrink-0 cursor-default items-center gap-1 rounded-full px-1.5 py-px text-caption leading-4 ring-1 ring-inset outline-none focus-visible:ring-2 focus-visible:ring-brand-400', tone, className)}
        data-adversarial-verdict={review.verdict}
        aria-label={`${t('adversarial.title')}: ${label}`}
        onClick={(e) => e.stopPropagation()}
      >
        <Icon className="size-3 shrink-0" />
        {label}
      </button>
    </Tip>
  );
}

// AdversarialReviewSetting turns the adversarial review on for every
// project, and says where a failing verdict goes and which model reviews.
// Experimental, off unless turned on (Settings.adversarialReview).
export function AdversarialReviewSetting() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const on = settings.data?.adversarialReview ?? false;
  const disabled = save.isPending || settings.data === undefined;
  const saved = settings.data?.adversarialReviewModel ?? '';
  const [model, setModel] = useState(saved);
  useEffect(() => setModel(saved), [saved]);
  const saveModel = () => {
    if (model.trim() !== saved) save.mutate({ adversarialReviewModel: model.trim() });
  };
  return (
    <SettingRow
      label={t('settings.entry.adversarial-review.label')}
      htmlFor="adversarial-review"
      description={t('settings.adversarialReview.description')}
      details={t('settings.adversarialReview.details')}
      control={
        <Switch
          id="adversarial-review"
          data-adversarial-review
          aria-label={t('settings.entry.adversarial-review.label')}
          disabled={disabled}
          checked={on}
          onCheckedChange={(next) => save.mutate({ adversarialReview: next })}
        />
      }
    >
      {on && (
        <div className="grid gap-3 @lg:grid-cols-2" data-adversarial-review-options>
          <label className="flex min-w-0 flex-col gap-1 text-caption text-subtle">
            {t('settings.adversarialReview.route')}
            <Select
              data-adversarial-review-route
              aria-label={t('settings.adversarialReview.route')}
              disabled={disabled}
              value={settings.data?.adversarialReviewRoute || 'lead'}
              onChange={(next) => save.mutate({ adversarialReviewRoute: next })}
            >
              <SelectOption value="lead">{t('settings.adversarialReview.routeLead')}</SelectOption>
              <SelectOption value="agent">{t('settings.adversarialReview.routeAgent')}</SelectOption>
            </Select>
          </label>
          <label className="flex min-w-0 flex-col gap-1 text-caption text-subtle">
            {t('settings.adversarialReview.model')}
            <Input
              data-adversarial-review-model
              value={model}
              placeholder={t('settings.adversarialReview.modelPlaceholder')}
              disabled={disabled}
              onChange={(e) => setModel(e.target.value)}
              onBlur={saveModel}
              onKeyDown={(e) => {
                if (e.key === 'Enter') saveModel();
              }}
            />
          </label>
        </div>
      )}
    </SettingRow>
  );
}
