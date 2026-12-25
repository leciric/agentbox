import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { errorMessage } from '../lib/utils';
import { PeopleList } from './PeopleList';
import { SettingNote, SettingRow } from './ui/settings';
import { Switch } from './ui/switch';

// PRSteering is who may steer the project's agents from a comment on their
// pull request (internal/daemon/prsteer.go): off, and nobody, until you say.
// The daemon keeps each person by GitHub's account number, which it looks up
// from the username typed here, and refuses the accounts AgentBox's own agents
// comment as.
export function PRSteering({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const key = ['prSteering', project.name];
  const steering = useQuery({ queryKey: key, queryFn: () => api.prSteering(project.name) });
  const saved = (now: T.PRSteering) => queryClient.setQueryData(key, now);
  const failed = (err: unknown) => void toast.error(errorMessage(err));
  const turn = useMutation({ mutationFn: (on: boolean) => api.setPRSteering(project.name, on), onSuccess: saved, onError: failed });
  const add = useMutation({
    mutationFn: (who: string) => api.addPRSteerUser(project.name, who),
    onSuccess: saved,
  });
  const remove = useMutation({ mutationFn: (id: number) => api.removePRSteerUser(project.name, id), onSuccess: saved, onError: failed });
  const now = steering.data;
  const users = now?.users ?? [];

  return (
    <SettingRow
      label={t('defaults.project.prSteeringLabel')}
      htmlFor="project-pr-steering"
      description={t('defaults.project.prSteeringDescription', { prefix: now?.prefix ?? '/agentbox' })}
      details={t('defaults.project.prSteeringDetails')}
      data-project-pr-steering
      control={
        <Switch
          id="project-pr-steering"
          checked={turn.isPending ? turn.variables : (now?.on ?? false)}
          disabled={!now || turn.isPending || (!now.on && !!now.problem)}
          onCheckedChange={(on) => turn.mutate(on)}
        />
      }
    >
      <div className="grid gap-2">
        {steering.error && <SettingNote tone="error">{errorMessage(steering.error)}</SettingNote>}
        {now?.problem && <SettingNote>{now.problem}</SettingNote>}
        {now?.on && !now.watching && <SettingNote>{t('defaults.project.prSteeringNotWatching', { setting: t('defaults.project.prWatchLabel') })}</SettingNote>}
        {now && !now.problem && (
          <>
            <PeopleList
              people={users}
              label={t('defaults.project.prSteeringPeople')}
              nobody={t('defaults.project.prSteeringNobody')}
              adding={add.isPending}
              removing={remove.isPending}
              onAdd={(who) => add.mutateAsync(who)}
              onEdit={add.reset}
              onRemove={(id) => remove.mutate(id)}
            />
            {add.error && <SettingNote tone="error">{errorMessage(add.error)}</SettingNote>}
            {now.own.length > 0 && <SettingNote>{t('defaults.project.prSteeringOwn', { logins: now.own.map((l) => `@${l}`).join(', ') })}</SettingNote>}
          </>
        )}
      </div>
    </SettingRow>
  );
}
