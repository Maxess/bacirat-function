"""Aggregate the cumulative process/UDP counters; skip startup and cleanup."""
import csv
import json
import statistics
from pathlib import Path


def aggregate(rows):
    span = rows[-1][0] - rows[0][0]
    result = {}
    for idx, name in [(1,'server'),(4,'client')]:
        cpu=[100*(b[idx]-a[idx])/(b[0]-a[0]) for a,b in zip(rows,rows[1:])]
        rss=[r[idx+1] for r in rows]
        result[name] = dict(mean_cpu=round(100*(rows[-1][idx]-rows[0][idx])/span,2),
                            peak_cpu=round(max(cpu),2),avg_rss=round(statistics.mean(rss),2),
                            peak_rss=round(max(rss),2),peak_fd=max(r[idx+2] for r in rows))
    result['host_rcvbuf_errors']=rows[-1][-2]-rows[0][-2]
    result['socket_drops']=rows[-1][-1]-rows[0][-1]
    return result


if __name__ == '__main__':
    with open('soak.csv') as f:
        rows=[[float(s) for s in row] for row in list(csv.reader(f))[1:] if float(row[2]) and float(row[5])]
    report=aggregate(rows)
    report['seconds_sampled']=rows[-1][0]-rows[0][0]
    report['blocks']=[]
    start=0
    for end in range(600,5401,600):
        j=min(range(len(rows)),key=lambda i:abs(rows[i][0]-end))
        if start==j:break
        report['blocks'].append(aggregate(rows[start:j+1]))
        start=j
    line=Path('soak.log').read_text().splitlines()[-1]
    if line.startswith('{'):
        counters=json.loads(line);counters.pop('hist');report['final']=counters
    print(json.dumps(report,indent=2))
