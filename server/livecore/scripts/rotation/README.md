# Local SFU rotation benchmark

Run only in an isolated disposable Linux VM with no public listeners or production data. This is a benchmark fixture, not portal code. Use two CPUs, Go 1.25.5, GOMAXPROCS=2 and a hard FD limit >=65535. Build the client from the livecore module (`go build -o /tmp/load ./scripts/rotation`); the run used the matching Pion and Gorilla versions in Galène's module. Extract `baci-live` from the repository's `artifacts/pion-media.tar.gz` as `/tmp/baci` and build `github.com/jech/galene` commit `a625c003292fedcbeac1cedf26c78829870ffeba` as `/tmp/galene`. Set `runner` to the absolute path of this script directory. On a fresh VM:

```bash
mkdir -m700 /tmp/bench && cd /tmp/bench
mkdir groups data static
for i in {0..8}; do echo '{"wildcard-user":{"password":"localtest","permissions":"present"}}' >groups/r$i.json; done
echo '{"Network":{"SharedUDP":19183}}' >net.json
chmod 600 net.json
ffmpeg -v error -f lavfi -i testsrc2=s=320x180:r=10:d=4 -g 10 -c:v libvpx -b:v 150k clip.ivf
ffmpeg -v error -f lavfi -i sine=frequency=440:duration=3 -ac 2 -ar 48000 -c:a libopus -b:a 32k -page_duration 20000 clip.ogg
python3 "$runner/run.py" baci gal
python3 "$runner/summary.py"
```

Three rooms of 34 and six of 33. Each client has a distinct WebSocket and WebRTC transports. Each room sends one camera plus two simultaneous audio streams from alternating pairs of four other users. The inactive pair sends no audio samples. The four microphone transports are negotiated in warm-up, not recreated at every switch. No user subscribes to itself. During each 300 s measurement the expected audio count is 291 × 2 × 50 × 300 = 8,730,000 packets. Every 2 s the sending pair changes, for 150 windows and 149 changes. Receiver packet counters are after SRTP decryption, not decoded playback. Sequence gaps include reordering and exclude losses at the edges of a track. The histogram records the first audio packet per receiving track in each wall-clock window relative to the scheduled boundary, in integer ms. Late packets can create extra observations; not an end-to-end playout latency measurement.

`*.stats`: JSON arrays of monotonic time, measured-window flag, then server and client process counters (CPU seconds, resident MiB, FD count, OS threads). CPU uses deltas between first and last flagged samples. One core = 100%. `*.jsonl` contains line-oriented progress and a final JSON object. Test logs after client exit include abrupt WebSocket shutdown, outside the measured window. No recording, TURN, portal, browser UI, device capture or WAN impairment. Do not use this as a capacity guarantee.
