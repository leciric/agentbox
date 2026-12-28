import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { choiceFor, linkOf, looksLikeLink, missingRepos, moveActive, pickedFrom, projectOf, repoName, searchedAccount, startsLink, typed } from './repoPicker.ts';

test('a link is told from a name to search for', () => {
  for (const link of ['https://github.com/acme/app', 'git@github.com:acme/app.git', 'ssh://git@git.example.com/acme/app', 'https://gitlab.com/group/sub/app.git']) {
    assert.ok(looksLikeLink(link), link);
    assert.ok(startsLink(link), link);
  }
  for (const name of ['', 'app', 'acme/app', 'acme app', 'https']) {
    assert.ok(!looksLikeLink(name), name);
    assert.ok(!startsLink(name), name);
  }
  // Not whole yet, but nothing to search for either.
  for (const part of ['https://', 'https://github.com', 'git@github.com']) {
    assert.ok(!looksLikeLink(part), part);
    assert.ok(startsLink(part), part);
  }
});

test('a GitHub address without a scheme is its https link', () => {
  for (const text of ['github.com/acme/my.app', 'www.github.com/acme/my.app', 'GitHub.com/acme/my.app/', 'github.com/acme/my.app.git', ' www.github.com/acme/my.app.git/ ']) {
    assert.ok(startsLink(text.trim()), text);
    assert.equal(linkOf(text), 'https://github.com/acme/my.app', text);
  }
  // Not whole yet: not searched for, and not a link to clone either.
  for (const part of ['github.com/', 'github.com/acme', 'www.github.com/acme/']) {
    assert.ok(startsLink(part), part);
    assert.ok(!looksLikeLink(linkOf(part)), part);
  }
  // Names to search for, and links that are whole already, stay as they are.
  for (const name of ['github.com', 'acme/github.com', 'mygithub.com/acme/app', 'github.community/acme/app']) {
    assert.ok(!startsLink(name), name);
    assert.equal(linkOf(name), name);
  }
  for (const link of ['https://www.github.com/acme/app.git', 'git@github.com:acme/app.git', 'https://gitlab.com/group/app']) assert.equal(linkOf(link), link);
});

test('a repository is named by the end of its link', () => {
  assert.equal(repoName('https://github.com/acme/my-app.git'), 'my-app');
  assert.equal(repoName('git@host:my-app/'), 'my-app');
});

test('a repository that is a project already is recognised, whatever the case', () => {
  const projects = [{ name: 'local' }, { name: 'pawly', githubRepo: 'Acme/Pawly' }] as T.Project[];
  assert.equal(projectOf({ fullName: 'acme/pawly', private: false, cloneUrl: '' }, projects)?.name, 'pawly');
  assert.equal(projectOf({ fullName: 'me/pawly', private: false, cloneUrl: '' }, projects), undefined);
});

test('the default account is searched until another is chosen', () => {
  const account = (name: string, isDefault: boolean) => ({ name, default: isDefault }) as T.GitHubAccount;
  const accounts = [account('personal', true), account('work', false)];
  assert.equal(searchedAccount(accounts, ''), 'personal');
  assert.equal(searchedAccount(accounts, 'work'), 'work');
  assert.equal(searchedAccount([], ''), '');
});

test('a picked repository goes with its account, and a pasted link stays', () => {
  const account = (name: string, isDefault: boolean) => ({ name, default: isDefault }) as T.GitHubAccount;
  const repo = { fullName: 'acme/app', cloneUrl: 'https://github.com/acme/app.git', readOnly: true } as T.GitHubRepo;
  const picked = pickedFrom('personal', repo);
  assert.equal(picked.url, repo.cloneUrl);
  assert.equal(choiceFor(picked, 'personal'), picked, 'the same account keeps it');
  assert.deepEqual(choiceFor(picked, 'work'), { url: '' }, 'another one chosen');
  const elsewhere = searchedAccount([account('personal', false), account('work', true)], '');
  assert.deepEqual(choiceFor(picked, elsewhere), { url: '' }, 'the default changed elsewhere');
  const pasted = typed(repo.cloneUrl);
  assert.equal(pasted.picked, undefined, 'its own link pasted back is only a link');
  assert.equal(choiceFor(pasted, 'work'), pasted);
});

test('the arrows go round the list', () => {
  assert.equal(moveActive(-1, 1, 3), 0);
  assert.equal(moveActive(-1, -1, 3), 2);
  assert.equal(moveActive(2, 1, 3), 0);
  assert.equal(moveActive(0, -1, 3), 2);
  assert.equal(moveActive(0, 1, 0), -1);
});

test('what may be missing is said only when GitHub lets it be told', () => {
  const none: T.GitHubRepoSearch = { repos: [], matches: 0, read: 12 };
  assert.equal(missingRepos(none), undefined);
  assert.equal(missingRepos({ ...none, accessUrl: 'https://github.com/x' }), 'app');
  assert.equal(missingRepos({ ...none, fineGrained: true }), 'token');
  assert.equal(missingRepos({ ...none, accessUrl: 'https://github.com/x', reading: true }), undefined, 'the rest may have it');
  assert.equal(missingRepos({ ...none, accessUrl: 'https://github.com/x', matches: 3 }), undefined);
  assert.equal(missingRepos({ ...none, matches: 3, ssoOrgs: ['acme'] }), 'sso', 'GitHub said so');
  assert.equal(missingRepos({ ...none, ssoUnnamed: 1 }), 'sso');
});
