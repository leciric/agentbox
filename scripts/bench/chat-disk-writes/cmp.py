import re,statistics as st,collections,sys
T={('base','mixed'):(12.8,4.6,1.22,41.6),('base','text'):(14.8,4.0,.75,37.9),('pieces','text'):(16.5,5.1,.86,51.9)}
d=collections.defaultdict(list)
for l in open(sys.argv[1]):
    w=l.split();k=dict(re.findall(r'(\w+)=([\d.]+)',l)); d[(w[0],w[1],w[6])].append({a:float(b) for a,b in k.items()})
for k,r in sorted(d.items()):
    m=[st.median(x[f] for x in r)/1000 for f in('hold_total_ms','hold_max','hold_p99','wait_ms')]
    print(k,'n',len(r),*(f"{n} {a:.2f} ({a/b:.2f}x)" for n,a,b in zip(('total','max','p99','wait'),m,T[k[:2]])),'| totals',[round(x['hold_total_ms']/1000,1) for x in r],'| share stall/tail/sync %',[round(100*sum(x[c] for x in r)/sum(x['hold_total_ms'] for x in r)) for c in('save_stall_ms','save_tail_ms','save_sync_ms')],'ckpt syncs',[int(x['checkpoint_sync_n']) for x in r])
