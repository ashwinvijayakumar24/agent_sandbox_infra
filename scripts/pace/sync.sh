#!/bin/bash
# Copy this repo's source (not results or binaries) to PACE project storage.
# Usage: ASI_PACE_STORAGE=/path/on/pace scripts/pace/sync.sh
set -euo pipefail
HOST=${ASI_PACE_HOST:-pace}
DEST=${ASI_PACE_STORAGE:?set ASI_PACE_STORAGE}/asi
cd "$(dirname "$0")/../.."
rsync -az --delete --exclude .git --exclude bin --exclude 'benchmarks/runs' --exclude private --exclude traces \
  ./ "$HOST:$DEST/"
echo "synced to $HOST:$DEST"
