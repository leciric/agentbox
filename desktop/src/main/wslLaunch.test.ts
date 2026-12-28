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
  await state.followRun();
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
  await assert.rejects(state.followRun(), /no network/);
  await assert.rejects(state.followRun(), /no network/);
  assert.equal(starts, 1);
  await assert.rejects(new WSLLaunchState().followRun());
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

test('the latest run is kept, with its output and how it ended, for a reloaded window', async () => {
  const state = new WSLLaunchState();
  assert.equal(state.lastRun(), null);
  let fail: (err: Error) => void = () => {};
  state.startAuto(true, false, () => {
    state.heard('> agentbox wsl init\n'); // printed as it starts
    return new Promise((_, reject) => (fail = reject));
  });
  state.heard('==> WSL 2.4.13.0\n');
  const during = state.lastRun();
  assert.equal(during?.state, 'running');
  assert.equal(during?.output, '> agentbox wsl init\n==> WSL 2.4.13.0\n');
  fail(new Error('no network'));
  await assert.rejects(state.followRun(), /no network/);
  assert.equal(state.lastRun()?.state, 'failed');

  // Try again: the old error isn't the latest run's any more.
  assert.equal(await state.track(async () => 'ok'), 'ok');
  await state.followRun();
  assert.equal(state.lastRun()?.state, 'done');
  assert.equal(state.lastRun()?.output, '');
});
