// The notice of a model that came with a new Claude Code, once per model
// (Settings.newClaudeModels, which the daemon keeps until it is answered, so
// one found while the app was closed is still told). It offers to make the
// model the default for new agents and never does so by itself. An alias like
// "opus" that new agents already start on moved to the new model with it, and
// then there is nothing to set.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { losesFullWindow } from '../lib/modelChoices';
import { errorMessage } from '../lib/utils';
import { Button } from './ui/button';

export function NewModelNotice() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const answer = useMutation({
    mutationFn: ({ model, makeDefault }: { model: T.NewClaudeModel; makeDefault: boolean }) =>
      api.updateSettings({
        dismissNewClaudeModel: model.value,
        ...(makeDefault && { defaultClaudeModel: model.value }),
        ...(makeDefault && losesFullWindow(settings.data, settings.data?.defaultAgentContextWindow ?? '', model.value) && { defaultAgentContextWindow: '' }),
      }),
    onSuccess: (next, { model, makeDefault }) => {
      queryClient.setQueryData(['settings'], next);
      if (makeDefault) toast(t('newModel.madeDefault', { name: model.name }));
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  return settings.data?.newClaudeModels?.map((model) => (
    <div
      key={model.value}
      role="status"
      data-new-model={model.value}
      className="mx-4 mt-3 flex flex-wrap items-center gap-x-4 gap-y-2 rounded-xl border border-line bg-surface-raised py-2 pr-2 pl-4 md:mx-6"
    >
      <p className="min-w-0 flex-1 basis-72 text-ui leading-relaxed text-secondary">
        <span className="font-medium text-primary">{t('newModel.title', { name: model.name })}</span>
        {'. '}
        {model.default ? t('newModel.already') : t('newModel.body')}
      </p>
      <div className="flex shrink-0 flex-wrap gap-2">
        {!model.default && (
          <Button size="sm" disabled={answer.isPending} onClick={() => answer.mutate({ model, makeDefault: true })}>
            {t('newModel.makeDefault')}
          </Button>
        )}
        <Button size="sm" variant="ghost" disabled={answer.isPending} onClick={() => answer.mutate({ model, makeDefault: false })}>
          {t('newModel.dismiss')}
        </Button>
      </div>
    </div>
  ));
}
