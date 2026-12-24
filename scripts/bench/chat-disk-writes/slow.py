#!/usr/bin/env python3
"""slow.py <out> <schedule>: runs the schedule on the simulated slow disk, one run at a time, and goes on where <out> ends.

A schedule line is `variant load seed rate median sigma tail`. Every run has 1.2 GB of memory, no swap and 100 s.
If memory's or io's "some avg60" passes 40 the run is killed and thrown away; it is run again once both are under 15."""
import os, shutil, subprocess, sys, time
H = os.path.expanduser('~/bench'); R = H + '/r'
def psi():
    return max(float(open(f'/proc/pressure/{k}').readline().split('avg60=')[1].split()[0]) for k in ('memory', 'io'))
def calm(limit=15):
    while psi() > limit: time.sleep(2)
def scope(cmd, env, limit):
    """The command in its own memory-capped scope; None if it was stopped."""
    p = subprocess.Popen(['sudo', 'systemd-run', '--scope', '-q', '-p', 'MemoryMax=1200M', '-p', 'MemorySwapMax=0', f'--uid={os.getuid()}', f'--gid={os.getgid()}',
        'env', *[f'{k}={v}' for k, v in env.items()], 'timeout', '-k', '3', str(limit), *cmd], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
    while p.poll() is None:
        if psi() > 40:
            subprocess.run(['pkill', '-KILL', '-x', 'chat.test']); p.wait(); return None
        time.sleep(1)
    return p.stdout.read()
if __name__ == '__main__':
    out, sched = sys.argv[1:3]
    jobs = [l.split() for l in open(sched) if l.strip()]
    done = sum(1 for _ in open(out)) if os.path.exists(out) else 0
    bad = 0
    while done < len(jobs):
        v, load, *slow = jobs[done]
        calm(); shutil.rmtree(R, ignore_errors=True); os.makedirs(R)
        subprocess.run(['cp', '--reflink=auto', H + '/base/state.db', R + '/state.db'], check=True)
        env = dict(HOME=os.environ['HOME'], AB_RUN=R + '/state.db', AB_LOAD=load)
        if slow: env['AB_SLOW'] = ' '.join(slow)
        if v in ('ckpt', 'both'): env['AB_CKPT'] = '1'
        if v in ('pieces', 'both'): env['AB_PIECES'] = '1'
        text = scope([H + '/chat.test', '-test.run', 'TestZZDisk$'], env, 100)
        res = [l for l in (text or '').splitlines() if l.startswith('RESULT')]
        if not res:
            bad += 1; print(time.strftime('%T'), 'thrown away:', ' '.join(jobs[done]), 'pressure' if text is None else 'no result', file=sys.stderr, flush=True)
            if bad > 8: sys.exit('too many runs thrown away')
            continue
        with open(out, 'a') as f: f.write(' '.join(jobs[done]) + ' ' + res[0] + '\n')
        done += 1
    shutil.rmtree(R, ignore_errors=True)
