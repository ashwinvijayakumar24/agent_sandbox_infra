#!/bin/bash
# Copy this repo's source (not results) and the linux/amd64 binaries
# (build them first with `make linux`) to PACE project storage.
# Usage: ASI_PACE_STORAGE=/path/on/pace scripts/pace/sync.sh
set -euo pipefail
HOST=${ASI_PACE_HOST:-pace}
DEST=${ASI_PACE_STORAGE:?set ASI_PACE_STORAGE}/asi
cd "$(dirname "$0")/../.."
# Record which commit was synced; benchmark run folders on PACE read it.
{ git rev-parse HEAD | tr -d '\n'; git diff --quiet HEAD -- . ':!benchmarks' || printf ' dirty'; echo; } > GIT_SHA
rsync -az --delete --exclude .git --include 'bin/' --include 'bin/linux_amd64/***' --exclude 'bin/*' \
  --exclude 'benchmarks/runs' --exclude private --exclude traces --exclude .claude \
  ./ "$HOST:$DEST/"
echo "synced to $HOST:$DEST"
