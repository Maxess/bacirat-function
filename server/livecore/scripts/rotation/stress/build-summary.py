"""Generate compact measurements from the short lab runs (no raw media)."""
import json
import statistics
import sys
from pathlib import Path

root=Path(sys.argv[1])
report={}
for name in ['baseline','lean','grant1','grant9','grantReady','rec','weak','weak2']:
    lines=(root/(name+'.out')).read_text().splitlines()
    data=json.loads(lines[-1]);hist=data.pop('hist')
    data['first_ms_p50_p95']=[next(i for i in range(len(hist)) if sum(hist[:i+1])>=sum(hist)*p) for p in [.5,.95]]
    data['ready']=next(line for line in lines if line.startswith('READY '))
    rows=[r for r in map(json.loads,(root/(name+'.stats')).read_text().splitlines()) if r[0]>=0 and r[2]>0 and r[5]>0]
    dt=rows[-1][0]-rows[0][0]
    data['process_sample_span']=round(dt,2)
    for index,role in [(1,'server'),(4,'generator')]:
        rss=[r[index+1] for r in rows]
        data[role]={'cpu':round(100*(rows[-1][index]-rows[0][index])/dt,2),'mean_mib':round(statistics.mean(rss),2),'peak_mib':round(max(rss),2)}
    before,after=[int(x.split()[5]) for x in (root/(name+'.udp')).read_text().splitlines()]
    data['host_RcvbufErrors']=after-before
    report[name]=data
report['mp4_bytes']=[int(x.split()[1]) for x in (root/'render.results').read_text().splitlines()]
print(json.dumps(report,indent=2))
