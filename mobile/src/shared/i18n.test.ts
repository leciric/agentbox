import assert from 'node:assert/strict';
import { test } from 'node:test';

// Hermes, the phone's JavaScript engine, has no Intl.PluralRules on Android:
// the home screen's first plural ("2 agents") crashed the app as soon as it
// had synced. Take it away before the catalogs are loaded, as on the phone.
delete (Intl as { PluralRules?: unknown }).PluralRules;
const { setLanguage, t } = await import('./i18n.ts');

test('plurals work on an engine without Intl.PluralRules', () => {
  setLanguage('en-US');
  assert.equal(t('mobile.home.agents', { count: 0 }), 'no agents');
  assert.equal(t('mobile.home.agents', { count: 1 }), '1 agent');
  assert.equal(t('mobile.home.agents', { count: 2 }), '2 agents');
  assert.equal(t('mobile.home.needYou', { count: 3 }), '3 need you');
  setLanguage('pt-BR');
  assert.equal(t('mobile.home.questions', { count: 1 }), '1 pergunta');
  assert.equal(t('mobile.home.questions', { count: 2 }), '2 perguntas');
  setLanguage('en-US');
});

// Nor has it Intl.ListFormat, which a schedule's days are joined with, or
// Array.prototype.toSorted, which the Schedules screen crashed on.
test('a schedule says its days on an engine without Intl.ListFormat and toSorted', async () => {
  delete (Intl as { ListFormat?: unknown }).ListFormat;
  delete (Array.prototype as { toSorted?: unknown }).toSorted;
  const { whenLabel } = await import('./schedules.ts');
  setLanguage('en-US');
  assert.equal(whenLabel({ kind: 'cron', cron: '0 9 * * 1,3', timezone: 'UTC' }, t), 'Mon, Wed at 9:00 AM');
});
