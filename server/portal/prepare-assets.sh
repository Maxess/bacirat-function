#!/usr/bin/env bash
# Precompress public room files once, not on each cold browser request.
set -euo pipefail
base=$1
out=$base/server/portal/static-524
install -d -m 0755 "$out"
for file in classroom.css classroom.js classroom-entry.js board.js room-attention.js livekit-client.umd.js; do
  src=$base/school-addon/upload/online-classroom/assets/$file
  if [[ $file == livekit-client.umd.js ]]; then
    unzip -p artifacts/school-classroom-plugin-v0.4.44.zip assets/"$file" > "$out/$file.new"
  elif [[ $file == classroom.css ]]; then
    # The old school theme font endpoints do not exist on a standalone VPS.
    sed -e "s|url('../assets/fonts/screen/Vazirmatn-Regular.woff2') format('woff2')|url('/?route=font\&weight=400\&v=33') format('woff2')|g" \
        -e "s|url('../assets/fonts/screen/Vazirmatn-Bold.woff2') format('woff2')|url('/?route=font\&weight=700\&v=33') format('woff2')|g" "$src" > "$out/$file.new"
  else
    cp "$src" "$out/$file.new"
  fi
  test -s "$out/$file.new"
  gzip -n -6 -c "$out/$file.new" > "$out/$file.gz.new"
  chmod 644 "$out/$file.new" "$out/$file.gz.new"
  mv -f "$out/$file.new" "$out/$file"
  mv -f "$out/$file.gz.new" "$out/$file.gz"
done
