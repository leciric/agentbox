import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { LoaderCircle, UserPlus, X } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { errorMessage, timeAgo } from '../lib/utils';
import { Button } from './ui/button';
import { Input } from './ui/input';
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
  const [login, setLogin] = useState('');
  const saved = (now: T.PRSteering) => queryClient.setQueryData(key, now);
  const failed = (err: unknown) => void toast.error(errorMessage(err));
  const turn = useMutation({ mutationFn: (on: boolean) => api.setPRSteering(project.name, on), onSuccess: saved, onError: failed });
  const add = useMutation({
    mutationFn: (who: string) => api.addPRSteerUser(project.name, who),
    onSuccess: (now) => {
      saved(now);
      setLogin('');
    },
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
            {users.length > 0 ? (
              <ul className="grid gap-1" aria-label={t('defaults.project.prSteeringPeople')}>
                {users.map((u) => (
                  <li key={u.id} className="flex min-w-0 items-center gap-2 rounded-md bg-surface px-2.5 py-1.5 text-ui" data-pr-steer-user={u.id}>
                    <span className="min-w-0 truncate text-primary">@{u.login}</span>
                    <span className="min-w-0 flex-1 truncate text-caption text-subtle">{t('defaults.project.prSteeringSince', { id: u.id, when: timeAgo(u.addedAt) })}</span>
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={t('defaults.project.prSteeringRemove', { login: u.login })}
                      disabled={remove.isPending}
                      onClick={() => remove.mutate(u.id)}
                    >
                      <X />
                    </Button>
                  </li>
                ))}
              </ul>
            ) : (
              <SettingNote>{t('defaults.project.prSteeringNobody')}</SettingNote>
            )}
            <form
              className="flex flex-wrap items-center gap-2"
              onSubmit={(e) => {
                e.preventDefault();
                if (login.trim()) add.mutate(login.trim());
              }}
            >
              <Input
                className="min-w-0 flex-1 text-ui sm:max-w-64"
                aria-label={t('defaults.project.prSteeringAddLabel')}
                placeholder={t('defaults.project.prSteeringAddLabel')}
                spellCheck={false}
                autoCapitalize="none"
                value={login}
                disabled={add.isPending}
                onChange={(e) => (setLogin(e.target.value), add.reset())}
                data-pr-steer-login
              />
              <Button type="submit" size="sm" variant="secondary" disabled={!login.trim() || add.isPending}>
                {add.isPending ? <LoaderCircle className="animate-spin" /> : <UserPlus />}
                {t('defaults.project.prSteeringAdd')}
              </Button>
            </form>
            {add.error && <SettingNote tone="error">{errorMessage(add.error)}</SettingNote>}
            {now.own.length > 0 && <SettingNote>{t('defaults.project.prSteeringOwn', { logins: now.own.map((l) => `@${l}`).join(', ') })}</SettingNote>}
          </>
        )}
      </div>
    </SettingRow>
  );
}
