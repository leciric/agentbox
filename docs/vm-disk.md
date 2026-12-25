# The Linux VM's disk

[← back to the index](README.md)

On Linux every agent's machine, worktree and cache is on one disk of AgentBox's VM (the pool,
`/dev/vdb`, btrfs), served by Cloud Hypervisor from a file on the host. When agents feel slow while
the computer's own disk is nearly idle, the time is being lost between the two. This page is what
was found there in December 2026, what keeps it fixed, and how to look again.

## The rule: don't walk the VM's memory

**Nothing on the host may read `/proc/<pid>/smaps_rollup`, `smaps`, `numa_maps` or `pagemap` of
Cloud Hypervisor, or of what shares its memory.** Those reads walk the page tables of the VM's whole
memory holding the process's `mmap_lock`: 230 to 350 ms at 20 GiB. Cloud Hypervisor's disk threads
map and unmap a buffer for many requests (its static musl build's allocator does), which needs the
same lock, so every queue of every disk stops until the read ends.

The supervisor did this every 500 ms, in the loop that sizes the VM's memory, for a number it threw
away. The disks stopped twice a second.

| 10 to 14 agents working | Before | After |
| --- | ---: | ---: |
| Time a disk thread was stuck on the lock | 58–62% | 0–6% |
| Whole-disk stops over 40 ms, in 15 s | 34 | 2–3 |
| Reads: median | 0.2 ms | 0.2 ms |
| Reads: 99% under | 288 ms | 8–11 ms |
| Reads: mean | 13 ms | 0.8–1.1 ms |
| Time some task in the VM waited for the disk | 50% | 7% |

The two sides are different minutes of real work, with as much CPU used after as before, but less
memory pressure: the VM had just restarted.

- `machine.resident()` is for the loop: two counters from `/proc/<pid>/status`.
- `machine.footprint()` is for the status: each process's anonymous memory, plus the VM's memory once,
  from the same file. Neither walks anything.

## What else keeps the disk fast

| What | Why | Where |
| --- | --- | --- |
| Up to 4 queues, a thread each | One thread served everything, and any wait of its stopped all of it. | `poolQueues`, `internal/hostvm/chv/supervisor_procs.go` |
| BFQ with `slice_idle` 0 | BFQ waits up to 8 ms for a task's next request, with one or two requests at a disk that takes many. Its weights between agents and leads still apply, less strictly. | `UseBFQ`, `internal/agent/ioweight.go` |
| btrfs read-ahead of 128 KiB | btrfs sets 4 MiB: short of memory, each missed 4 KiB page of a program read up to 4 MiB and pushed out others. A file keeps the read-ahead it was opened with, so a change reaches only programs started after it. | `LimitReadAhead`, `internal/agent/readahead.go` |

| A budget for each agent's writes | An SSD whose fast cache is full makes every fsync wait, on both of the VM's disks, which no weight shares. On 24 December 2026 one agent's benchmark wrote 1.46 TB, and saves of the state database waited up to 15 s. | `DiskBudget`, `internal/agent/diskcap.go` |

The budget is kept by pausing the processes that write, not by `io.max`. On btrfs an fsync writes a
log every agent shares, and the kernel queues it behind the capped agent's own data. Three writers
held to 10 MiB/s, and a 4 KiB fsync outside the cap:

| | 95% under | Longest |
| --- | ---: | ---: |
| No writers | 5 ms | 8 ms |
| `io.max` | 807 ms | 1,826 ms |
| Paused in turns | 40 ms | 362 ms |

Under a made-up load of 8 agents plus the real ones, alternating the old and new values of the last
two every 25 s: agents waited for the disk 38% of the time against 18%, and leads 34% against 7%.

## The tests

| Test | Fails when |
| --- | --- |
| `TestMemoryLoopDoesNotMeasureTheFootprint` | the 500 ms loop measures more than the resident size |
| `TestNothingWalksTheVMsPageTables` | code in `internal/hostvm` opens one of the files above |
| `TestFootprint` | the VM's memory is counted twice, or not at all |
| `TestUseBFQ`, `TestLimitReadAhead` | a setting is lost, or a lower one is raised |

They can't see a new cause. After changing the supervisor, Cloud Hypervisor or the disks' settings,
measure with agents working:

```bash
agentbox vm shell -- sudo -n python3 -I - < scripts/vm-disk-stalls.py
```

Measure with nothing else writing to the computer's disk: one run beside this repository's own tests
counted 30 stops, and the two after them none. Expect 99% of reads under some 20 ms and few
whole-disk stops. Then:

- **The whole disk stops, at a regular pace**: something periodic holds a lock. Look at the states of
  Cloud Hypervisor's `_disk1_q*` threads on the host (`/proc/<pid>/task/*/stat` and `wchan`): `D` in
  `vm_mmap_pgoff` or `__vm_munmap` is `mmap_lock`.
- **Every read is slow and the computer's disk is busy**: it is the disk.
- **Many reads, each fast**: the VM is short of memory and reads programs back
  (`workingset_refault_file` in `/proc/vmstat`).

## Not solved

- **Agents don't share programs in memory.** Each machine is a btrfs snapshot: one copy on disk, but
  a page cache each. With 13 agents the programs they ran held 5.5 GB where one copy of each is
  2.1 GB, Chromium and Claude Code most of it. In a test, mounting one read-only copy of the tools in
  every machine cut disk reads by 62%. It would need a way to update the tools under running agents.
- **After the VM boots**, Incus applies device changes only once it has started every agent, about 5 s
  each: until then an agent may be without its in-agent API (`settleMachines`,
  `internal/daemon/incuswatch.go`).

Tried, and no help: turning off the kernel's watermark boosting (`vm.watermark_boost_factor`), which
woke reclaim less often but didn't reduce what was read again.
