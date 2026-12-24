# Does checkpointing less often shorten lock times on a slow disk? Rules, written before the runs

This judges the checkpoint change's lock times only. The other measures, and saving only the new text, are in `RESULTS.md`.

Written 2026-12-24, before any run on the simulated disk. **The disk is simulated**: no junk writers. The earlier
40-run plan is void, and its runs (disk load mixed with a memory shortage) are used nowhere here.

## The simulated disk (`internal/chat/zz_slowdisk_test.go`), under SQLite's own pwrite/fsync/fdatasync

All of it is drawn from the seed by time, not by call, so both sides of a pair meet the same disk at the same moment.

1. **Stalls**: stretches in which the disk takes no write; every write waits for the end of the one it falls in.
   Fitted by `fit.py` to the six untraced `base mixed busy` runs of results1/2 (all before the memory shortage).
2. **Syncs**: ln-normal, median 2.3 s, sigma 0.95, at most 20 s: the 37 fsyncs traced on the busy disk with
   today's checkpoints took 132.6 s, the longest 18.5 s.
3. **Tail page**: a WAL frame is 4,120 bytes, so an append touches the page before it, which a checkpoint's sync may be
   writing out. A probe on the idle disk had appends wait for about 5% of the sync. On a disk slow by its queue the
   share may be larger, so everything is run at 5% and at 33%, each fitted on its own.

| tail | stalls per second | median | sigma |
|---|---|---|---|
| 0.05 | 0.15 | 1.0 s | 1.0 |
| 0.33 | 0.1 | 0.2 s | 1.9 |

(Second fit, about 21:49 UTC, the one refit step 1 allows. The first, 0.4 / 0.7 / 1.0 and 0.2 / 0.7 / 1.0, came from a wrong
queue model and gave 1.5 to 2 times the lock time of the busy disk in its first 7 runs, `results/close-first-fit.txt`.
The step 2 rule below hasn't changed, and no run of the checkpoint change had been made.)

## Step 1: is it like the busy disk?

Today's code, five seeds (1-5), `mixed` (fitted) and `text` (not fitted), at both tails; and `pieces text` at 5%, also not fitted.
Close means: the median of total lock time, longest lock, p99 and total wait are each within a factor 1.5 of the
busy runs' median. One refit is allowed, on `mixed` alone. If `mixed` or `text` still isn't close, the simulation proves
nothing and there is no step 2 at that tail; `pieces text` is reported.

Busy medians (total / longest / p99 / wait, s): base mixed 12.8 / 4.6 / 1.22 / 41.6; base text 14.8 / 4.0 / 0.75 / 37.9; pieces text 16.5 / 5.1 / 0.86 / 51.9.

## Step 2: today against the checkpoint change

Ten pairs (seeds 101-110) for each load at each tail: 40 pairs, 80 one-minute runs, one at a time, order shuffled within
a pair and among pairs. Loads are judged apart. The change passes only if, in **all four** cells:

- **Total lock time** (the number that decides): median paired change of -20% or better, one-sided Wilcoxon signed-rank p < 0.05.
- **Longest lock**: median paired change no worse than +5%.
- **Chat save delay** (waiting for the lock plus holding it, summed over the chats' saves): median paired change of -10% or
  better, same test p < 0.05; its p95 no worse than +5%.

If it passes at 33% only, the answer hangs on a number that nobody has measured on a busy disk: that is "not proven", so no PR.
Futility: once a cell cannot reach p < 0.05 whatever its remaining pairs do, or six of its ten pairs show less than the
20%, it has failed, and so has the change; the rest needn't be run.

## Step 3: what could get worse, with the WAL at its largest under each

Reading a chat, opening the database after kill -9, and the one long checkpoint. Worse if a read's median grows by more than
10% and 1 ms, the start by more than 500 ms, or a save waits longer for the long checkpoint than it does today.
A power cut loses up to 30 s of chat instead of 10 s whatever these say.

Every run: 1.2 GB of memory, 100 s, killed and thrown away if "some avg60" of memory or io passes 40.

## Step 1's result (22:18 UTC, before any run of step 2)

At 5%, close: `mixed` total 1.27x, longest 1.25x, p99 0.70x, wait 0.77x of the busy medians; `text`, not fitted, 1.03x, 1.44x,
0.84x, 1.13x; `pieces text`, not fitted, 0.92x, 1.13x, 0.74x, 0.69x. At 33%, not close: `mixed` p99 is 0.38x, `text` longest
1.50x. So step 2 is run at 5% only (`sched-pairs-5.txt`, the same shuffled order without the 33% runs), and the change, which
had to pass in all four cells, can at most be "passes where the simulation holds". Runs stop early only once both loads have
failed by the futility line (six pairs of the ten under 20%).

## Result (22:55 UTC): the checkpoint change fails, no PR

Stopped by the futility line after 13 whole pairs of 20 (`results/pairs-5.txt`, `pairs.py`): every one was short of the 20%.

| 5% tail wait | total lock time | longest lock | chat save delay | save p95 | checkpoint syncs |
|---|---|---|---|---|---|
| `mixed`, 6 pairs | -2.4% (p 0.03) | +0.1% | -1.1% (p 0.03) | 0.0% | -69% |
| `text`, 7 pairs | -0.1% (p 0.19) | 0.0% | -0.3% (p 0.11) | +0.2% | -83% |

(Median change within a pair.) Why: the change removes checkpoint syncs, and a save hardly waits for those. All a save waited
for them today was 4% of the lock time on `mixed` and 3% on `text`; the rest is the disk taking no writes, which both sides meet alike.
What this can't say: how much of a sync a save waits for on a really busy disk. 5% is from an idle one, and at 33% the simulation
didn't match the busy disk, so nothing was compared there.

Step 3, five pairs, no simulated delays, a WAL of 1,250 frames (5.3 MB) against 4,000 (16.5 MB), medians: start after kill -9
23.7 / 24.6 ms; reading a chat 15.4 / 15.3 ms; searching one 27.6 / 25.6 ms; checkpointing it all 6.0 / 11.3 ms, the longest save
during it 0.4 / 0.8 ms. Nothing worse by the rule. A power cut would still lose up to 30 s instead of 10 s.
