// Settings → Models, "Claude models": which models every Claude model menu
// offers. The daemon applies it (internal/state/claudemodels.go), so the
// menus here, the composer's, the phone's and the lead's all read the result.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Trash2 } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { choiceName } from '../lib/modelChoices';
import { errorMessage } from '../lib/utils';
import { Button } from './ui/button';
import { Field, Input } from './ui/input';
import { SettingNote, SettingRow } from './ui/settings';
import { Switch } from './ui/switch';

function useSave() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
}

// ClaudeModelList lists the menu with its hidden models, each with a switch.
// The menu's "default" is no model but the tool's own choice, and stays.
export function ClaudeModelList() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const save = useSave();
  const models = settings.data?.claudeModels ?? [];
  return (
    <SettingRow
      label={t('settings.entry.claude-model-list.label')}
      description={t('settings.claudeModels.description')}
      details={t('settings.claudeModels.details')}
    >
      <ul data-claude-models className="divide-y divide-line-faint rounded-lg border border-line-faint">
        {models.map((m) => {
          const name = choiceName(m);
          return (
            <li key={m.value} data-claude-model={m.value} className="flex items-center gap-3 px-3 py-2">
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5 text-ui text-primary">
                  <span className="min-w-0 truncate">{name}</span>
                  {m.added && (
                    <span className="shrink-0 rounded-full bg-brand-400/15 px-1.5 py-px text-caption font-medium text-brand-300">{t('settings.claudeModels.added')}</span>
                  )}
                </div>
                {m.value !== name && <div className="truncate font-mono text-caption text-subtle">{m.value}</div>}
              </div>
              {m.added && (
                <Button
                  size="icon"
                  variant="ghost"
                  data-remove-claude-model
                  aria-label={t('settings.claudeModels.remove', { name })}
                  title={t('settings.claudeModels.remove', { name })}
                  disabled={save.isPending}
                  onClick={() => save.mutate({ removeClaudeModel: m.value }, { onSuccess: () => toast(t('settings.claudeModels.removedToast', { name })) })}
                >
                  <Trash2 className="size-3.5" />
                </Button>
              )}
              {m.value === 'default' ? (
                <span className="shrink-0 text-caption text-subtle">{t('settings.claudeModels.alwaysShown')}</span>
              ) : (
                <Switch
                  aria-label={t('settings.claudeModels.show', { name })}
                  disabled={save.isPending}
                  checked={!m.hidden}
                  onCheckedChange={(on) => save.mutate(on ? { showClaudeModel: m.value } : { hideClaudeModel: m.value })}
                />
              )}
            </li>
          );
        })}
      </ul>
      {settings.data && !settings.data.claudeMenuKnown && <SettingNote>{t('settings.claudeModels.unknown')}</SettingNote>}
    </SettingRow>
  );
}

// AddClaudeModel puts a model on the menus by its id, before Claude Code or
// this AgentBox has heard of it. What it can't do is make it run: the note
// says who may refuse it.
export function AddClaudeModel() {
  const t = useT();
  const save = useSave();
  const [value, setValue] = useState('');
  const [name, setName] = useState('');
  const id = value.trim();
  const submit = () => {
    if (!id || save.isPending) return;
    save.mutate(
      { addClaudeModel: { value: id, name: name.trim() || undefined } },
      {
        onSuccess: () => {
          toast(t('settings.claudeModels.addedToast', { name: name.trim() || id }));
          setValue('');
          setName('');
        },
      },
    );
  };
  return (
    <SettingRow label={t('settings.entry.add-claude-model.label')} description={t('settings.claudeModels.addDescription')}>
      <form
        data-add-claude-model
        className="grid gap-3 @lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] @lg:items-end"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <Field label={t('settings.claudeModels.id')} htmlFor="claude-model-id">
          <Input id="claude-model-id" className="font-mono" spellCheck={false} autoComplete="off" placeholder="claude-opus-5-6" disabled={save.isPending} value={value} onChange={(e) => setValue(e.target.value)} />
        </Field>
        <Field label={t('settings.claudeModels.name')} htmlFor="claude-model-name">
          <Input id="claude-model-name" autoComplete="off" maxLength={60} placeholder="Opus 5.6" disabled={save.isPending} value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Button type="submit" className="justify-self-start" disabled={!id || save.isPending}>
          {t('settings.claudeModels.add')}
        </Button>
      </form>
    </SettingRow>
  );
}
