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

// Choices are what a project, or an account profile, says about its accounts:
// both have the same fields, so one set of helpers draws and changes either.
export type Choices = Pick<T.AccountProfile, 'claudeAccount' | 'codexAccount' | 'cursorAccount' | 'geminiAccount' | 'copilotAccount' | 'openCodeAccounts' | 'allowedAccounts'> & {
  claudeAccounts?: string[];
};

// AccountsPatch is a change to Choices, as both UpdateProjectRequest and
// UpdateAccountProfileRequest spell it.
export type AccountsPatch = Pick<
  T.UpdateAccountProfileRequest,
  'claudeAccount' | 'codexAccount' | 'cursorAccount' | 'geminiAccount' | 'copilotAccount' | 'openCodeAccounts' | 'allowedAccounts'
>;

export function allowedList(project: Choices, key: AccountKey): string[] {
  return project.allowedAccounts?.[key] ?? (key === 'claude' ? project.claudeAccounts : undefined) ?? [];
}

export function isAllowed(project: Choices, key: AccountKey, name: string): boolean {
  const list = allowedList(project, key);
  return list.length === 0 || list.includes(name);
}

// projectDefault is the account a project names as its default, '' for the
// machine's.
export function projectDefault(project: Choices, key: AccountKey): string {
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
export function effectiveDefault(project: Choices, key: AccountKey, accounts: readonly MatrixAccount[]): string | undefined {
  const own = projectDefault(project, key);
  if (own && accounts.some((a) => a.name === own)) return own;
  const allowed = accounts.filter((a) => isAllowed(project, key, a.name));
  return (allowed.find((a) => a.default) ?? allowed[0])?.name;
}

// defaultPatch makes name the project's default for key.
export function defaultPatch(project: Choices, key: AccountKey, name: string): AccountsPatch {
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
export function togglePatch(project: Choices, key: AccountKey, accounts: readonly MatrixAccount[], name: string): AccountsPatch | null {
  const current = accounts.filter((a) => isAllowed(project, key, a.name)).map((a) => a.name);
  const next = current.includes(name) ? current.filter((n) => n !== name) : accounts.map((a) => a.name).filter((n) => n === name || current.includes(n));
  if (next.length === 0) return null;
  const patch: AccountsPatch = { allowedAccounts: { [key]: next.length === accounts.length ? [] : next } };
  if (!next.includes(name) && projectDefault(project, key) === name) Object.assign(patch, defaultPatch(project, key, next[0]));
  return patch;
}

// applyPatch is choices as they will be once the daemon has taken patch:
// what a tick shows at once, before the save answers (optimistic update).
export function applyPatch<C extends Choices>(choices: C, patch: AccountsPatch): C {
  const next: C = { ...choices, allowedAccounts: { ...choices.allowedAccounts } };
  if (patch.claudeAccount !== undefined) next.claudeAccount = patch.claudeAccount;
  if (patch.codexAccount !== undefined) next.codexAccount = patch.codexAccount;
  if (patch.cursorAccount !== undefined) next.cursorAccount = patch.cursorAccount;
  if (patch.geminiAccount !== undefined) next.geminiAccount = patch.geminiAccount;
  if (patch.copilotAccount !== undefined) next.copilotAccount = patch.copilotAccount;
  if (patch.openCodeAccounts !== undefined) next.openCodeAccounts = { ...patch.openCodeAccounts };
  for (const [key, list] of Object.entries(patch.allowedAccounts ?? {})) {
    if (list.length === 0) delete next.allowedAccounts[key];
    else next.allowedAccounts[key] = [...list];
  }
  if (choices.claudeAccounts !== undefined) next.claudeAccounts = next.allowedAccounts.claude ?? [];
  return next;
}

// toolOf is the tool a key belongs to, as Project.accountOverrides names it.
export function toolOf(key: AccountKey): string {
  return key.split('/')[0];
}

// throughProfile is a project as it reads once it uses profile: every tool
// it doesn't override takes the profile's choices, as the daemon reads it.
export function throughProfile(project: T.Project, profile: T.AccountProfile): T.Project {
  const own = (tool: string) => (project.accountOverrides ?? []).includes(tool);
  const allowed: Record<string, string[]> = {};
  for (const [key, list] of Object.entries(project.allowedAccounts ?? {})) if (own(toolOf(key))) allowed[key] = list;
  for (const [key, list] of Object.entries(profile.allowedAccounts ?? {})) if (!own(toolOf(key))) allowed[key] = [...list];
  const { ownAllowed, ownDefault } = project.places;
  return {
    ...project,
    // Where its agents may run follows the profile too, but for what it
    // overrides.
    places: {
      ...project.places,
      ...(ownAllowed ? {} : { allComputers: profile.places.allComputers, allowed: [...profile.places.allowed] }),
      ...(ownDefault ? {} : { default: profile.places.default }),
      problem: undefined,
    },
    accountProfile: profile.id,
    accountProfileName: profile.name,
    allowedAccounts: allowed,
    claudeAccounts: allowed.claude ?? [],
    claudeAccount: own('claude') ? project.claudeAccount : profile.claudeAccount,
    codexAccount: own('codex') ? project.codexAccount : profile.codexAccount,
    cursorAccount: own('cursor') ? project.cursorAccount : profile.cursorAccount,
    geminiAccount: own('gemini') ? project.geminiAccount : profile.geminiAccount,
    copilotAccount: own('copilot') ? project.copilotAccount : profile.copilotAccount,
    openCodeAccounts: own('opencode') ? project.openCodeAccounts : { ...profile.openCodeAccounts },
  };
}
