#!/usr/bin/env python3
"""Step 3: a WAL of about today's largest on an idle disk (1,250 frames) against the change's (4,000), five pairs, no simulated delays."""
import os, random, re, shutil, statistics as st, subprocess, collections, slow
r = random.Random(3); d = collections.defaultdict(list)
for _ in range(5):
    for frames in r.sample([1250, 4000], 2):
        slow.calm(20); shutil.rmtree(slow.R, ignore_errors=True); os.makedirs(slow.R)
        subprocess.run(['cp', '--reflink=auto', slow.H + '/base/state.db', slow.R + '/state.db'], check=True)
        t = slow.scope([slow.H + '/chat.test', '-test.run', 'TestZZWorse$'], dict(HOME=os.environ['HOME'], AB_WORSE=slow.R, AB_FRAMES=frames), 60) or ''
        l = [x for x in t.splitlines() if x.startswith('WORSE')]; print(l[0] if l else 'no result: ' + t[-300:], flush=True)
        for k, v in re.findall(r'(\w+)=([\d.]+)', l[0] if l else ''): d[k, frames].append(float(v))
for k in ('open_ms', 'chat_ms', 'search_ms', 'checkpoint_ms', 'save_during_max_ms'): print(k, *(f'{f} frames: {st.median(d[k, f])} {sorted(d[k, f])}' for f in (1250, 4000)))
shutil.rmtree(slow.R, ignore_errors=True)
