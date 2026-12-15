import type * as T from '../../shared/api';

// Which accounts each project may use, and which is its default, per AI tool:
// what Settings → AI accounts draws as a project × account matrix. A tool is
// keyed as the daemon keys Project.allowedAccounts: its name, or
// "opencode/<provider>" for one OpenCode provider's accounts. A key with no
// list allows every account, those added later included.

export type AccountKey = string;

// An account as the matrix needs it: its name, and whether it is the
// machine's default for its tool.
export type MatrixAccount = { name: string; default: boolean };

export function allowedList(project: T.Project, key: AccountKey): string[] {
  return project.allowedAccounts?.[key] ?? (key === 'claude' ? project.claudeAccounts : []) ?? [];
}

export function isAllowed(project: T.Project, key: AccountKey, name: string): boolean {
  const list = allowedList(project, key);
  return list.length === 0 || list.includes(name);
}

// projectDefault is the account a project names as its default, '' for the
// machine's.
export function projectDefault(project: T.Project, key: AccountKey): string {
  switch (key) {
    case 'claude':
      return project.claudeAccount;
    case 'codex':
      return project.codexAccount;
    case 'cursor':
      return project.cursorAccount;
    case 'gemini':
      return project.geminiAccount;
    case 'copilot':
      return project.copilotAccount;
  }
  const provider = providerOf(key);
  return provider ? (project.openCodeAccounts?.[provider] ?? '') : '';
}

export function providerOf(key: AccountKey): string | undefined {
  return key.startsWith('opencode/') ? key.slice('opencode/'.length) : undefined;
}

// effectiveDefault is the account the project's new agents get when they
// name none, as the daemon resolves it: the project's own, else the
// machine's default when the project allows it, else the first it allows.
export function effectiveDefault(project: T.Project, key: AccountKey, accounts: readonly MatrixAccount[]): string | undefined {
  const own = projectDefault(project, key);
  if (own && accounts.some((a) => a.name === own)) return own;
  const allowed = accounts.filter((a) => isAllowed(project, key, a.name));
  return (allowed.find((a) => a.default) ?? allowed[0])?.name;
}

// defaultPatch makes name the project's default for key.
export function defaultPatch(project: T.Project, key: AccountKey, name: string): T.UpdateProjectRequest {
  switch (key) {
    case 'claude':
      return { claudeAccount: name };
    case 'codex':
      return { codexAccount: name };
    case 'cursor':
      return { cursorAccount: name };
    case 'gemini':
      return { geminiAccount: name };
    case 'copilot':
      return { copilotAccount: name };
  }
  const provider = providerOf(key) ?? '';
  return { openCodeAccounts: { ...project.openCodeAccounts, [provider]: name } };
}

// togglePatch allows name for the project, or stops allowing it: null when
// that would leave the project no account of the tool. Every account allowed
// is stored as no list, so accounts added later are allowed too. Taking away
// the project's own default moves its default to the first account left.
export function togglePatch(project: T.Project, key: AccountKey, accounts: readonly MatrixAccount[], name: string): T.UpdateProjectRequest | null {
  const current = accounts.filter((a) => isAllowed(project, key, a.name)).map((a) => a.name);
  const next = current.includes(name) ? current.filter((n) => n !== name) : accounts.map((a) => a.name).filter((n) => n === name || current.includes(n));
  if (next.length === 0) return null;
  const patch: T.UpdateProjectRequest = { allowedAccounts: { [key]: next.length === accounts.length ? [] : next } };
  if (!next.includes(name) && projectDefault(project, key) === name) Object.assign(patch, defaultPatch(project, key, next[0]));
  return patch;
}
