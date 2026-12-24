#!/bin/bash
# Builds ~/bench/chat.test with a hook in modernc libc's pwrite, fsync and fdatasync, by a copy of the module and a go.mod outside the repo.
set -e; cd "$(git rev-parse --show-toplevel)"; D=$(go list -m -f '{{.Dir}}' modernc.org/libc); O=~/bench/libc; mkdir -p ~/bench
[ -d $O ] || { cp -r "$D" $O; chmod -R u+w $O; }
python3 - "$D" "$O" <<'P'
import sys, re
d, o = sys.argv[1:]
s = open(d + '/ccgo_linux_amd64.go').read()
for fn, op in (('Xpwrite', 0), ('Xfsync', 1), ('Xfdatasync', 1)):
    s, n = re.subn(r'(\nfunc ' + fn + r'\(tls \*TLS, fd int32[^\n]*\n)', r'\1\tif BenchDisk != nil {\n\t\tBenchDisk(%d, fd)\n\t}\n' % op, s); assert n == 1, fn
open(o + '/ccgo_linux_amd64.go', 'w').write(s + '\n// BenchDisk is called before a pwrite (0) or a sync (1).\nvar BenchDisk func(op int, fd int32)\n')
P
cp go.mod ~/bench/go.mod; cp go.sum ~/bench/go.sum; echo "replace modernc.org/libc => $O" >> ~/bench/go.mod
go test -modfile ~/bench/go.mod -tags benchdisk -c -o ~/bench/chat.test ./internal/chat
