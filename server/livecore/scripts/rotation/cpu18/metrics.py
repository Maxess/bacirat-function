"""Run alongside the retained rotation samples."""
import json
from pathlib import Path

root = Path(__file__).parent
for name in ('baseline','bundle','full'):
    with (root / (name+'.stats')).open() as f:
        rows = [row for row in map(json.loads, f) if row[1]]
    result = json.loads((root / (name+'.json')).read_text())
    def cpu(a,b):
        return 100*(b[2]-a[2])/(b[0]-a[0])
    rates = sorted(cpu(a,b) for a,b in zip(rows,rows[1:]))
    print(name, 'mean/p95/max CPU', cpu(rows[0],rows[-1]),rates[int(.95*len(rates))],max(rates),
          'mean/max RSS',sum(r[3] for r in rows)/len(rows),max(r[3] for r in rows),
          'socket drops', rows[-1][10]-rows[0][10])
    print({k:v for k,v in result.items() if isinstance(v,int)})
