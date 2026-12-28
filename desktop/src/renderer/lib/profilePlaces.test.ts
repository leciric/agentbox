import assert from 'node:assert/strict';
import { test } from 'node:test';
import { allowsPlace, toggleAllComputers, togglePlace } from './profilePlaces.ts';

const known = ['local', 'machine:connect:m2', 'pool:team', 'pool:kata'];
const every = { allComputers: true, allowed: ['pool:team'], default: 'local' };

test('every computer allowed covers new ones, and never a pool', () => {
  assert.ok(allowsPlace(every, 'machine:connect:new'));
  assert.ok(allowsPlace(every, 'pool:team'));
  assert.ok(!allowsPlace(every, 'pool:kata'));
});

test('one computer turned off keeps the others by name', () => {
  assert.deepEqual(togglePlace(every, 'machine:connect:m2', known), { allComputers: false, allowed: ['local', 'pool:team'] });
});

test('turning the default off moves it to one still on', () => {
  assert.deepEqual(togglePlace(every, 'local', known), { allComputers: false, allowed: ['machine:connect:m2', 'pool:team'], default: 'machine:connect:m2' });
  assert.deepEqual(togglePlace({ ...every, default: 'pool:team' }, 'pool:team', known), { allowed: [], default: 'local' });
});

test('a pool is turned on by itself, and the last place stays on', () => {
  assert.deepEqual(togglePlace(every, 'pool:kata', known), { allowed: ['pool:team', 'pool:kata'] });
  assert.equal(togglePlace({ allComputers: false, allowed: ['pool:team'], default: 'pool:team' }, 'pool:team', known), undefined);
});

test('a place allowed that the list lacks is kept', () => {
  assert.deepEqual(togglePlace({ allComputers: false, allowed: ['local', 'pool:gone'], default: 'local' }, 'local', known), { allowed: ['pool:gone'], default: 'pool:gone' });
});

test('all computers, on and off', () => {
  assert.deepEqual(toggleAllComputers({ allComputers: false, allowed: ['local', 'pool:team'], default: 'local' }, known), { allComputers: true, allowed: ['pool:team'] });
  assert.deepEqual(toggleAllComputers(every, known), { allComputers: false, allowed: ['local', 'machine:connect:m2', 'pool:team'] });
});

test("the account's pools go with every computer", () => {
  const account = { ...every, accountPools: ['pool:kata'] };
  assert.ok(allowsPlace(account, 'pool:kata'));
  assert.ok(!allowsPlace({ ...account, allComputers: false }, 'pool:kata'));
  // Turning one off keeps the computers by name, and the other way round.
  assert.deepEqual(togglePlace(account, 'pool:kata', known), { allComputers: false, allowed: ['local', 'machine:connect:m2', 'pool:team'] });
  assert.deepEqual(togglePlace(account, 'local', known), { allComputers: false, allowed: ['machine:connect:m2', 'pool:team', 'pool:kata'], default: 'machine:connect:m2' });
  assert.deepEqual(toggleAllComputers(account, known), { allComputers: false, allowed: ['local', 'machine:connect:m2', 'pool:kata', 'pool:team'] });
  assert.deepEqual(toggleAllComputers({ ...account, allComputers: false, allowed: ['local', 'pool:kata', 'pool:team'] }, known), { allComputers: true, allowed: ['pool:team'] });
});
