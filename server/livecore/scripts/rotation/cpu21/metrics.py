"""Estimate per-activity CPU from the interior of each 15-second window."""
import json
from collections import defaultdict
from pathlib import Path
from statistics import mean


def analyze(path):
    samples = [x for x in map(json.loads, path.read_text().splitlines()) if x[1]]
    lines = path.with_suffix('.jsonl').read_text().splitlines()
    markers = [line.split() for line in lines if line.startswith('activity ')]
    result = json.loads(lines[-1])
    assert len(markers) == 15 and markers[-1][2] == 'done'
    assert result['connections'] == 2217 and not result['errors']
    groups = defaultdict(list)
    print(path.stem, 'activity cpu% generator% audio video')
    for start, end in zip(markers, markers[1:]):
        # READY falls between the last false and first true sample. Exclude
        # transitions, including up to one sample period of start uncertainty.
        lo = samples[0][0] + int(start[-1])/1000 + 2
        hi = samples[0][0] + int(end[-1])/1000 - 2
        window = [s for s in samples if lo <= s[0] <= hi]
        a, b = window[0], window[-1]
        dt = b[0]-a[0]
        assert dt >= 7
        cpu, gen = [100*(b[k]-a[k])/dt for k in (2,6)]
        audio, video = [int(end[k])-int(start[k]) for k in (3,4)]
        activity = start[2]
        if activity in ('screen','camera','full'):
            assert video > 0, activity
        if activity in ('one','three','full'):
            assert audio > 0, activity
        groups[activity].append(cpu)
        print(activity, round(cpu,2), round(gen,2), audio, video)
    print('mean', {k:round(mean(v),2) for k,v in groups.items()})
    print('socket drops', samples[-1][10]-samples[0][10])


if __name__ == '__main__':
    for file in sorted(Path(__file__).parent.glob('*.stats')):
        analyze(file)
