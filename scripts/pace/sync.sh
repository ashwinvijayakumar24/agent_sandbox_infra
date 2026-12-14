#!/bin/bash
# Build the linux/amd64 binaries from the working tree, then copy this
# repo's source (not results) and the binaries to PACE project storage.
# It always builds: a release is named after HEAD, and uploading binaries
# built earlier once put stale binaries under a newer commit's name
# (2026-12-14: two fairness sessions failed on a flag the binary lacked).
# Usage: ASI_PACE_STORAGE=/path/on/pace scripts/pace/sync.sh
#
# Binaries go to bin/releases/<sha>/ and bin/linux_amd64 is a symlink that
# is switched atomically. Existing files are never overwritten: project
# storage is a network file system, and replacing a binary that a job on
# another node is running kills that process with SIGBUS (it happened to
# four sessions on 2026-12-14). Releases older than the newest 10 are pruned.
set -euo pipefail
HOST=${ASI_PACE_HOST:-pace}
DEST=${ASI_PACE_STORAGE:?set ASI_PACE_STORAGE}/asi
cd "$(dirname "$0")/../.."
make linux >/dev/null
# Record which commit was synced; benchmark run folders on PACE read it.
{ git rev-parse HEAD | tr -d '\n'; git diff --quiet HEAD -- . ':!benchmarks' || printf ' dirty'; echo; } > GIT_SHA
REL=$(git rev-parse --short=12 HEAD)$(git diff --quiet HEAD -- . ':!benchmarks' || echo "-dirty-$(date +%s)")
rsync -az --delete --exclude .git --exclude '/bin' \
  --exclude 'benchmarks/runs' --exclude private --exclude traces --exclude .claude \
  ./ "$HOST:$DEST/"
ssh "$HOST" "mkdir -p $DEST/bin/releases"
rsync -az bin/linux_amd64/ "$HOST:$DEST/bin/releases/$REL/"
ssh "$HOST" "set -e; cd $DEST/bin
  if [ -d linux_amd64 ] && [ ! -L linux_amd64 ]; then mv linux_amd64 releases/legacy-\$(date +%s); fi
  ln -sfn releases/$REL linux_amd64.next && mv -T linux_amd64.next linux_amd64
  ls -1dt releases/*/ | tail -n +11 | xargs -r rm -rf"
echo "synced to $HOST:$DEST (binaries: bin/releases/$REL)"
