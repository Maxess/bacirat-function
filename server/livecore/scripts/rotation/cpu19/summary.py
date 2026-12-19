import csv
from pathlib import Path
from statistics import median

with Path(__file__).with_name('results.csv').open() as source:
    rows = list(csv.DictReader(source))
assert len(rows) == 96
print('peers bytes batch calls cpu_ns reduction% p95_us p99_us')
for peers in (29, 59):
    for size in (100, 1200):
        for batch in (1, 8, 32, 59):
            group = [r for r in rows if tuple(int(r[k]) for k in ('peers', 'bytes', 'batch')) == (peers, size, batch)]
            assert sorted(int(r['trial']) for r in group) == list(range(6))
            calls, cpu, p95, p99 = [median(float(r[k]) for r in group) for k in ('calls', 'cpu_ns_per_packet', 'p95_us_per_round', 'p99_us_per_round')]
            if batch == 1:
                base = cpu
            print(peers, size, batch, int(calls), round(cpu), round(100*(1-cpu/base), 1), round(p95, 1), round(p99, 1))
