// The warning that AgentBox updated its database without a copy to go back to,
// there being no room for one (internal/state/copy.go). The daemon says so
// until an update that has its copy; closing it here hides that one for good.
import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { X } from 'lucide-react';
import { api } from '../lib/api';
import { formatDate, useT } from '../lib/i18n';
import { Notice } from './ui/card';

const dismissedKey = 'agentbox.uncopiedMigration.dismissed';

export function UncopiedMigrationNotice() {
  const t = useT();
  const uncopied = useQuery({ queryKey: ['settings'], queryFn: api.settings }).data?.uncopiedMigration;
  const [dismissed, setDismissed] = useState(() => localStorage.getItem(dismissedKey));
  if (!uncopied || uncopied.at === dismissed) return null;
  return (
    <div className="px-4 pt-4 md:px-6" data-uncopied-migration>
      <Notice tone="warning">
        <div className="flex items-start gap-3">
          <span className="min-w-0 break-words">{t('shell.app.uncopiedMigration', { date: formatDate(uncopied.at), reason: uncopied.reason })}</span>
          <button
            type="button"
            aria-label={t('common.close')}
            className="shrink-0 rounded-md p-0.5 text-muted transition hover:bg-surface-raised hover:text-primary"
            onClick={() => {
              localStorage.setItem(dismissedKey, uncopied.at);
              setDismissed(uncopied.at);
            }}
          >
            <X className="size-3.5" />
          </button>
        </div>
      </Notice>
    </div>
  );
}
