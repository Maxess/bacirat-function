#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../../server/livecore"
CGO_ENABLED=1 go build -trimpath -buildvcs=false -tags 'sqlite_omit_load_extension netgo osusergo' -ldflags '-s -w -extldflags=-static' -o "${1:?output path}" ./cmd/native
