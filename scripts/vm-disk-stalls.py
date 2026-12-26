#!/usr/bin/env python3
"""How long the VM's pool disk takes, and when it stops: docs/vm-disk.md.

Run from the host, on Linux, while agents work (it only reads, for 15 s):

    agentbox vm shell -- sudo -n python3 -I - < scripts/vm-disk-stalls.py
"""
import collections, os, re, sys, time

DISK, SECONDS, STOP = '/dev/vdb', 15, 0.04
TRACE = '/sys/kernel/tracing/instances/agentbox-disk'
EVENTS = ('block_rq_issue', 'block_rq_complete')


def write(path, text):
    with open(path, 'w') as f:
        f.write(text)


def record():
    dev = os.stat(DISK).st_rdev
    os.mkdir(TRACE)
    try:
        write(TRACE + '/buffer_size_kb', '8192')
        write(TRACE + '/trace_clock', 'mono')
        for e in EVENTS:
            write(f'{TRACE}/events/block/{e}/filter', f'dev == {os.major(dev) << 20 | os.minor(dev)}')
            write(f'{TRACE}/events/block/{e}/enable', '1')
        time.sleep(SECONDS)
        for e in EVENTS:
            write(f'{TRACE}/events/block/{e}/enable', '0')
        with open(TRACE + '/trace') as f:
            return f.read().splitlines()
    finally:
        for e in EVENTS:
            write(f'{TRACE}/events/block/{e}/enable', '0')
        os.rmdir(TRACE)


line = re.compile(r' (\d+\.\d+): block_rq_(issue|complete): \S+ (\S+) .*?(\d+) \+ \d+ ')
events = sorted((float(m[1]), m[2], m[3], int(m[4])) for m in map(line.search, record()) if m)
issued, done, ends = {}, [], []
for t, what, kind, sector in events:
    if what == 'issue':
        issued[sector, kind] = t
        continue
    # One issued before the recording has no start, but the disk moved.
    ends.append(t)
    if (sector, kind) in issued:
        done.append((issued.pop((sector, kind)), t, kind))
if not done:
    sys.exit('no requests: is anything using the disk?')

took = collections.defaultdict(list)
for start, end, kind in done:
    took['reads' if 'R' in kind else 'writes and discards'].append((end - start) * 1e3)
for name, ms in took.items():
    ms.sort()
    at = lambda q: ms[min(int(len(ms) * q), len(ms) - 1)]
    print(f'{name}: {len(ms)}, median {at(.5):.2f} ms, 90% under {at(.9):.1f}, 99% under {at(.99):.1f}, longest {ms[-1]:.0f}')

stops = [(a, b) for a, b in zip(ends, ends[1:])
         if b - a > STOP and any(start < a and end >= b for start, end, _ in done)]
print(f'times the whole disk stopped for over {STOP * 1e3:.0f} ms with requests waiting: {len(stops)} in {SECONDS} s'
      + (f', {sum(b - a for a, b in stops):.1f} s in all' if stops else ''))
