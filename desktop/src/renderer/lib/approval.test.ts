import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { approvalHeading } from './approval.ts';

const stripe: T.SecretDelivery = { host: 'api.stripe.com', header: 'Authorization', prefix: 'Bearer ', env: false };
const card = (secret: Partial<T.ChatSecretApproval>): T.ChatPermission => ({
  callId: '',
  title: '',
  options: [],
  approval: 'secret',
  secret: { name: 'STRIPE_SECRET_KEY', from: 'Storefront', ...secret },
});

test('a secret card says it turns on Managed by the lead when that is all it does', () => {
  const managed = 'chat.permission.secretManagedApproval';
  const goes = 'chat.permission.secretApproval';
  assert.equal(approvalHeading(card({ before: stripe, delivery: { ...stripe }, leadManaged: true })), managed);
  assert.equal(approvalHeading(card({ before: stripe, delivery: { ...stripe, host: 'api.eu.stripe.com' }, leadManaged: true })), goes);
  assert.equal(approvalHeading(card({ before: stripe, delivery: { ...stripe, env: true }, leadManaged: true, leadManagedBefore: true })), goes);
  assert.equal(approvalHeading(card({ to: 'Marketing site', delivery: stripe })), goes);
  assert.equal(approvalHeading({ ...card({}), approval: 'skill', secret: undefined }), 'chat.permission.approval');
  assert.equal(approvalHeading({ ...card({}), approval: 'profile', secret: undefined }), 'chat.permission.profileApproval');
});
