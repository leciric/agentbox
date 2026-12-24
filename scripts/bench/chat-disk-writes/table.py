#!/usr/bin/env python3
"""Every measure of each change, from results/results1.txt and results2.txt, as Markdown."""
import collections, os, re, statistics as st
d = collections.defaultdict(list); here = os.path.dirname(os.path.abspath(__file__))
for f in ('results1.txt', 'results2.txt'):
    for l in open(f'{here}/results/{f}'):
        w = l.split(); x = {a: float(b) for a, b in re.findall(r'(\w+)=([\d.]+)', l)}
        if 'wal_mb_written' in x: x['bytes'] = x['wal_mb_written'] + x['db_mb_written']; x['syncs'] = x['fsync_wal'] + x['fsync_db']
        d[w[1], w[2], w[3], w[0]].append(x)
V = ('base', 'ckpt', 'pieces', 'both')
def row(name, disk, mode, load, key, unit=1, digits=1):
    r = [d[load, disk, mode, v] for v in V]; m = [st.median(y[key] for y in x) / unit for x in r]
    print(f'| {name} | {load} | {"/".join(sorted({str(len(x)) for x in r}))} | {m[0]:.{digits}f} | ' + ' | '.join(f'{y:.{digits}f} ({100 * (y / m[0] - 1):+.0f}%)' for y in m[1:]) + ' |')
for disk in ('idle', 'busy'):
    print(f'\n**{disk.capitalize()} disk**\n\n| | load | runs each | today | checkpoint change | only the new text | both |\n|---|---|---|---|---|---|---|')
    loads = ('mixed', 'mid', 'text') if disk == 'idle' else ('mixed', 'text')
    for name, key in (('MB written, WAL + database', 'bytes'), ('of it, database', 'db_mb_written'), ('fsyncs', 'syncs')):
        for load in loads: row(name, disk, 'trace', load, key, digits=0 if key == 'syncs' else 1)
    mode = 'trace' if disk == 'idle' else 'plain'
    for load in loads: row('largest WAL, MB', disk, mode, load, 'wal_mb')
    for name, key in (('total lock time, s', 'hold_total_ms'), ('longest lock, s', 'hold_max')):
        for load in ('mixed', 'text'): row(name, disk, 'plain', load, key, 1000, 3 if disk == 'idle' else 1)
