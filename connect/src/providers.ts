// Signing in to connect.useagentbox.dev's own pages: GitHub or Google, both
// plain OAuth 2.0 authorization-code flows done here, with no third party
// in between. Either gives a verified email address, which is what an
// account is keyed by (accounts.ts).

import type { Env } from './env';

export type Provider = 'github' | 'google';
export const PROVIDERS: Provider[] = ['github', 'google'];

export interface ProviderUser {
  provider: Provider;
  subject: string;
  email: string; // verified, lower case
  name: string;
  login: string;
  avatarUrl: string;
}

type Fetch = typeof fetch;

export function providerEnabled(env: Env, p: Provider): boolean {
  return p === 'github' ? !!env.GITHUB_CLIENT_ID && !!env.GITHUB_CLIENT_SECRET : !!env.GOOGLE_CLIENT_ID && !!env.GOOGLE_CLIENT_SECRET;
}

export function callbackURL(env: Env, p: Provider): string {
  return `${env.PUBLIC_URL}/auth/${p}/callback`;
}

// pick has GitHub ask which account, as Google always does.
export function authorizeURL(env: Env, p: Provider, state: string, codeChallenge: string, pick = false): string {
  if (p === 'github') {
    const u = new URL('https://github.com/login/oauth/authorize');
    u.searchParams.set('client_id', env.GITHUB_CLIENT_ID);
    u.searchParams.set('redirect_uri', callbackURL(env, p));
    // user:email reads the addresses and whether GitHub verified them.
    u.searchParams.set('scope', 'read:user user:email');
    u.searchParams.set('state', state);
    u.searchParams.set('allow_signup', 'true');
    u.searchParams.set('code_challenge', codeChallenge);
    u.searchParams.set('code_challenge_method', 'S256');
    if (pick) u.searchParams.set('prompt', 'select_account');
    return u.toString();
  }
  const u = new URL('https://accounts.google.com/o/oauth2/v2/auth');
  u.searchParams.set('client_id', env.GOOGLE_CLIENT_ID);
  u.searchParams.set('redirect_uri', callbackURL(env, p));
  u.searchParams.set('response_type', 'code');
  u.searchParams.set('scope', 'openid email profile');
  u.searchParams.set('state', state);
  u.searchParams.set('code_challenge', codeChallenge);
  u.searchParams.set('code_challenge_method', 'S256');
  u.searchParams.set('prompt', 'select_account');
  return u.toString();
}

// exchange trades the provider's code for the person it signed in.
export async function exchange(env: Env, fetcher: Fetch, p: Provider, code: string, verifier: string): Promise<ProviderUser> {
  return p === 'github' ? github(env, fetcher, code, verifier) : google(env, fetcher, code, verifier);
}

async function github(env: Env, fetcher: Fetch, code: string, verifier: string): Promise<ProviderUser> {
  const tok = await postForm<{ access_token?: string; error?: string }>(fetcher, 'https://github.com/login/oauth/access_token', {
    client_id: env.GITHUB_CLIENT_ID,
    client_secret: env.GITHUB_CLIENT_SECRET,
    code,
    redirect_uri: callbackURL(env, 'github'),
    code_verifier: verifier,
  });
  if (!tok.access_token) throw new Error(`GitHub refused the sign-in: ${tok.error ?? 'no token'}`);
  const headers = { Authorization: `Bearer ${tok.access_token}`, Accept: 'application/vnd.github+json', 'User-Agent': 'agentbox-connect' };
  const user = await getJSON<{ id: number; login: string; name: string | null; avatar_url: string }>(fetcher, 'https://api.github.com/user', headers);
  const emails = await getJSON<{ email: string; primary: boolean; verified: boolean }[]>(fetcher, 'https://api.github.com/user/emails', headers);
  const verified = emails.filter((e) => e.verified);
  const email = (verified.find((e) => e.primary) ?? verified[0])?.email;
  if (!email) throw new Error('Your GitHub account has no verified email address: verify one in GitHub, then sign in again.');
  return {
    provider: 'github',
    subject: String(user.id),
    email: email.toLowerCase(),
    name: user.name || user.login,
    login: user.login,
    avatarUrl: user.avatar_url ?? '',
  };
}

async function google(env: Env, fetcher: Fetch, code: string, verifier: string): Promise<ProviderUser> {
  const tok = await postForm<{ access_token?: string; error?: string }>(fetcher, 'https://oauth2.googleapis.com/token', {
    client_id: env.GOOGLE_CLIENT_ID,
    client_secret: env.GOOGLE_CLIENT_SECRET,
    code,
    redirect_uri: callbackURL(env, 'google'),
    grant_type: 'authorization_code',
    code_verifier: verifier,
  });
  if (!tok.access_token) throw new Error(`Google refused the sign-in: ${tok.error ?? 'no token'}`);
  // The userinfo endpoint, over TLS with the token just issued, rather than
  // checking the id_token's signature here: same answer, fewer moving parts.
  const info = await getJSON<{ sub: string; email?: string; email_verified?: boolean; name?: string; picture?: string }>(
    fetcher,
    'https://openidconnect.googleapis.com/v1/userinfo',
    { Authorization: `Bearer ${tok.access_token}` },
  );
  if (!info.email || info.email_verified !== true) throw new Error('Google did not give a verified email address for this account.');
  return {
    provider: 'google',
    subject: info.sub,
    email: info.email.toLowerCase(),
    name: info.name ?? info.email,
    login: info.email,
    avatarUrl: info.picture ?? '',
  };
}

async function postForm<T>(fetcher: Fetch, url: string, form: Record<string, string>): Promise<T> {
  const res = await fetcher(url, {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/x-www-form-urlencoded', 'User-Agent': 'agentbox-connect' },
    body: new URLSearchParams(form).toString(),
    redirect: 'manual',
  });
  return (await res.json().catch(() => ({}))) as T;
}

async function getJSON<T>(fetcher: Fetch, url: string, headers: Record<string, string>): Promise<T> {
  const res = await fetcher(url, { headers, redirect: 'manual' });
  if (!res.ok) throw new Error(`${new URL(url).host} answered ${res.status}`);
  return (await res.json()) as T;
}
