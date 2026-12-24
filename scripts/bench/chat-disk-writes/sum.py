import re,statistics as st,collections
d=collections.defaultdict(lambda: collections.defaultdict(list))
for f in ('results1.txt','results2.txt'):
    for l in open(f):
        w=l.split(); 
        for k,v in re.findall(r'(\w+)=([\d.]+)',l): d[(w[1],w[2],w[3],w[0])][k].append(float(v))
O='base ckpt pieces both'.split()
m=lambda x:st.median(x)
for load in ('mixed','mid','text'):
    for v in O:
        r=d.get((load,'idle','trace',v))
        if r: 
            tot=[a+b for a,b in zip(r['wal_mb_written'],r['db_mb_written'])]
            fs=[a+b for a,b in zip(r['fsync_wal'],r['fsync_db'])]
            print('idle',load,v,'n',len(tot),'wal',m(r['wal_mb_written']),'db',m(r['db_mb_written']),'tot',round(m(tot),1),'fs',m(fs),fs,'walmax',r['wal_mb'],'disk',r['disk_mb'])
for load in ('mixed','text'):
    for v in O:
        r=d[(load,'busy','plain',v)]
        print('busy',load,v,*(f"{k}: med {m(r[k]):.0f} {sorted(map(round,r[k]))}" for k in('hold_total_ms','hold_max','wait_ms','writes','wal_mb')))
print('---')
import math,random
random.seed(1)
for k in('hold_total_ms','hold_max','wait_ms'):
  for fac,on in(('ckpt',('ckpt','both')),('pieces',('pieces','both'))):
    for loads in (('mixed',),('text',),('mixed','text')):
      A=[(l,v in on,math.log(x)) for l in loads for v in O for x in d[(l,'busy','plain',v)][k]]
      def diff(A):
        return sum(st.mean([x for l,o,x in A if l==L and o])-st.mean([x for l,o,x in A if l==L and not o]) for L in loads)/len(loads)
      o=diff(A);c=0
      for _ in range(4000):
        B=[]
        for L in loads:
          g=[a for a in A if a[0]==L]; f=[a[1] for a in g]; random.shuffle(f); B+=[(L,y,a[2]) for y,a in zip(f,g)]
        c+=abs(diff(B))>=abs(o)
      print(k,fac,loads,f'x{math.exp(o):.2f} p={c/4000:.3f}')
