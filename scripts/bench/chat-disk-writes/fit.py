#!/usr/bin/env python3
"""Fits the stalls of the simulated disk to today's busy-disk runs, mixed load only (the second and last fit).

Runs on the simulated disk showed that lock time is the seconds the disk is stalled, plus what saves wait for syncs and
for the tail page: with one save every 0.17 s, a stall always catches one. So a run is a minute of stalls, about one sync
inside a save (seen: one a run), and f of each of six checkpoints' syncs. Target: medians of the six untraced
`base mixed busy` runs in results1/2, all before the memory shortage."""
import math, random, statistics as st
TARGET = dict(total=12.8, longest=4.6, p99=1.22)  # p99 of about 340 holds is the 4th longest
sync = lambda r: min(20, math.exp(.83 + .95 * r.gauss(0, 1)))
def run(r, rate, med, sig, f):
    h, t = [sync(r)] + [f * sync(r) for _ in range(6)], r.expovariate(rate)
    while t < 60:
        d = min(12, med * math.exp(sig * r.gauss(0, 1))); h.append(max(0, min(60, t + d) - t - .08)); t += d + r.expovariate(rate)
    h.sort(); return sum(h), h[-1], h[-4]
def score(p, n):
    r = random.Random(1); m = [st.median(v) for v in zip(*[run(r, *p) for _ in range(n)])]
    return sum(math.log(a / b) ** 2 for a, b in zip(m, TARGET.values())), m
for f in (.05, .33):
    p = min((score((rate, med, sig, f), 300)[0], (rate, med, sig, f)) for rate in (.05, .1, .15, .2, .25, .3) for med in (.1, .2, .3, .5, .7, 1.0) for sig in (.7, 1.0, 1.3, 1.6, 1.9))[1]
    e, m = score(p, 3000)
    print(f'tail={f} rate={p[0]} median={p[1]} sigma={p[2]} -> total/longest/p99', [round(x, 2) for x in m], 'err', round(e, 3))
