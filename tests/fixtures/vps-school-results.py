"""Summarize only the phase-marked guest counter intervals; verify all receipts."""
import argparse
from array import array
import json
import math
from pathlib import Path
import re
import statistics
import subprocess


def require(ok, text):
    if not ok:
        raise ValueError(text)


def percentile(data, percent=.95):
    ordered = sorted(data)
    return ordered[max(0, math.ceil(len(ordered)*percent)-1)]


def busy(jiffies):
    # User, nice, system, IRQ and softIRQ. Don't count idle, iowait or steal.
    return sum(jiffies[i] for i in (0,1,2,5,6))


def metric(rows):
    windows = [(a,b,b['t']-a['t']) for a,b in zip(rows, rows[1:])]
    minimum = .18 if rows[0]['phase'] == 'join' else .7
    require(len(windows) >= 2 and all(minimum <= dt <= 4 for a,b,dt in windows), 'insufficient or discontinuous samples')
    a, b = rows[0], rows[-1]
    elapsed = b['t'] - a['t']
    delta = lambda get: get(b)-get(a)
    cpus = len(a['cpu'])-1
    cpu = [100*(busy(y['cpu']['cpu']) - busy(x['cpu']['cpu']))/(cpus*x['hz']*dt) for x,y,dt in windows]
    cores = [max(100*(busy(y['cpu'][core])-busy(x['cpu'][core]))/(x['hz']*dt)
                 for core in x['cpu'] if core != 'cpu') for x,y,dt in windows]
    steal = delta(lambda r:r['cpu']['cpu'][7])*100/(a['hz']*cpus*elapsed)
    used = [(r['mem_total']-r['mem_available'])/1024 for r in rows]
    network = lambda key: delta(lambda r:r['network'][key])/elapsed
    units = {}
    for u in a['units']:
        rates = [(y['units'][u]['cpu_us']-x['units'][u]['cpu_us'])/dt/1e6 for x,y,dt in windows]
        ram = [r['units'][u]['mem']/2**20 for r in rows]
        units[u] = dict(cpu_cores_mean=delta(lambda r:r['units'][u]['cpu_us'])/elapsed/1e6,
                        cpu_cores_p95=percentile(rates), cpu_cores_peak=max(rates),
                        ram_mib_peak_sampled=max(ram), ram_mib_p95=percentile(ram),
                        tasks_peak_sampled=max(r['units'][u]['pids'] for r in rows), oom_kills=delta(lambda r:r['units'][u]['oom_kill']))
    disk_total = min(r['disk_total_bytes'] for r in rows)
    disk_used_peak = max(r['disk_used_bytes'] for r in rows)
    disk_free_min = min(r['disk_free_bytes'] for r in rows)
    rx_bytes = delta(lambda r:r['network']['rx_bytes'])
    tx_bytes = delta(lambda r:r['network']['tx_bytes'])
    rx_mbps = network('rx_bytes')*.000008
    return dict(vcpus=cpus, seconds=elapsed, intervals=len(windows), samples=len(rows), cpu_mean_pct=statistics.mean(cpu), cpu_p95_pct=percentile(cpu),
        cpu_peak_pct=max(cpu), peak_core_p95_pct=percentile(cores), steal_mean_pct=steal, ram_mib_visible=a['mem_total']/1024, ram_mib_used_peak=max(used),
        ram_mib_used_p95=percentile(used), ram_mib_available_min=min(r['mem_available'] for r in rows)/1024,
        spool_disk_min_free_mib=min(r['spool_free_bytes'] for r in rows)/2**20, disk_total_gib=disk_total/2**30,
        disk_used_peak_gib=disk_used_peak/2**30, disk_free_min_gib=disk_free_min/2**30,
        disk_used_peak_pct=100*disk_used_peak/disk_total,
        swap_mib_peak=max(r['swap_kib'] for r in rows)/1024, tx_mbps=network('tx_bytes')*.000008, rx_mbps=rx_mbps,
        tx_bytes=tx_bytes, rx_bytes=rx_bytes, tx_gb=tx_bytes/1e9, rx_gb=rx_bytes/1e9,
        rx_gb_per_active_hour=rx_mbps*.45, quota90_active_hours=(90/(rx_mbps*.45) if rx_mbps > 0 else None),
        tx_p95_mbps=percentile([(y['network']['tx_bytes']-x['network']['tx_bytes'])*.000008/dt for x,y,dt in windows]),
        tx_pps=network('tx_packets'), rx_pps=network('rx_packets'), nic_drops=delta(lambda r:r['network']['tx_dropped']+r['network']['rx_dropped']),
        sfu_udp_syscalls_per_s={k:delta(lambda r:r['sfu_syscalls'][k])/elapsed for k in a.get('sfu_syscalls',{})},
        udp_receive_buffer_errors=delta(lambda r:r['udp'].get('RcvbufErrors',0)),
        udp_send_buffer_errors=delta(lambda r:r['udp'].get('SndbufErrors',0)),
        udp_buffer_errors=delta(lambda r:r['udp'].get('RcvbufErrors',0)+r['udp'].get('SndbufErrors',0)),
        lo_tx_mbps=delta(lambda r:r['loopback']['tx_bytes'])*.000008/elapsed,
        oom_kills=delta(lambda r:r['oom']), recorder_source_bytes_per_second=max(0,delta(lambda r:r['source_bytes']))/elapsed,
        min_live_sources=min(len(r['open_sources']) for r in rows), peak_live_sources=max(len(r['open_sources']) for r in rows),
        recorder_source_peak_bytes=max(r['source_bytes'] for r in rows), recorder_spool_peak_bytes=max(r['spool_bytes'] for r in rows), units=units)


