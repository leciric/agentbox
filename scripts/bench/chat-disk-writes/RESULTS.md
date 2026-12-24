# Results: neither change ships

Six chats streaming for a minute on a generated 1 GB database. `mixed` is short messages, thoughts and tool calls; `mid` the
same with messages four times as long; `text` every chat writing one long answer after another without a pause. Medians,
printed by `table.py` from `results/results1.txt` and `results2.txt`.

**Idle disk**

| | load | runs each | today | checkpoint change | only the new text | both |
|---|---|---|---|---|---|---|
| MB written, WAL + database | mixed | 3 | 19.4 | 18.2 (-6%) | 17.5 (-10%) | 16.4 (-15%) |
| MB written, WAL + database | mid | 1 | 17.8 | 16.4 (-8%) | 13.0 (-27%) | 12.2 (-31%) |
| MB written, WAL + database | text | 3 | 34.5 | 31.6 (-8%) | 9.0 (-74%) | 8.4 (-76%) |
| of it, database | mixed | 3 | 3.1 | 2.0 (-35%) | 3.0 (-3%) | 2.0 (-35%) |
| of it, database | mid | 1 | 3.3 | 2.0 (-39%) | 2.7 (-18%) | 1.9 (-42%) |
| of it, database | text | 3 | 5.4 | 2.6 (-52%) | 2.4 (-56%) | 1.8 (-67%) |
| fsyncs | mixed | 3 | 21 | 7 (-67%) | 21 (+0%) | 7 (-67%) |
| fsyncs | mid | 1 | 18 | 9 (-50%) | 21 (+17%) | 9 (-50%) |
| fsyncs | text | 3 | 17 | 7 (-59%) | 20 (+18%) | 7 (-59%) |
| largest WAL, MB | mixed | 3 | 3.2 | 16.2 (+406%) | 3.0 (-6%) | 14.3 (+347%) |
| largest WAL, MB | mid | 1 | 5.4 | 7.4 (+37%) | 2.7 (-50%) | 5.7 (+6%) |
| largest WAL, MB | text | 3 | 9.4 | 14.7 (+56%) | 1.6 (-83%) | 3.3 (-65%) |
| total lock time, s | mixed | 1 | 0.233 | 0.205 (-12%) | 0.210 (-10%) | 0.198 (-15%) |
| total lock time, s | text | 1 | 0.427 | 0.371 (-13%) | 0.154 (-64%) | 0.395 (-7%) |
| longest lock, s | mixed | 1 | 0.013 | 0.012 (-5%) | 0.012 (-7%) | 0.012 (-10%) |
| longest lock, s | text | 1 | 0.013 | 0.016 (+23%) | 0.013 (+0%) | 0.069 (+439%) |

**Busy disk**

| | load | runs each | today | checkpoint change | only the new text | both |
|---|---|---|---|---|---|---|
| MB written, WAL + database | mixed | 1 | 18.0 | 16.4 (-9%) | 17.2 (-4%) | 16.1 (-11%) |
| MB written, WAL + database | text | 1 | 30.6 | 26.7 (-13%) | 9.8 (-68%) | 8.4 (-73%) |
| of it, database | mixed | 1 | 3.0 | 1.8 (-40%) | 3.0 (+0%) | 1.9 (-37%) |
| of it, database | text | 1 | 4.8 | 2.4 (-50%) | 2.8 (-42%) | 1.8 (-62%) |
| fsyncs | mixed | 1 | 10 | 4 (-60%) | 9 (-10%) | 5 (-50%) |
| fsyncs | text | 1 | 9 | 5 (-44%) | 9 (+0%) | 7 (-22%) |
| largest WAL, MB | mixed | 6 | 14.6 | 15.2 (+4%) | 13.4 (-8%) | 13.8 (-5%) |
| largest WAL, MB | text | 6 | 14.6 | 26.6 (+83%) | 6.5 (-56%) | 6.1 (-59%) |
| total lock time, s | mixed | 6 | 12.8 | 8.8 (-31%) | 14.1 (+10%) | 7.4 (-42%) |
| total lock time, s | text | 6 | 14.8 | 10.9 (-26%) | 16.5 (+11%) | 11.3 (-24%) |
| longest lock, s | mixed | 6 | 4.6 | 3.5 (-24%) | 5.6 (+23%) | 2.3 (-51%) |
| longest lock, s | text | 6 | 4.0 | 5.2 (+31%) | 5.1 (+28%) | 7.1 (+76%) |

How to read it:

- With one run each, `mid`, the idle lock times and the busy bytes and fsyncs are indications. The idle bytes and fsyncs, three
  runs each on `mixed` and `text`, hardly varied.
- Bytes and fsyncs come from runs under strace, which itself makes lock times about three times longer. So the idle lock times
  here are from runs without it: today's `text` is 0.43 s, not the 1.1 to 1.4 s of the traced runs.
- Busy runs with the same code differ several-fold. The checkpoint change's -31% and -26% did not hold up on the simulated slow
  disk with the same seed on both sides: -2.4% and -0.1%, longest lock and save delay unchanged (`RULE.md`).

## The checkpoint change (4,000 frames or 30 s instead of every 10 s): no

It does what it says: about 60% fewer fsyncs and a third to a half fewer database bytes. That isn't worth it because:

- The database is the small part. What is written altogether, mostly the WAL, falls by 6 to 8%, 1 to 3 MB a minute for six chats.
- It saves 10 to 14 fsyncs a minute, and nobody waits for them: they are the background checkpoint's. Saves waited for a
  checkpoint's sync during 3 to 4% of the lock time on the simulated slow disk.
- A power cut can lose 30 s of every chat instead of 10 s, and the WAL grows up to five times larger on an idle disk. (The
  larger WAL itself cost nothing measurable: `RULE.md`, step 3.)

## Saving only the new text: no, and this is the closer call

The gain is real and large where chats write long answers without a pause: 74% fewer bytes on `text`, about 27% on `mid`, and
0.15 s of lock time instead of 0.43 s on an idle disk. It isn't shipped because:

- On `mixed`, the load meant to be like agents at work, it is 10%: 2 MB a minute for six chats. Most messages there are done
  within a save or two, so there is little to append, and most bytes are tool calls and new items, which are written whole anyway.
- Those lock times are 0.3% and 0.7% of the minute; nobody notices them. On a busy disk, where they matter, it showed no gain:
  +10% and +11% total lock time over six runs, which is within the noise.
- It costs a table, a migration, and a reading side everywhere `chat_items` is read: opening, forking, rolling back and moving
  a chat, search (the index has no text of an item in pieces), packing, masking secrets. A mistake in any of them loses or
  hides part of a message.

The weak point is `mixed`: it is made up, since the task allowed generated data only. If real chats are mostly long answers,
this should be reconsidered; the lengths of the assistant messages in a real database would tell.

Nothing here was tested for a crash, and the prototype has no reading side: those were for a change that ships.
