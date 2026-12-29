import * as T from '../../shared/api';
import { useT } from '../lib/i18n';
import { ToolAccountState } from './ProjectAccounts';
import { Select, SelectOption } from './ui/select';

// GitHubAccountSelect is the GitHub account a new project gets, and its
// repositories are searched with ("" follows the machine's default), and how
// the one it comes to stands. The Add project dialog and the first run share it.
export function GitHubAccountSelect({
  id,
  accounts,
  value,
  onChange,
  disabled,
}: {
  id: string;
  accounts: T.GitHubAccount[];
  value: string;
  onChange: (value: string) => void;
  disabled?: boolean;
}) {
  const t = useT();
  const byDefault = accounts.find((a) => a.default)?.name;
  return (
    <div className="grid min-w-0 gap-0.5" data-github-account>
      <Select id={id} className="min-w-0" aria-label={t('project.add.accountAria', { tool: 'GitHub' })} value={value} onChange={onChange} disabled={disabled}>
        <SelectOption value="">{byDefault ? t('project.newAgent.defaultOption', { value: byDefault }) : t('common.default')}</SelectOption>
        {accounts.map((account) => (
          <SelectOption key={account.name} value={account.name}>
            {/* The login tells two accounts apart; one stored before AgentBox
                remembered logins has none. */}
            {account.login ? `${account.name} (${account.login})` : account.name}
          </SelectOption>
        ))}
      </Select>
      <ToolAccountState
        accounts={accounts.map((a) => ({ tool: 'github', name: a.name, default: a.default, savedAt: a.savedAt, email: a.login }))}
        chosen={value}
      />
    </div>
  );
}
