"""Run the local, isolated Baci soak. Write durable minute summaries, not media."""
import json
import os
from pathlib import Path
import resource
import subprocess
import sys
import time


def counters(pid):
    path = Path('/proc')/str(pid)
    row = (path/'stat').read_text().split()
    return [(int(row[13])+int(row[14]))/os.sysconf('SC_CLK_TCK'),
            int(row[23])*os.sysconf('SC_PAGE_SIZE')/1048576, len(list((path/'fd').iterdir()))]


def udp():
    rows = Path('/proc/net/snmp').read_text().splitlines()
    values = [line.split() for line in rows if line.startswith('Udp:')]
    buf = int(dict(zip(*values))['RcvbufErrors'])
    sock = sum(int(line.split()[-1]) for line in Path('/proc/net/udp').read_text().splitlines()[1:]
               if line.split()[1].endswith(':4AEF'))
    return buf, sock


def run(dest):
    dest.mkdir(parents=True, exist_ok=True)
    os.chdir('/tmp/bench')
    resource.setrlimit(resource.RLIMIT_NOFILE, (65535, resource.getrlimit(resource.RLIMIT_NOFILE)[1]))
    os.environ['GOMAXPROCS'] = '2'
    with open(dest/'soak.log','x') as log, open(dest/'soak.csv','x') as csv:
        print('seconds,server_cpu_s,server_mib,server_fd,client_cpu_s,client_mib,client_fd,host_udp_errors,shared_udp_drops',file=csv)
        server = subprocess.Popen(['/tmp/baci','-port','19182','-origin','https://lab.example.test','-socket','/tmp/bench/control.sock','-pion-config','net.json'])
        try:
            time.sleep(.5)
            if server.poll() is not None: raise RuntimeError('server startup')
            client = subprocess.Popen(['/tmp/load','baci','9','5400'],env=dict(os.environ,CHURN='0' if os.getenv('SWITCH')=='1' else '1'),stdout=log)
            try:
                start = None
                prev = ''
                while client.poll() is None:
                    if server.poll() is not None: raise RuntimeError('server terminated')
                    lines = (dest/'soak.log').read_text().splitlines()
                    if lines and lines[-1]!=prev:
                        prev=lines[-1]
                        print(prev[:140],flush=True)
                    if not start and any(line.startswith('READY') for line in lines):
                        start=time.monotonic()
                        initial=udp()
                    if start:
                        try: stats=[*counters(server.pid),*counters(client.pid)]
                        except FileNotFoundError: break
                        print(round(time.monotonic()-start,3),*stats,*(x-y for x,y in zip(udp(),initial)),sep=',',file=csv,flush=True)
                    time.sleep(5 if start else .5)
                if client.wait():raise RuntimeError('load generator failed')
                result=json.loads((dest/'soak.log').read_text().splitlines()[-1]);result.pop('hist')
                print(result,flush=True)
            finally:
                if client.poll() is None:client.terminate();client.wait()
        finally:
            server.terminate();server.wait()


if __name__=='__main__': run(Path(sys.argv[1]).resolve())
