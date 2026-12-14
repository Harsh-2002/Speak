#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
out="${1:-/data/apps/asr/build-ui/asr-ui}"
mkdir -p "$(dirname "$out")"
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o "$out" .
chmod 0755 "$out"
echo "built $out"
