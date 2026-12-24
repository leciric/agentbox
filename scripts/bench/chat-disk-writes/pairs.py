#!/usr/bin/env python3
"""pairs.py <out>: judges step 2 by RULE.md. Exit 0 once nothing is left to learn: all ten pairs, or both loads failed."""
import re, statistics as st, collections, itertools, sys
cells = collections.defaultdict(lambda: collections.defaultdict(dict))
for l in open(sys.argv[1]):
    w = l.split(); cells[w[1]][w[2]][w[0]] = {a: float(b) for a, b in re.findall(r'(\w+)=([\d.]+)', l)}
def p(ds):  # exact one-sided Wilcoxon signed-rank: the change is lower
    ds = [d for d in ds if d]; order = sorted(range(len(ds)), key=lambda i: abs(ds[i])); rank = {i: k + 1 for k, i in enumerate(order)}
    up = sum(rank[i] for i in range(len(ds)) if ds[i] > 0); n = len(ds)
    return sum(sum(c) <= up for k in range(n + 1) for c in itertools.combinations(range(1, n + 1), k)) / 2 ** n if n else 1
done = []
for load, pairs in sorted(cells.items()):
    ps = [x for x in pairs.values() if len(x) == 2]
    if not ps: continue
    print(load, 'pairs', len(ps))
    for name, k in (('total lock', 'hold_total_ms'), ('longest lock', 'hold_max'), ('save delay', 'save_total_ms'), ('save p95', 'save_p95'), ('lock p99', 'hold_p99'), ('save_sync', 'save_sync_ms'), ('save_tail', 'save_tail_ms'), ('save_stall', 'save_stall_ms'), ('checkpoint_sync', 'checkpoint_sync_ms'), ('wal_mb', 'wal_mb')):
        b, c = [x['base'][k] for x in ps], [x['ckpt'][k] for x in ps]
        r = [100 * (y / x - 1) for x, y in zip(b, c) if x]
        print(f'  {name:16} today {st.median(b):9.1f}  change {st.median(c):9.1f}  sums {sum(b):9.0f} {sum(c):9.0f}  median pair {st.median(r) if r else 0:+6.1f}%  p={p([y - x for x, y in zip(b, c)]):.3f}', '' if k != 'hold_total_ms' else [round(v) for v in r])
    short = sum(x['ckpt']['hold_total_ms'] > .8 * x['base']['hold_total_ms'] for x in ps)
    done.append(len(ps) == 10 or short >= 6); print('  under 20%:', short, 'of', len(ps))
sys.exit(0 if len(done) == 2 and all(done) else 1)
