import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import * as T from '../../shared/api.ts';
import { eventTypes } from './eventTypes.ts';

test('the bell and Resume all follow their events', () => {
  for (const type of [T.EventNotification, T.EventNotificationsSeen, T.EventRestartHold]) assert.ok(eventTypes.includes(type), type);
});

test('the lists read again behind what was last read follow their events', () => {
  for (const type of [T.EventPulls, T.EventIssues]) assert.ok(eventTypes.includes(type), type);
});

test('each event is followed once, and is one the page acts on', () => {
  assert.equal(new Set(eventTypes).size, eventTypes.length);
  const handled = readFileSync(new URL('../lib/events.ts', import.meta.url), 'utf8');
  const names = Object.entries(T).filter(([name]) => name.startsWith('Event'));
  for (const type of eventTypes) assert.ok(names.some(([name, value]) => value === type && handled.includes(`T.${name}`)), type);
});
