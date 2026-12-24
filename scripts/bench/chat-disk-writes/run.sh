#!/bin/bash
# run.sh <variant base|ckpt|pieces|both> <load mixed|text> <idle|busy> <trace|plain>
cd ~/bench; V=$1 L=$2 D=$3 M=$4; R=~/bench/r; rm -rf $R; mkdir -p $R; cp --reflink=auto base/state.db $R/state.db; sync
unset AB_CKPT AB_PIECES
case $V in ckpt|both) export AB_CKPT=1;; esac
case $V in pieces|both) export AB_PIECES=1;; esac
export AB_RUN=$R/state.db AB_LOAD=$L
P=(); if [ $D = busy ]; then for i in 1 2 3; do (e=$((SECONDS+100)); while [ $SECONDS -lt $e ]; do timeout -k 2 30 dd if=/dev/zero of=$R/junk$i bs=256k count=1000 conv=fsync 2>/dev/null; done) & P+=($!); done; sleep 2; fi
w0=$(awk '{for(i=1;i<=NF;i++)if($i~/^wbytes=/){sub("wbytes=","",$i);s+=$i}}END{print s}' /sys/fs/cgroup/io.stat)
if [ $M = trace ]; then T="strace -f --seccomp-bpf -y -T -e trace=pwrite64,write,fsync,fdatasync -o $R/tr"; else T=; fi
OUT=$($T timeout -k 5 150 ~/bench/chat.test -test.run 'TestZZDisk$' -test.timeout 5m | grep RESULT)
[ $D = busy ] && kill ${P[@]} 2>/dev/null
[ $D = idle ] && sync
w1=$(awk '{for(i=1;i<=NF;i++)if($i~/^wbytes=/){sub("wbytes=","",$i);s+=$i}}END{print s}' /sys/fs/cgroup/io.stat)
S=
[ $M = trace ] && S=$(python3 - $R/tr <<'P'
import re,sys
b={'wal':0,'db':0};n={'wal':0,'db':0};t=0;mx=0;pend={}
def f(l): return 'wal' if 'state.db-wal' in l else 'db' if re.search(r'state\.db[>(]',l) else None
for l in open(sys.argv[1]):
    k=f(l); pid=l.split()[0]
    if 'fsync' in l or 'fdatasync' in l:
        if 'resumed' in l: k=pend.pop(pid,None)
        elif k:
            n[k]+=1
            if 'unfinished' in l: pend[pid]=k; continue
        if k:
            m=re.search(r'<([\d.]+)>$',l.strip())
            if m: t+=float(m[1]); mx=max(mx,float(m[1]))
    elif 'pwrite64' in l and k and 'resumed' not in l:
        m=re.search(r', (\d+), \d+(\)| <unf)',l)
        if m: b[k]+=int(m[1])
print(f"wal_mb_written={b['wal']/1e6:.1f} db_mb_written={b['db']/1e6:.1f} fsync_wal={n['wal']} fsync_db={n['db']} fsync_s={t:.2f} fsync_max={mx:.2f}")
P
)
echo "$V $L $D $M $OUT $S disk_mb=$(( (w1-w0)/1000000 ))" | tee -a ~/bench/results.txt
rm -rf $R
