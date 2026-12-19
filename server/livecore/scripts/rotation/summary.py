"""Read run.py outputs from the working directory. Default 300 s, nine rooms."""
import json
import math
from pathlib import Path
from statistics import mean


def percentile(values, q):
    return sorted(values)[math.ceil(len(values)*q)-1]


def summarize(name, seconds=300):
    rows = [row for row in map(json.loads, Path(name+'.stats').read_text().splitlines()) if row[1]]
    lines = Path(name+'.jsonl').read_text().splitlines()
    result = json.loads(lines[-1])
    result['ready'] = next(line for line in lines if line.startswith('READY'))
    result['samples'] = len(rows)
    result['sample_span_s'] = rows[-1][0]-rows[0][0]
    for j, prefix in [(2,'server'),(6,'generator')]:
        cpu = [100*(b[j]-a[j])/(b[0]-a[0]) for a,b in zip(rows, rows[1:])]
        ram = [r[j+1] for r in rows]
        result[prefix] = dict(cpu=100*(rows[-1][j]-rows[0][j])/result['sample_span_s'],
            p95_cpu=percentile(cpu,.95),peak_cpu=max(cpu),avg_rss=mean(ram),max_rss=max(ram),
            first30_rss=mean(ram[:30]),last30_rss=mean(ram[-30:]),
            max_fd=max(r[j+2] for r in rows),max_threads=max(r[j+3] for r in rows))
    times = [ms for ms,n in enumerate(result.pop('hist')) for _ in range(n)]
    result['first_packet_ms'] = dict(n=len(times),median=percentile(times,.5),p95=percentile(times,.95),p99=percentile(times,.99),maximum=max(times))
    result['payload_mbps'] = result['payload']*8/(seconds*1e6)
    traffic = [list(map(int, line.split()[1:])) for line in lines if line.startswith('traffic ')]
    if traffic:
        assert len(traffic)==seconds
        result['driver_lag_ms_p95']=percentile([ms-t*1000 for t,_,_,ms in traffic],.95)
        for column, key, direction in [(1,'sentBytes','ingress'),(2,'receivedBytes','egress')]:
            # Average consecutive ten-second windows using real tick times.
            rates=[(b[column]-a[column])*.008/(b[3]-a[3]) for a,b in zip(traffic,traffic[10:]) if b[3]>a[3]]
            result[direction+'_mbps']=dict(mean=result[key]*8/(seconds*1e6),
                p95_10s=percentile(rates,.95),max_10s=max(rates))
    return result


if __name__=='__main__':
    print(json.dumps({name:summarize(name) for name in ['baci','gal']}, indent=2))
