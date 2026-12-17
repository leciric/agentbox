import { expect, it } from 'vitest';
import { errorPage, signInPage } from '../src/pages';

it('renders just the configured sign-in choices and preserves the return path', async () => {
  const github = { id: 'github', label: 'GitHub' };
  const google = { id: 'google', label: 'Google' };
  const next = '/link?code=ABCD-EFGH';
  const empty = await signInPage(next, []).text();
  expect(empty).toContain('No way to sign in');
  expect(empty).not.toContain('/auth/');

  const single = await signInPage(next, [github]).text();
  expect(single).toContain('href="/auth/github?next=%2Flink%3Fcode%3DABCD-EFGH"');
  expect(single).not.toContain('Google');

  const both = await signInPage(next, [github, google]).text();
  expect(both).toContain('Continue with GitHub');
  expect(both).toContain('href="/auth/google?next=%2Flink%3Fcode%3DABCD-EFGH"');
  expect(both).toContain('same email address');
});

it('allows only the theme script with a fresh nonce on each response', async () => {
  const response = errorPage('<script>alert(1)</script>', 404);
  expect(response.status).toBe(404);
  const html = await response.text();
  expect(html).toContain('&lt;script&gt;alert(1)&lt;/script&gt;');
  expect(html.match(/<script/g)).toHaveLength(1);
  const nonce = html.match(/<script nonce="([^"]+)">/)?.[1];
  expect(nonce).toBeTruthy();
  expect(response.headers.get('Content-Security-Policy')).toContain(`script-src 'nonce-${nonce}';`);
  expect(await errorPage('Another error').text()).not.toContain(`nonce="${nonce}"`);
});
