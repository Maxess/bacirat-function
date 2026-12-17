"""Compare paired rotation trials, with CPU in percent of one logical core."""
from pathlib import Path
import json
from statistics import mean

root = Path(__file__).parent
print('name CPU p95 peak RSSmean RSSmax audio video gaps cpu_us_per_received_packet drops errors')
for path in sorted(root.glob('*.stats')):
    with path.open() as f:
        rows = [row for row in map(json.loads, f) if row[1]]
    stats = json.loads(path.with_suffix('.json').read_text())
    def cpu(a, b):
        return 100*(b[2]-a[2])/(b[0]-a[0])
    rates = sorted(cpu(a,b) for a,b in zip(rows,rows[1:]))
    avg = cpu(rows[0], rows[-1])
    print(path.stem, *(round(x,2) for x in (avg,rates[int(.95*len(rates))],max(rates),
          mean(r[3] for r in rows),max(r[3] for r in rows))),stats['audio'],stats['video'],stats['seqGaps'],
          round(avg*600000/(stats['audio']+stats['video']),3),rows[-1][10]-rows[0][10],stats['errors'])
