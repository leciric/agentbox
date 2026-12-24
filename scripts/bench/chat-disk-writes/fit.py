#!/usr/bin/env python3
"""Fits the stalls of the simulated disk to today's busy-disk runs, mixed load only.

A quick model, not the benchmark: six chats that each save a second after the last save ended, one
lock, writes that wait while the disk is stalled. Target: medians of the six untraced `base mixed busy`
runs in results1/2 (before the memory shortage). f is the tail-page coupling (see README)."""
import math, random, statistics as st, sys
TARGET = dict(total=12.8, max=4.6, p99=1.21, wait=41.6)
FSYNC = (0.83, 0.95, 20.0)  # ln-median, sigma, cap: 37 traced fsyncs of base and pieces, 132.6 s, max 18.5 s

def run(seed, rate, med, sig, f):
    r = random.Random(seed); T = 61.0
    stalls, t = [], r.expovariate(rate)
    while t < T + 30:
        d = min(12.0, med * math.exp(sig * r.gauss(0, 1))); stalls.append((t, t + d)); t += d + r.expovariate(rate)
    # Checkpoints every 10 s (one at a time) each sync the WAL: writes wait for f of it.
    c = 10.0; blocks = []
    while c < T:
        d = min(FSYNC[2], math.exp(FSYNC[0] + FSYNC[1] * r.gauss(0, 1))); blocks.append((c, c + f * d)); c = max(c + 10, c + d)
    win = sorted(stalls + blocks); due = [(i * .17 + 1, i) for i in range(6)]; free = 0; holds = []; wait = 0
    while due:
        due.sort(); at, who = due.pop(0)
        if at > T: continue
        s = max(at, free); e = s + .0007
        for a, b in win:
            if a <= e < b: e = b
        holds.append(e - s); wait += s - at; free = e; due.append((e + 1.05, who))
    holds.sort(); return sum(holds), holds[-1], holds[int(.99 * (len(holds) - 1))], wait

def score(p, f, n=60):
    x = list(zip(*[run(s, *p, f) for s in range(n)])); m = [st.median(v) for v in x]
    return sum(math.log(a / b) ** 2 for a, b in zip(m, TARGET.values())), m

for f in map(float, sys.argv[1:] or ['0.05', '0.33']):
    best = min((score((rate, med, sig), f)[0], (rate, med, sig)) for rate in (.1, .15, .2, .3, .4, .5) for med in (.15, .25, .35, .5, .7) for sig in (.7, 1.0, 1.3, 1.6))
    s, m = score(best[1], f, 300)
    print(f"f={f} rate={best[1][0]}/s median={best[1][1]}s sigma={best[1][2]} -> total/max/p99/wait", [round(v, 2) for v in m], 'target', list(TARGET.values()), 'err', round(s, 3))
