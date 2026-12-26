// What an agent changed, its branch and its uncommitted work against its
// base, on the phone: its files with their counts, and each one's diff a tap
// away. The daemon gives a phone an agent's diff only so, the list
// (?files=true) and then a file at a time (?path=): lanDiffRefusal in
// internal/daemon/lan.go.
import { useQuery } from '@tanstack/react-query';
import { useMemo } from 'react';
import type * as T from '../../shared/api';
import { DiffTable, useHighlighted } from '../components/DiffTable';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { languageOfPath, parsePatch } from '../lib/pulls';
import { parseNumstat, splitGitDiff, type DiffFileStat } from '../lib/reviewNotes';
import { errorMessage } from '../lib/utils';
import { FileList } from './PhonePullFiles';

const asFile = (f: DiffFileStat): T.PullFile => ({ path: f.path, status: '', additions: f.added, deletions: f.removed, hasDiff: !f.binary });

export function AgentChanges({ agent }: { agent: T.Agent }) {
  const t = useT();
  const files = useQuery({
    queryKey: ['diff', agent.ref, false, 'files'],
    queryFn: () => api.diffFiles(agent.ref, false),
    // Read again each time it opens, and now and then while it works.
    staleTime: 0,
    refetchInterval: agent.chat === 'running' ? 20_000 : false,
  });
  const list = useMemo(() => (files.data === undefined ? undefined : (parseNumstat(files.data) ?? []).map(asFile)), [files.data]);
  const added = list?.reduce((n, f) => n + f.additions, 0) ?? 0;
  const removed = list?.reduce((n, f) => n + f.deletions, 0) ?? 0;
  if (list?.length === 0) return <p className="flex-1 px-6 py-16 text-center text-sm text-subtle">{t('review.diffEmpty')}</p>;
  return (
    <>
      {list && (
        <p className="border-b border-line-faint px-4 py-2 font-mono text-caption tabular-nums text-subtle" data-phone-changes={list.length}>
          {t('pulls.detail.files', { count: list.length })} · +{added} −{removed}
        </p>
      )}
      <FileList files={list} error={files.error && t('review.diffUnavailable', { error: errorMessage(files.error) })} diff={(file) => <AgentFile agent={agent.ref} file={file} />} />
    </>
  );
}

// AgentFile is one file's diff. Its counts are in the key: a file that
// changed since is another diff.
function AgentFile({ agent, file: { path, additions, deletions } }: { agent: string; file: T.PullFile }) {
  const t = useT();
  const diff = useQuery({ queryKey: ['diff', agent, false, 'file', path, additions, deletions], queryFn: () => api.diffFile(agent, false, path), staleTime: 0 });
  const lines = useMemo(() => (diff.data === undefined ? null : parsePatch(splitGitDiff(diff.data)[0]?.patch ?? '')), [diff.data]);
  const tokens = useHighlighted(lines, languageOfPath(path));
  if (diff.error) return <p className="px-3 py-2 text-caption text-rose-400">{t('review.diffUnavailable', { error: errorMessage(diff.error) })}</p>;
  if (!lines) return <p className="px-3 py-2 text-caption text-subtle">{t('common.loading')}</p>;
  if (lines.length === 0) return <p className="border-t border-line-faint px-3 py-2 text-caption text-subtle">{t('pulls.detail.noDiff')}</p>;
  return (
    <div className="overflow-x-auto border-t border-line-faint bg-well" data-phone-diff={path}>
      <DiffTable path={path} lines={lines} tokens={tokens} />
    </div>
  );
}
