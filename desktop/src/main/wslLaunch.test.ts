import assert from 'node:assert/strict';
import { test } from 'node:test';
import { WSLLaunchState } from './wslLaunch.ts';

test('one start per launch, only for a window on this computer with nothing else running', async () => {
  const state = new WSLLaunchState();
  let starts = 0;
  const start = async () => {
    starts++;
  };
  assert.equal(state.startAuto(false, false, start), false); // a hub's window
  assert.equal(state.startAuto(true, true, start), false);
  assert.equal(state.launch.attempted, false);
  assert.equal(state.startAuto(true, false, start), true);
  assert.equal(starts, 1); // started by the time it's granted
  assert.equal(state.startAuto(true, false, start), false);
  await state.followAuto();
  assert.equal(starts, 1);
});

test('following an automatic setup that failed starts nothing, however late', async () => {
  const state = new WSLLaunchState();
  let starts = 0;
  state.startAuto(true, false, async () => {
    starts++;
    throw new Error('no network');
  });
  await new Promise((r) => setTimeout(r, 5)); // unhandled, it would fail the test
  await assert.rejects(state.followAuto(), /no network/);
  await assert.rejects(state.followAuto(), /no network/);
  assert.equal(starts, 1);
  await assert.rejects(new WSLLaunchState().followAuto());
});

test('a fix that throws before it starts, or fails, no longer counts as running', async () => {
  const state = new WSLLaunchState();
  const throws = (): Promise<void> => {
    throw new Error('no agentbox.exe');
  };
  await assert.rejects(state.whileFixing(throws), /no agentbox.exe/);
  assert.equal(state.launch.fixing, false);
  await assert.rejects(state.whileFixing(() => Promise.reject(new Error('refused'))), /refused/);
  assert.equal(state.launch.fixing, false);

  const during = state.whileFixing(async () => {
    await new Promise((r) => setTimeout(r, 5));
    return 3;
  });
  assert.equal(state.startAuto(true, false, async () => {}), false);
  assert.equal(await during, 3);
  assert.equal(state.startAuto(true, false, async () => {}), true);
});
