"""Run from fresh benchmark directory with both engines stopped. No identities in output."""
from collections import Counter
import json
from pathlib import Path
from summary import summarize


def report(names=("baci","gal"), seconds=300):
    results={}
    for name in names:
        r=summarize(name, seconds)
        samples=[row for row in map(json.loads,Path(name+'.stats').read_text().splitlines()) if row[1]]
        r['host_udp_errors']=samples[-1][-1]-samples[0][-1]
        r['socket_drops']=samples[-1][-2]-samples[0][-2]
        r['audio_fraction']=r['audio']/((int(r['ready'].split()[1])-9)*3*50*seconds)
        results[name]=r
    attendance=[]
    for path in Path('journal').glob('*.jsonl'):
        raw=json.loads(Path(str(path)+'.report').read_text())
        kinds=Counter(e['Kind'] for e in map(json.loads,path.read_text().splitlines()))
        values=list(raw['Seconds'].values())
        attendance.append(dict(room=int(raw['Room']['Epoch'],16),active=raw['Active'],
                         first=len(raw['First']),students=len(values),minimum=min(values),maximum=max(values),
                         posts=kinds[4],draws=kinds[5],pages=kinds[11]))
    results['attendance']=sorted(attendance,key=lambda r:r['room'])
    results['book']=json.loads(Path('book.json').read_text())
    return results


if __name__=='__main__':
    import argparse
    parser=argparse.ArgumentParser()
    parser.add_argument('--seconds',type=int,default=300)
    print(json.dumps(report(seconds=parser.parse_args().seconds),indent=2))
