import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { LoaderCircle } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { t as translate, useT } from '../lib/i18n';
import { cn, errorMessage } from '../lib/utils';
import { Button } from './ui/button';
import { Notice } from './ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './ui/dialog';
import { Select, SelectOption } from './ui/select';
import { SettingNote, SettingRow } from './ui/settings';
import { accountKind } from './ToolAccounts';

// A project's GitHub account, and how a chosen account stands. The AI
// tools' accounts each project may use are set in Settings → AI accounts
// (AccountsByProject), not here.

// accountLabel names an account the way a question reads best: quoted, or
// "the default account" for the machine's own.
function accountLabel(name: string) {
  return name ? `"${name}"` : translate('project.accounts.theDefault');
}

// MoveAgentsDialog asks whether a project's agents still on the account
// being replaced should move to the new one too, or stay where they are.
// Both choices go ahead with the account change; only whether the agents
// come with it differs, so this isn't a Cancel/Confirm ConfirmDialog.
function MoveAgentsDialog({
  open,
  onOpenChange,
  count,
  from,
  to,
  onChoose,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  count: number;
  from: string;
  to: string;
  onChoose: (move: boolean) => Promise<unknown>;
}) {
  const t = useT();
  const [pending, setPending] = useState<'move' | 'leave' | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    if (open) {
      setPending(null);
      setError(null);
    }
  }, [open]);

  const choose = async (move: boolean) => {
    setPending(move ? 'move' : 'leave');
    setError(null);
    try {
      await onChoose(move);
      onOpenChange(false);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setPending(null);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('project.accounts.moveTitle')}</DialogTitle>
          <DialogDescription>
            {t('project.accounts.moveQuestion', { count, from: accountLabel(from), to: accountLabel(to) })}
          </DialogDescription>
        </DialogHeader>
        {error && <Notice>{error}</Notice>}
        <DialogFooter>
          <Button variant="ghost" disabled={pending !== null} onClick={() => void choose(false)}>
            {pending === 'leave' && <LoaderCircle className="animate-spin" />}
            {t('project.accounts.leave', { count })}
          </Button>
          <Button variant="primary" disabled={pending !== null} onClick={() => void choose(true)}>
            {pending === 'move' && <LoaderCircle className="animate-spin" />}
            {t('project.accounts.move', { count })}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// GitHubAccountPicker chooses which stored GitHub login this project's new
// agents get. Agents that already exist keep the token they were created with.
export function GitHubAccountPicker({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const auth = useQuery({ queryKey: ['auth'], queryFn: api.auth });
  const fleet = useQuery({ queryKey: ['fleet', project.name], queryFn: () => api.fleet(project.name) });
  const accounts = auth.data?.githubAccounts ?? [];
  const fallback = accounts.find((a) => a.default)?.name;
  const [confirm, setConfirm] = useState<{ account: string; from: string; count: number } | null>(null);
  const pick = useMutation({
    mutationFn: ({ githubAccount, moveGitHubAgents }: { githubAccount: string; moveGitHubAgents?: boolean }) =>
      api.updateProject(project.name, { githubAccount, moveGitHubAgents }),
    onSuccess: async (updated) => {
      toast(
        updated.githubAccount
          ? t('project.accounts.githubSet', { name: updated.name, account: updated.githubAccount })
          : t('project.accounts.githubDefault', { name: updated.name }),
      );
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
      // What the Pull requests tab and the fleet are showing was read with the
      // other account, and the daemon has just dropped it: a repository that
      // one couldn't see may be this one's everyday repository. Without this
      // they keep the old answer until their next poll, which is a minute.
      await queryClient.invalidateQueries({ queryKey: ['pulls', project.name] });
      await queryClient.invalidateQueries({ queryKey: ['fleet', project.name] });
    },
  });

  const choose = (value: string) => {
    if (value === project.githubAccount) {
      pick.mutate({ githubAccount: value });
      return;
    }
    const from = project.githubAccount || fallback || '';
    const count = (fleet.data?.agents ?? []).filter((a) => a.githubAccount === from).length;
    if (count === 0) {
      pick.mutate({ githubAccount: value });
      return;
    }
    setConfirm({ account: value, from, count });
  };

  return (
    <>
      <SettingRow
        label={t('project.accounts.githubLabel')}
        description={auth.isPending ? t('common.loading') : accounts.length === 0 ? t('project.accounts.noneStored') : t('project.accounts.githubDescription')}
        details={accounts.length > 0 && t('project.accounts.githubDetails')}
        control={
          accounts.length > 0 && (
            <Select aria-label={t('project.accounts.githubLabel')} value={project.githubAccount} disabled={pick.isPending} onChange={choose}>
              <SelectOption value="">{fallback ? t('project.newAgent.defaultOption', { value: fallback }) : t('common.default')}</SelectOption>
              {/* Every stored account: the project's allow-list is for Claude Code
                  accounts, and filtering these by it left only Default (and the
                  picked account showing as "Select…") on a project that has one. */}
              {accounts.map((account) => (
                <SelectOption key={account.name} value={account.name}>
                  {account.name}
                </SelectOption>
              ))}
              {/* An account the project picked and that was removed since: it is
                  still what the project names, so it shows rather than "Select…". */}
              {project.githubAccount && !accounts.some((a) => a.name === project.githubAccount) && (
                <SelectOption value={project.githubAccount} disabled>
                  {t('project.accounts.removed', { account: project.githubAccount })}
                </SelectOption>
              )}
            </Select>
          )
        }
      >
        {pick.error && <SettingNote tone="error">{errorMessage(pick.error)}</SettingNote>}
      </SettingRow>
      {confirm && (
        <MoveAgentsDialog
          open
          onOpenChange={(open) => {
            if (!open) setConfirm(null);
          }}
          count={confirm.count}
          from={confirm.from}
          to={confirm.account || fallback || ''}
          onChoose={(move) => pick.mutateAsync({ githubAccount: confirm.account, moveGitHubAgents: move })}
        />
      )}
    </>
  );
}

// ToolAccountState says how the account a choice comes to stands: signed in
// (how, and as whom), expired, gone, or none at all.
export function ToolAccountState({ accounts, chosen, inline }: { accounts: T.ToolAccount[]; chosen: string; inline?: boolean }) {
  const t = useT();
  const on = chosen ? accounts.find((a) => a.name === chosen) : accounts.find((a) => a.default);
  let tone: 'ok' | 'warning' | 'muted' = 'ok';
  let text: string;
  if (accounts.length === 0) {
    tone = 'muted';
    text = t('project.accounts.notSignedIn');
  } else if (!on) {
    tone = 'warning';
    text = t('project.accounts.goneState', { account: chosen });
  } else if (on.expired) {
    tone = 'warning';
    text = t('project.accounts.expiredState', { account: on.name });
  } else {
    const kind = accountKind(t, on);
    text = t('project.accounts.signedIn', { account: on.name }) + (kind ? ` · ${kind}` : '');
  }
  return (
    <span
      className={cn('flex min-w-0 items-start gap-1.5 text-caption leading-snug', !inline && 'mt-1', tone === 'warning' ? 'text-amber-300' : 'text-subtle')}
      data-account-state={tone}
    >
      <span className={cn('mt-[5px] size-1.5 shrink-0 rounded-full', tone === 'ok' ? 'bg-emerald-400' : tone === 'warning' ? 'bg-amber-400' : 'bg-faint')} />
      <span className="min-w-0 break-words">{text}</span>
    </span>
  );
}

