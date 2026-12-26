#!/usr/bin/env bash
set -eu
"${FFMPEG:-ffmpeg}" -loglevel error -nostdin -i "$1" -t 30 -an -vf scale=320:180,fps=12 -c:v libvpx -threads 1 -g 12 -b:v 160k -f ivf "$2.ivf" -t 30 -vn -c:a libopus -frame_duration 20 -page_duration 20000 -b:a 32k "$2.ogg"
