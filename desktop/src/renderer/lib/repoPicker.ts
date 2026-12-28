import type * as T from '../../shared/api';

// What RepoPicker works out without a screen: whether its field has a link or
// a name to search for, where the arrows go, and what may be missing from a
// list GitHub gave.

// repoName is the repository's name in a link, the folder git clone makes
// for it: https://github.com/acme/my-app.git and git@host:acme/my-app are both
// my-app. The daemon's repoName does the same.
export function repoName(url: string): string {
  const trimmed = url.replace(/\/+$/, '');
  return trimmed.slice(Math.max(trimmed.lastIndexOf('/'), trimmed.lastIndexOf(':')) + 1).replace(/\.git$/, '');
}

// looksLikeLink is whether text could be a repository's link, as the
// daemon's cloneable has it: scheme://… or user@host:path.
export function looksLikeLink(url: string): boolean {
  return /^[a-z][a-z0-9+.-]*:\/\/\S+\/\S/i.test(url) || /^[^\s/:\\]{2,}:(?!\/\/)[^\s]+$/.test(url);
}

// startsLink is whether text is a link being typed or pasted, which isn't
// worth searching for: it has a scheme, a user@host or github.com/ before it
// is whole.
export function startsLink(text: string): boolean {
  return looksLikeLink(text) || /^(?:[a-z][a-z0-9+.-]*:\/|[^\s/]+@|(?:www\.)?github\.com\/)/i.test(text);
}

// linkOf is the link the field's text stands for: itself, or the https:// one
// of a GitHub repository's address without a scheme (github.com/owner/repo,
// as a browser shows it).
export function linkOf(text: string): string {
  const link = text.trim();
  const bare = /^(?:www\.)?github\.com\/([\w-]+)\/([\w.-]+?)(?:\.git)?\/*$/i.exec(link);
  return bare ? `https://github.com/${bare[1]}/${bare[2]}` : link;
}

// searchedAccount is the stored account a choice comes to: chosen, or the
// machine's default for "". It is "" when there is none.
export function searchedAccount(accounts: readonly T.GitHubAccount[], chosen: string): string {
  return chosen || (accounts.find((a) => a.default)?.name ?? '');
}

// RepoChoice is what the field has: text typed or pasted there, or the link of
// a repository picked from the list of account, which knows more about it.
export type RepoChoice = { url: string; picked?: T.GitHubRepo; account?: string };

// typed is the field edited by hand: whatever was picked no longer is, even
// if its own link is put back.
export function typed(url: string): RepoChoice {
  return { url };
}

// pickedFrom is a repository picked from account's list.
export function pickedFrom(account: string, repo: T.GitHubRepo): RepoChoice {
  return { url: repo.cloneUrl, picked: repo, account };
}

// choiceFor is the choice once account is the one searched: a repository
// picked from another's list goes, link and all, and typed text stays.
export function choiceFor(choice: RepoChoice, account: string): RepoChoice {
  return choice.picked && choice.account !== account ? typed('') : choice;
}

// projectOf is the project that is already this repository, if one is.
export function projectOf(repo: T.GitHubRepo, projects: readonly T.Project[]): T.Project | undefined {
  const name = repo.fullName.toLowerCase();
  return projects.find((p) => p.githubRepo?.toLowerCase() === name);
}

// moveActive is the option an arrow goes to from active (-1 for none), round
// from one end to the other.
export function moveActive(active: number, by: 1 | -1, count: number): number {
  if (count === 0) return -1;
  if (active < 0) return by > 0 ? 0 : count - 1;
  return (active + by + count) % count;
}

// MissingRepos is why a repository someone expects may not be listed: GitHub
// said it left organisations out ('sso'), the login is an app's, which an
// organisation may not have approved ('app'), or the token was only given
// some repositories ('token').
export type MissingRepos = 'sso' | 'app' | 'token';

// missingRepos is the hint to give with a search. Single sign-on is GitHub's
// own word, so it is said whatever was found; the others are only guesses,
// for a search that found nothing once everything was read.
export function missingRepos(search: T.GitHubRepoSearch): MissingRepos | undefined {
  if (search.ssoOrgs?.length || search.ssoUnnamed) return 'sso';
  if (search.matches > 0 || search.reading || search.error) return undefined;
  if (search.fineGrained) return 'token';
  return search.accessUrl ? 'app' : undefined;
}
