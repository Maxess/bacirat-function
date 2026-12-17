#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
out=$PWD/dist/livecore-pilot-linux-amd64.tar.gz
mkdir -p dist "$work/overlay" "$work/lab"
archive=artifacts/baci-portal-0.5.29-rc1.tar.gz
sha=$(sed -n 's/^sha=//p' install-portal.sh)
echo "$sha  $archive" | sha256sum -c -
tar -xzf "$archive" -C "$work/lab"
touch "$work/lab/.isolated-lab"
python3 server/livecore/pilot/stage.py "$work/lab"
node --check "$work/lab/school-addon/upload/online-classroom/assets/classroom.js"
(
 cd server/livecore
 go list -deps -f '{{if .Module}}{{.Module.Path}} {{.Module.Dir}}{{end}}' ./cmd/livecore | sort -u | while read -r module dir; do
   [[ -n "$module" && "$module" != baci/livecore ]] || continue
   install -Dm644 "$dir/LICENSE" "$work/licenses/$module/LICENSE"
 done
 node --test pilot/*.test.mjs
 go test -race ./...
 go vet ./...
 CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags='-s -w' -o "$work/baci-live" ./cmd/livecore
)
node server/livecore/scripts/pilot-test.cjs "$work/baci-live" "$work/lab/school-addon/upload/online-classroom/assets/classroom.js"
(cd "$work/lab"; bash server/portal/prepare-assets.sh "$work/lab"; cp -R --parents server/portal/{fonts/Shabnam-*,bootstrap.php,cli.php,movie.php,live-adapter.php,public/index.php,public/portal.css,static-livepilot1} school-addon/upload/online-classroom/{book-import.php,recordings-view.php,textbooks-view.php,reports.php,store.php,lesson.php,api.php,events.php,index.php,room-view.php,assets/classroom.js,assets/pion-room.js} "$work/overlay")
cp server/livecore/pilot/{baci-live.service,baci-movies.service,baci-movies.timer,LAB-fa.md} "$work/"
cp server/livecore/pilot/pion-client.mjs "$work/"
mkdir -p "$work/server/livecore/scripts" "$work/server/recorder"
cp server/livecore/scripts/{delivery.py,render.py,movie_queue.py} "$work/server/livecore/scripts/"
cp server/recorder/transport.py "$work/server/recorder/"
cp server/livecore/scripts/{soak.cjs,render.py} "$work/"
cp "$(cd server/livecore && go list -m -f '{{.Dir}}' github.com/gorilla/websocket)/LICENSE" "$work/GORILLA-LICENSE"
cp server/livecore/pilot/GO-LICENSE "$work/GO-LICENSE"
tar -C "$work" --sort=name --mtime=@0 --owner=0 --group=0 -czf "$out" overlay baci-live baci-live.service baci-movies.service baci-movies.timer LAB-fa.md pion-client.mjs soak.cjs render.py GORILLA-LICENSE GO-LICENSE licenses server
sha256sum "$out"
