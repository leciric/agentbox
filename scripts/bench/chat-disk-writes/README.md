# Fewer disk writes while chats stream: benchmark (work in progress, not for merging)

Neither change shipped. The prototypes are switched on by environment variables and marked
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

**`busy` runs saturate the disk, which every agent on the VM shares.** On 2026-12-24, from about 20:10
to 20:27 UTC, a hung run with no limit on its writers did that to the whole VM. The scripts now have
limits, but don't run `busy` while other agents work.

## The unfinished confirmation test

`base` against `ckpt`, ten runs each on `mixed` and `text`, busy disk, in the order of `sched.txt`.
Rule, set beforehand: the checkpoint change is confirmed only if total lock time and total wait are both
lower with p < 0.05 on these runs alone (the permutation test in `sum.py`, both loads pooled), and the
longest hold is no worse. 18 of 40 are done, in `results/confirm-18-of-40-unread.txt`, not analysed as a
group so that finishing stays fair (runs 14 to 18 were seen as raw lines while looking into the hang). To
finish: put that file at `~/bench/results.txt` and run `confirm.sh`, which goes on from run 19.
The two other `confirm-*` files don't count: one is from an older hypervisor, one from a stopped machine.
