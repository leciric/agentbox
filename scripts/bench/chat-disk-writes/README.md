# Fewer disk writes while chats stream: benchmark (work in progress, not for merging)

Neither change ships: every measure and the reasons are in `RESULTS.md`. The prototypes are switched on by environment variables and marked
`BENCH` in `internal/state` and `internal/chat`; they have no reading side, no migration and no crash test.

- `AB_CKPT=1`: checkpoint after 4,000 new WAL frames or 30 s, instead of every 10 s.
- `AB_PIECES=1`: a streaming item's new text goes in its own row instead of the whole item again.

`internal/chat/zz_disk_test.go` streams six chats for a minute through the real chat manager, onto a
copy of a generated 1 GB database. `mixed` is short messages, thoughts and tool calls, `mid` the same
with messages four times as long, `text` nonstop long answers.

    go test -c -o ~/bench/chat.test ./internal/chat     # and copy these scripts to ~/bench
    AB_DB=~/bench/base/state.db ~/bench/chat.test -test.run 'TestZZBuild$'
    ~/bench/run.sh base mixed idle trace                # one run; needs strace for `trace`
    python3 sum.py                                      # reads results1.txt and results2.txt beside it

**The question of lock times is settled on a simulated slow disk: `RULE.md`.** `overlay.sh` builds the benchmark with the delays,
`slow.py` runs a schedule, `cmp.py`, `pairs.py` and `worse.py` judge it.

**`busy` runs saturate the disk, which every agent on the VM shares: don't run them.** From about 20:07 to 20:27 UTC on 2026-12-24
the VM froze. A hung `busy` run with no limit on its writers was one cause; the other was a shortage of memory, the VM having been
shrunk from 10.8 to 8.5 GiB at 20:07:41.

The 40-run `busy` confirmation test (`confirm.sh`, `sched.txt`, `results/confirm-*`) is void: it mixes those two causes. Its runs
are part of no result.
