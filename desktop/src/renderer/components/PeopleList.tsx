import { LoaderCircle, UserPlus, X } from 'lucide-react';
import { useState } from 'react';
import type * as T from '../../shared/api';
import { useT } from '../lib/i18n';
import { timeAgo } from '../lib/utils';
import { Button } from './ui/button';
import { Input } from './ui/input';
import { SettingNote } from './ui/settings';

// PeopleList is a list of GitHub users the user trusts with something, and the
// field that adds one by username: who may steer agents (PRSteering), and whose
// pull requests from forks are always allowed (ForkAuthors). The daemon keeps
// each by GitHub's account number, shown beside the name.
export function PeopleList({
  people,
  label,
  nobody,
  adding,
  removing,
  onAdd,
  onEdit,
  onRemove,
}: {
  people: T.PRSteerUser[];
  label: string;
  nobody: string;
  adding: boolean;
  removing: boolean;
  // onAdd fails when the user couldn't be added, which leaves what was typed.
  onAdd: (login: string) => Promise<unknown>;
  onEdit: () => void;
  onRemove: (id: number) => void;
}) {
  const t = useT();
  const [login, setLogin] = useState('');
  return (
    <>
      {people.length > 0 ? (
        <ul className="grid gap-1" aria-label={label}>
          {people.map((u) => (
            <li key={u.id} className="flex min-w-0 items-center gap-2 rounded-md bg-surface px-2.5 py-1.5 text-ui" data-listed-person={u.id}>
              <span className="min-w-0 truncate text-primary">@{u.login}</span>
              <span className="min-w-0 flex-1 truncate text-caption text-subtle">{t('defaults.project.prSteeringSince', { id: u.id, when: timeAgo(u.addedAt) })}</span>
              <Button variant="ghost" size="sm" aria-label={t('defaults.project.prSteeringRemove', { login: u.login })} disabled={removing} onClick={() => onRemove(u.id)}>
                <X />
              </Button>
            </li>
          ))}
        </ul>
      ) : (
        <SettingNote>{nobody}</SettingNote>
      )}
      <form
        className="flex flex-wrap items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          const who = login.trim();
          if (who) void onAdd(who).then(() => setLogin(''), () => undefined);
        }}
      >
        <Input
          className="min-w-0 flex-1 text-ui sm:max-w-64"
          aria-label={t('defaults.project.prSteeringAddLabel')}
          placeholder={t('defaults.project.prSteeringAddLabel')}
          spellCheck={false}
          autoCapitalize="none"
          value={login}
          disabled={adding}
          onChange={(e) => (setLogin(e.target.value), onEdit())}
          data-person-login
        />
        <Button type="submit" size="sm" variant="secondary" disabled={!login.trim() || adding}>
          {adding ? <LoaderCircle className="animate-spin" /> : <UserPlus />}
          {t('defaults.project.prSteeringAdd')}
        </Button>
      </form>
    </>
  );
}