def verify_film(file, expected_minimum, room):
    expected_mics = 3 if room <= 7 else 2
    ffprobe = subprocess.check_output(['ffprobe','-v','error','-show_streams','-show_format','-of','json',str(file)])
    probe = json.loads(ffprobe)
    streams = {s['codec_type']:s for s in probe['streams']}
    require(set(streams) == {'video','audio'} and len(probe['streams']) == 2, 'video and audio required')
    v, a = streams['video'], streams['audio']
    require((v['codec_name'],v['width'],v['height'],a['codec_name'],a['channels']) == ('h264',1280,720,'aac',1), 'unexpected packaged output')
    duration = float(probe['format']['duration'])
    require(expected_minimum <= duration < expected_minimum+60, f'unexpected film length {duration:.2f}')
    subprocess.run(['ffmpeg','-v','error','-xerror','-nostdin','-threads','2','-i',str(file),'-f','null','-'],check=True)
    # Take several off-boundary snippets. Every expected test microphone must be audible.
    peaks = []
    for skip in (7, int(duration/2), int(duration)-8):
        out = subprocess.check_output(['ffmpeg','-v','error','-nostdin','-ss',str(skip),'-i',str(file),'-t','1.0',
                                       '-vn','-ac','1','-ar','8000','-f','s16le','-'])
        pcm = array('h',out)
        require(len(pcm) >= 7200, 'missing audio region')
        levels = []
        for hz in (440,730,1030):
            step = 2*math.pi*hz/8000
            levels.append(round(2*abs(sum(v*complex(math.cos(i*step),math.sin(i*step)) for i,v in enumerate(pcm)))/len(pcm),1))
        require(all(value >= 15 for value in levels[:expected_mics]), f'missing synthetic voice at {skip}s: {levels}')
        peaks.append(levels)
    width, height = 160, 90
    raw = subprocess.check_output(['ffmpeg','-v','error','-xerror','-nostdin','-threads','2','-ss','5','-i',str(file),
                                   '-t',str(int(duration)-10),'-an','-vf',f'fps=1,scale={width}:{height}',
                                   '-pix_fmt','rgb24','-f','rawvideo','-'],timeout=45)
    size = width*height*3
    frames = [raw[i:i+size] for i in range(0,len(raw),size)]
    need_frames = max(8,len(frames)//2)
    markers = []
    for frame in frames:
        gold = blue = ink = camera = screen = 0
        for r,g,b in zip(frame[::3],frame[1::3],frame[2::3]):
            gold += r > 170 and 105 < g < 198 and b < 70
            blue += r < 75 and 24 < g < 95 and b > 132
            ink += r > 154 and g < 90 and 50 < b < 135
            camera += r > 144 and g < 85 and b >= 148
            screen += r < 112 and g > 148 and b < 95
        markers.append((gold > 120 and blue > 100 and ink >= 10,camera >= 12,screen >= 12))
    proof = 'pdf_and_ink' if room <= 7 else ('camera' if room == 8 else 'screen')
    seen = sum(row[0 if room <= 7 else room-7] for row in markers)
    require(seen >= need_frames, f'expected {proof} in {file.name}: {seen}/{len(frames)} sampled frames')
    if room > 7:
        moving = sum(sum(abs(a-b) for a,b in zip(u,v)) > 2*size for u,v in zip(frames,frames[1:]))
        require(moving >= 4, f'{proof} is static in {file.name}')
    return dict(duration_s=duration, bytes=file.stat().st_size, tones_checked=expected_mics, tone_levels=peaks,
                checked_visual=proof, marker_frames=seen, sampled_frames=len(frames))


def verify_plan_film(file, expected_minimum):
    ffprobe = subprocess.check_output(['ffprobe','-v','error','-show_streams','-show_format','-of','json',str(file)])
    probe = json.loads(ffprobe)
    streams = {s['codec_type']:s for s in probe['streams']}
    require(set(streams) == {'video','audio'} and len(probe['streams']) == 2, 'plan recording must contain one video and one audio stream')
    video, audio = streams['video'], streams['audio']
    require((video['codec_name'],video['width'],video['height'],audio['codec_name'],audio['channels']) == ('h264',1280,720,'aac',1),
            'unexpected plan recording format')
    duration = float(probe['format']['duration'])
    require(expected_minimum <= duration < expected_minimum+60, f'unexpected plan film length {duration:.2f}')
    subprocess.run(['ffmpeg','-v','error','-xerror','-nostdin','-threads','2','-i',str(file),'-f','null','-'],check=True)
    raw = subprocess.check_output(['ffmpeg','-v','error','-nostdin','-i',str(file),'-vn','-ac','1','-ar','8000','-f','s16le','-'],timeout=90)
    pcm = array('h',raw)
    window = 8000
    kernels = {}
    for hz in (440,730,1030):
        step = 2*math.pi*hz/8000
        kernels[hz] = [complex(math.cos(i*step),math.sin(i*step)) for i in range(window)]
    hits = {hz:0 for hz in kernels}
    voice_windows = 0
    for start in range(5*8000, max(5*8000,len(pcm)-10*8000), 2*8000):
        segment = pcm[start:start+window]
        if len(segment) != window: continue
        levels = {hz:2*abs(sum(sample*k for sample,k in zip(segment,kernels[hz],strict=True)))/window for hz in kernels}
        for hz, level in levels.items():
            if level >= 15: hits[hz] += 1
        if max(levels.values()) >= 15: voice_windows += 1
    require(min(hits.values()) >= 3, f'not all three rotating microphone sources were audible: {hits}')
    require(voice_windows >= 10, f'too few voiced windows in plan recording: {voice_windows}')
    width, height = 160, 90
    raw_video = subprocess.check_output(['ffmpeg','-v','error','-xerror','-nostdin','-threads','2','-ss','5','-i',str(file),
                                         '-t',str(int(duration)-10),'-an','-vf',f'fps=1,scale={width}:{height}',
                                         '-pix_fmt','rgb24','-f','rawvideo','-'],timeout=90)
    size = width*height*3
    frames = [raw_video[i:i+size] for i in range(0,len(raw_video),size)]
    markers = []
    for frame in frames:
        green = 0
        for r,g,b in zip(frame[::3],frame[1::3],frame[2::3]):
            green += r < 112 and g > 148 and b < 95
        markers.append(green >= 12)
    seen = sum(markers)
    require(seen >= max(8,len(frames)//2), f'screen share marker missing from {file.name}: {seen}/{len(frames)} frames')
    moving = sum(sum(abs(a-b) for a,b in zip(x,y)) > 2*size for x,y in zip(frames,frames[1:]))
    require(moving >= 4, f'screen-share recording is static in {file.name}')
    return dict(duration_s=duration, bytes=file.stat().st_size, tone_windows=hits, voiced_windows=voice_windows,
                screen_marker_frames=seen, sampled_frames=len(frames), moving_pairs=moving)


def verify_plan(a, work, results):
    live = results['live']
    require(a.quality == 'high' and a.count in (0,3), 'unexpected plan QA matrix')
    required_phases = {'idle','join','warmup','live'}
    if a.count:
        required_phases.add('wait')
    require(required_phases <= set(results), 'missing an independently sampled rehearsal phase')
    rows = [json.loads(line) for line in (work/'counters.jsonl').read_text().splitlines()]
    live_rows = [r for r in rows if r['phase'] == 'live']
    board = [json.loads(line) for line in (work/'board.jsonl').read_text().splitlines()]
    require(len(board) >= (a.seconds-6)//2 and all(r['readers'] == 4 and r['tick'] == i for i,r in enumerate(board,1)),
            'all four packaged-classroom whiteboards must receive and return each delta')
    expected_rooms = {str(i) for i in range(1,a.count+1)}
    require(all(set(r['open_sources']) == expected_rooms for r in live_rows), 'unexpected active recordings during the live plan')
    observed = {key:live_rows[-1]['open_sources'][key]-live_rows[0]['open_sources'][key] for key in expected_rooms}
    require(all(size > 5000*live['seconds'] for size in observed.values()), 'one or more school-approved recording sources did not grow')
    require(live['seconds'] >= a.seconds-3 and live['vcpus'] == 3, 'expected steady interval on the three-vCPU VM')
    require(live['oom_kills'] == live['swap_mib_peak'] == 0 and all(not u['oom_kills'] for u in live['units'].values()),
            'VM memory pressure or OOM')
    require(live['ram_mib_available_min'] > 128 and live['cpu_p95_pct'] < 80 and live['peak_core_p95_pct'] < 90,
            'insufficient live CPU or RAM headroom under the announced plan profile')
    require(live['disk_total_gib'] >= 40 and live['disk_free_min_gib'] > 10,
            'the virtual 50-GB disk lacks usable headroom')
    require(20 < live['tx_mbps'] < 150 and .5 < live['rx_mbps'] < 10 and live['tx_pps'] > 3000,
            'guest NIC did not carry the expected four-share/rotating-audio workload')
    require(live['nic_drops'] == live['udp_buffer_errors'] == 0, 'guest NIC or UDP receive/send buffer dropped packets')
    require((live['recorder_source_bytes_per_second'] > 0) == (a.count > 0), 'recording source growth does not match the matrix')
    status = json.loads((work/'closed.json').read_text())
    require(len(status) == a.count and len(list(work.glob('received-*.mp4'))) == a.count, 'missing or excess school recording receipts')
    for name, record in status.items():
        require(re.fullmatch(r'QA-C0[1-4]',name) is not None, 'unexpected plan recording receipt')
        room = int(name[-2:])
        require(record['state'] == 'delivered' and record['cleaned'] and record['sent'] == record['total'] == 1
                and str(record['message']) == str(3200+room), 'site plugin did not settle the synthetic recording receipt')
        require(record['rendered_at'] >= record['not_before'], 'plan recording rendered before the plugin approval window')
        print(f'QA_SCHOOL_RECEIPT verifying {name}: {record["state"]}',flush=True)
    films = {name:verify_plan_film(work/f'received-{name}.mp4',a.seconds-2) for name in status}
    media_log = (work/'load.log').read_text()
    media = [dict(re.findall(r'(\w+)=([.\d]+)', line)) for line in media_log.splitlines() if line.startswith('QA_SCHOOL_MEDIA ')]
    require(len(media) >= 6, 'too few measured media windows for the plan run')
    require(min(float(w['min_payload_ratio']) for w in media) >= .90 and min(float(w['min_offer_pace']) for w in media) >= .96,
            'the real WebRTC source or subscriber fell behind the expected schedule')
    require(2.5 <= statistics.median(float(w['active_mic_equiv']) for w in media) <= 3.5,
            'the rotating microphone duty cycle did not match the 6s-on/2s-gap schedule')
    require(statistics.median(float(w['screen_kbps']) for w in media) >= 1350,
            'four high-profile screen sources were under-driven')
    for phase, metric_row in results.items():
        quota90 = metric_row['quota90_active_hours']
        quota90_text = 'n/a' if quota90 is None else f'{quota90:.2f}'
        print(f"QA_SCHOOL_PLAN_METRICS phase={phase} captures={a.count} vcpus={metric_row['vcpus']} seconds={metric_row['seconds']:.1f} "
              f"cpu_mean={metric_row['cpu_mean_pct']:.1f}% cpu_p95={metric_row['cpu_p95_pct']:.1f}% hot_core_p95={metric_row['peak_core_p95_pct']:.1f}% "
              f"ram_peak_mib={metric_row['ram_mib_used_peak']:.1f} ram_available_min_mib={metric_row['ram_mib_available_min']:.1f} "
              f"disk_used_peak_gib={metric_row['disk_used_peak_gib']:.2f} disk_free_min_gib={metric_row['disk_free_min_gib']:.2f} "
              f"rx={metric_row['rx_mbps']:.3f}Mbps rx_gb={metric_row['rx_gb']:.5f} tx={metric_row['tx_mbps']:.3f}Mbps tx_gb={metric_row['tx_gb']:.5f} "
              f"quota90_active_hours={quota90_text} tx_pps={metric_row['tx_pps']:.0f} nic_drops={metric_row['nic_drops']} "
              f"udp_buffer_errors={metric_row['udp_buffer_errors']} source_peak_mib={metric_row['recorder_source_peak_bytes']/2**20:.1f}")
    compact = lambda value: json.dumps(value,ensure_ascii=True,separators=(',',':'))
    overview = dict(vps_version='1.3.5',site_version='0.4.32',plugin_version='0.4.32',vm_vcpus=3,vm_ram_mib=3072,vm_disk_gib=50,
                    rooms=4,teachers=4,pupils=80,participants=84,screen_shares=4,microphone_publishers=12,
                    max_concurrent_microphones=4,scheduled_peak_concurrent_microphones=3,
                    scheduled_mean_concurrent_microphones=3.0,speech_seconds=6,pause_seconds=2,
                    room_stagger_seconds=2,screen_profile='1280x720@15fps; target payload 500kbps',recordings=a.count,
                    recording_capture_limit=3,phases=results,media_window_count=len(media),
                    active_mic_equiv_median=statistics.median(float(w['active_mic_equiv']) for w in media),
                    screen_kbps_median=statistics.median(float(w['screen_kbps']) for w in media),films=films,
                    site_sha256='d158dd4e151c0c658456be27b6ddcae462affbd6a4d0831a69eabd7079170766',
                    plugin_sha256='28aa94b4cbe5c08da7f01cf957a2bd95a6be56452f090388120ec0b24363d2aa')
    a.output.write_text(json.dumps(overview,indent=2)+'\n')
    print('QA_SCHOOL_PLAN_RESULT',compact(overview))


def main():
    p = argparse.ArgumentParser()
    p.add_argument('workdir',type=Path)
    p.add_argument('output',type=Path)
    p.add_argument('count',type=int,choices=[0,3,9])
    p.add_argument('quality',choices=['low','medium','high'])
    p.add_argument('seconds',type=int)
    p.add_argument('trial',nargs='?',default='standard',choices=['standard','baseline','udp-batch','candidate'])
    p.add_argument('--bell', type=int, choices=[1,2], default=1)
    p.add_argument('--plan', action='store_true')
    a = p.parse_args()
    work = a.workdir
    rows = [json.loads(line) for line in (work/'counters.jsonl').read_text().splitlines()]
    results = {phase:metric(phase_rows) for phase in ('idle','join','warmup','live','reconnect','wait','render')
               if len(phase_rows := [r for r in rows if r['phase'] == phase]) >= 3}
    if a.plan:
        verify_plan(a, work, results)
        return
    live = results['live']
    live_rows = [r for r in rows if r['phase'] == 'live']
    board = [json.loads(row) for row in (work/'board.jsonl').read_text().splitlines()]
    require(len(board) >= (a.seconds-6)//2 and all(t['readers'] == 7 and t['tick'] == i for i,t in enumerate(board,1)),
            'all seven PDF whiteboards must receive the synthetic updates')
    offset = (a.bell-1)*16
    rooms = range(1,10) if a.count == 9 else [1,8,9] if a.count == 3 else []
    expected = {str(offset+i) for i in rooms}
    require(all(set(r['open_sources']) == expected for r in live_rows), 'expected independent active source per approved class throughout window')
    observed = {key:live_rows[-1]['open_sources'][key]-live_rows[0]['open_sources'][key] for key in expected}
    require(all(size > 5000*live['seconds'] for size in observed.values()), 'one or more live sources did not grow through the measurement')
    require(live['seconds'] >= a.seconds-3 and live['vcpus'] == 2, 'expected steady interval on 2 vCPUs')
    require(live['oom_kills'] == live['swap_mib_peak'] == 0 and all(not u['oom_kills'] for u in live['units'].values()), 'guest memory failure')
    require(10 < live['tx_mbps'] < 80 and 0 < live['rx_mbps'] < 20 and live['tx_pps'] > 23000, 'guest did not forward the expected workload')
    require((live['recorder_source_bytes_per_second'] > 0) == (a.count > 0), 'source growth must match capture status')
    status = json.loads((work/'closed.json').read_text())
    require(len(status) == a.count, 'unexpected number of school receipts')
    require(len(list(work.glob('received-*.mp4'))) == a.count, 'missing or excess uploads')
    peer = (work/'load.log').read_text()
    media = [dict(re.findall(r'(\w+)=([.\d]+)', line)) for line in peer.splitlines() if line.startswith('QA_SCHOOL_MEDIA ')]
    require(len(media) >= 6, 'too few valid offered and received media windows')
    if a.quality == 'high':
        require(statistics.median(float(w['camera_kbps']) for w in media) >= 310
                and statistics.median(float(w['screen_kbps']) for w in media) >= 435, 'high-profile source was under-driven')
    films = {}
    for name, record in status.items():
        require(re.fullmatch(r'QA-C0[1-9]',name) is not None, 'unexpected synthetic class')
        index = int(name[-2:])
        require(record['state'] == 'delivered' and record['cleaned'] and record['sent'] == record['total'] == 1
                and str(record['message']) == str(3200+index+100*(a.bell-1)), 'school receipt did not settle')
        require(record['rendered_at'] >= record['not_before'], 'render before permission')
        print(f'QA_SCHOOL_RECEIPT verifying {name}: {record["state"]}',flush=True)
        films[name] = verify_film(work/f'received-{name}.mp4', a.seconds-2, index)
        films[name]['rendered_after_eligible_s'] = record['rendered_at'] - record['not_before']
    compact = lambda val: json.dumps(val,ensure_ascii=True,separators=(',',':'))
    for phase,m in results.items():
        print(f"QA_SCHOOL_METRICS phase={phase} captures={a.count} quality={a.quality} vcpus={m['vcpus']} seconds={m['seconds']:.1f} "
              f"cpu_mean={m['cpu_mean_pct']:.1f}% cpu_p95={m['cpu_p95_pct']:.1f}% hot_core_p95={m['peak_core_p95_pct']:.1f}% "
              f"steal_mean={m['steal_mean_pct']:.1f}% ram_peak_mib={m['ram_mib_used_peak']:.1f} recorder_ram_mib={m['units']['recorder']['ram_mib_peak_sampled']:.1f} "
              f"sfu_cpu_cores={m['units']['sfu']['cpu_cores_mean']:.3f} recorder_cpu_cores={m['units']['recorder']['cpu_cores_mean']:.3f} "
              f"renderer_ram_mib={m['units']['postprocess']['ram_mib_peak_sampled']:.1f} "
              f"tx={m['tx_mbps']:.3f}Mbps tx_p95={m['tx_p95_mbps']:.3f}Mbps rx={m['rx_mbps']:.3f}Mbps tx_pps={m['tx_pps']:.0f} "
              f"lo={m['lo_tx_mbps']:.3f}Mbps drops={m['nic_drops']} udp_buffer_errors={m['udp_buffer_errors']} source_Bps={m['recorder_source_bytes_per_second']:.1f}")
    print('QA_SCHOOL_FILMS', compact({name:{key:value for key,value in info.items() if key != 'tone_levels'} for name,info in films.items()}))
    overview = dict(cpu_model=(work/'cpu-model.txt').read_text().strip(), active_whiteboards=7, strokes_per_board=len(board),
                    max_board_delta_json_bytes=max(t['max_delta_json_bytes'] for t in board), capture_bytes_by_room=observed,
                    join=results.get('join'), live=live, render=results.get('render'))
    print('QA_SCHOOL_RESULT', compact(overview))
    bounds = dict(min_subscriber_payload_ratio=min(float(w['min_payload_ratio']) for w in media),
                  min_offer_pace=min(float(w['min_offer_pace']) for w in media),
                  **{key+'_median':statistics.median(float(w[key]) for w in media) for key in
                     ('audio_kbps','camera_kbps','screen_kbps','audio_source_pps')},
                  median_late_audio_gap_pct=statistics.median(float(w['late_audio_gap_pct']) for w in media),
                  max_late_audio_gap_pct=max(float(w['late_audio_gap_pct']) for w in media),
                  worst_receiver_late_audio_gap_pct=max(float(w['worst_audio_gap_pct']) for w in media), media_windows=len(media))
    print('QA_SCHOOL_OFFER', compact(bounds))
    probe = work/'udp-probe.json'
    measured = {'audio_probe':json.loads(probe.read_text())} if probe.exists() else {}
    a.output.write_text(json.dumps(dict(pupils=180,teachers=9,rooms=9,active_microphones=25,quality=a.quality,recordings=a.count,variant=a.trial,
        profile='full',test_only_raised_capture_limit=a.count == 9 and a.trial != 'candidate',phases=results,media=bounds,films=films,
        **measured, **{k:overview[k] for k in ('cpu_model','active_whiteboards','strokes_per_board','max_board_delta_json_bytes','capture_bytes_by_room')}),indent=2)+'\n')


if __name__ == '__main__':
    main()
