import assert from 'node:assert/strict';
import { test } from 'node:test';
import * as T from './api.ts';
import { t } from './i18n/index.ts';
import { otherOrder, riskStandsOut, riskText } from './reviewRisk.ts';

const risk = (score: number, ...reasons: T.RiskReason[]): T.ReviewRisk => ({ score, reasons });

test('why an item ranks is its first reasons in a few words', () => {
  assert.equal(riskText(t, risk(65, { code: T.RiskCIFiles, count: 2 }, { code: T.RiskNoProof, count: 1 })), 'changes CI files, no proof');
  const many = risk(90, { code: T.RiskCIFiles }, { code: T.RiskProblems, count: 1 }, { code: T.RiskUnknown, unknown: [T.RiskOfFiles, T.RiskOfChecks] }, { code: T.RiskUnproven, count: 3 });
  assert.equal(riskText(t, many), 'changes CI files, reviewer found 1 problem, files and checks unknown');
  assert.equal(riskText(t, many, true), 'changes CI files, reviewer found 1 problem, files and checks unknown, 3 unproven claims');
  assert.equal(riskText(t, risk(0, { code: T.RiskClear })), 'nothing stands out');
});

test('an item with no risk, or a newer daemon’s reasons, says nothing wrong', () => {
  assert.equal(riskText(t, undefined), '');
  assert.equal(riskText(t, risk(9, { code: 'later' }, { code: T.RiskLarge, count: 2000 })), 'large diff');
  assert.equal(riskText(t, { score: 1 } as T.ReviewRisk), '');
  assert.equal(riskStandsOut(undefined), false);
  assert.equal(riskStandsOut(risk(5)), true);
});

test('the switch goes between the two orders', () => {
  assert.equal(otherOrder(T.ReviewByRisk), T.ReviewNewest);
  assert.equal(otherOrder(T.ReviewNewest), T.ReviewByRisk);
});

test('every reason the daemon gives has words', () => {
  for (const [name, code] of Object.entries(T)) {
    if (!name.startsWith('Risk') || name.startsWith('RiskOf') || name === 'RiskUnknown') continue;
    assert.notEqual(riskText(t, risk(1, { code: code as string, count: 2 })), '', name);
  }
});
