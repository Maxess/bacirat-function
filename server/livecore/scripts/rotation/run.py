"""Run from isolated /tmp/bench with loopback fixtures; see README."""
import subprocess as sp,sys,os,resource,time,json,threading,pathlib
resource.setrlimit(resource.RLIMIT_NOFILE,(65535,resource.getrlimit(resource.RLIMIT_NOFILE)[1]))
os.environ['GOMAXPROCS']='2'
def udp():
    sock = sum(int(line.split()[-1]) for line in pathlib.Path("/proc/net/udp").read_text().splitlines() if ":4AEF " in line)
    keys, values = [line.split() for line in pathlib.Path("/proc/net/snmp").read_text().splitlines() if line.startswith("Udp:")]
    return sock, int(values[keys.index("RcvbufErrors")])

def stats(pid):
    p=pathlib.Path('/proc')/str(pid)
    s=(p/'stat').read_text().split()
    return [(int(s[13])+int(s[14]))/os.sysconf('SC_CLK_TCK'),int(s[23])*os.sysconf('SC_PAGE_SIZE')/1048576,len(list((p/'fd').iterdir())),int(s[19])]
# Optional two-core server affinity for the activity comparison. The
# generator stays pinned to CPU 1, sharing it with the server in this mode.
server_mask = '0,1' if os.getenv('SERVER_TWO_CORES') == '1' else '0'
for mode in sys.argv[1:]:
    cmd=['/tmp/galene','-http','127.0.0.1:19182','-insecure','-turn','','-udp-range','19183'] if mode=='gal' else ['/tmp/baci','-port','19182','-origin','https://lab.example.test','-socket','/tmp/bench/control.sock','-pion-config','net.json']
    if mode=='baci' and os.getenv('CLASSROOM')=='1':
        pathlib.Path('journal').mkdir(mode=0o700)
        cmd+=['-journal','journal']
    pathlib.Path('control.sock').unlink(missing_ok=True)
    with open(mode+'.log','w') as log,open(mode+'.jsonl','w') as out,open(mode+'.stats','w') as statsfile:
        server=sp.Popen(([] if not os.getenv("PIN_CORES") else ["taskset","-c",server_mask])+cmd,stderr=log,stdout=log);load=None;done=threading.Event();ready=threading.Event()
        try:
            time.sleep(.5);load=sp.Popen(([] if not os.getenv('PIN_CORES') else ['taskset','-c','1'])+['/tmp/load',mode,os.getenv('ROOMS','9'),os.getenv('SECONDS_TEST','300')],stdout=sp.PIPE,text=True)
            def sample():
                while not done.is_set():
                    try:print(json.dumps([time.monotonic(),ready.is_set(),*stats(server.pid),*stats(load.pid),*udp()]),file=statsfile,flush=True)
                    except OSError:return
                    done.wait(1)
            t=threading.Thread(target=sample);t.start()
            for line in load.stdout:
                if not line.startswith("traffic "): print(mode,line.strip()[:120],flush=True)
                print(line.strip(),file=out,flush=True)
                if line.startswith('READY'):
                    ready.set()
                    if mode=='baci' and os.getenv('CLASSROOM')=='1':
                        import book_load
                        book_load.measure()
            if load.wait():raise RuntimeError(mode)
        finally:
            done.set();t.join();server.terminate();server.wait(timeout=10)
