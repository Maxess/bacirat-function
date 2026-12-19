"""Read-only Linux host comparison. Run on an isolated VPS with external clients."""
import argparse
import json
import time
from pathlib import Path


def sample(nic):
    # Guest time is already included in user/nice. Exclude idle and iowait.
    cpu = list(map(int, Path('/proc/stat').read_text().splitlines()[0].split()[1:9]))
    mem = {line.split(':')[0]: int(line.split()[1]) for line in Path('/proc/meminfo').read_text().splitlines()}
    return (sum(cpu), sum(cpu)-cpu[3]-cpu[4], (mem['MemTotal']-mem['MemAvailable'])/1024,
            *(int((nic/'statistics'/f'{direction}_bytes').read_text()) for direction in ('rx','tx')))


def measure(label, nic, seconds):
    first = sample(nic)
    start = time.monotonic()
    last = first
    cpu, ram = [], []
    for tick in range(1, seconds+1):
        time.sleep(max(0, start+tick-time.monotonic()))
        row = sample(nic)
        if row[0] <= last[0] or any(row[i] < last[i] for i in (3,4)):
            raise RuntimeError('Counter reset; repeat measurement')
        cpu.append(100*(row[1]-last[1])/(row[0]-last[0]))
        ram.append(row[2])
        last = row
    return dict(label=label, scope='whole host, no client verification', seconds=round(time.monotonic()-start,2),
                cpu_mean_pct=round(sum(cpu)/seconds,2), cpu_peak_pct=round(max(cpu),2),
                ram_mean_mib=round(sum(ram)/seconds,2),ram_peak_mib=round(max(ram),2),
                rx_bytes=last[3]-first[3],tx_bytes=last[4]-first[4])


if __name__ == '__main__':
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('label',choices=['idle','baci','galene'])
    p.add_argument('interface',choices=[d.name for d in Path('/sys/class/net').iterdir()])
    p.add_argument('--seconds',type=int,default=300)
    a = p.parse_args()
    if not 1 <= a.seconds <= 3600:
        p.error('seconds must be between 1 and 3600')
    print(json.dumps(measure(a.label,Path('/sys/class/net')/a.interface,a.seconds)))
