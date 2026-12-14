#!/bin/bash
# Build the PACE sandbox image with rootless Podman on an embers CPU node
# and save it to project storage, so session jobs can `podman load` it on
# every node. Then smoke-test it: start a container, publish its port, and
# replay a few synthetic traces through it.
#SBATCH --job-name=asi_build_image
#SBATCH --qos=embers
#SBATCH --partition=cpu-small
#SBATCH --nodes=1
#SBATCH --ntasks=1
#SBATCH --cpus-per-task=8
#SBATCH --mem=16G
#SBATCH --time=00:45:00
set -eu
STORE=$HOME/${ASI_PACE_STORAGE:-ps-simpliearn-0}
ASI=$STORE/asi
cd "$ASI"
. scripts/pace/podman_env.sh
mkdir -p "$STORE/asi_images"
COMMIT=$(cut -d' ' -f1 GIT_SHA)
podman build --build-arg ASI_COMMIT="$COMMIT" -t localhost/asi-sandbox:pace -f images/sandbox/Containerfile.pace .
# Write to a temporary name and rename: a session on another node may be
# reading the old tar (`podman load`), and rename leaves its open file intact.
TMP="$STORE/asi_images/.asi-sandbox-pace.tar.$SLURM_JOB_ID"
podman save -o "$TMP" localhost/asi-sandbox:pace
mv -f "$TMP" "$STORE/asi_images/asi-sandbox-pace.tar"
echo "$COMMIT" > "$STORE/asi_images/asi-sandbox-pace.commit"
ls -la "$STORE/asi_images/"
IP=$(hostname -I | awk '{print $1}')
podman run -d --name asi-smoke -p "$IP::7000" localhost/asi-sandbox:pace --id smoke
HP=$(podman port asi-smoke 7000/tcp | head -1)
echo "published at $HP"
sleep 2
bin/linux_amd64/asi-tracegen -n 40 -seed 5 -out /tmp/asi-smoke-$SLURM_JOB_ID.jsonl > /dev/null
bin/linux_amd64/asi-replay --executor "sandboxd=tcp://$HP" --traces /tmp/asi-smoke-$SLURM_JOB_ID.jsonl \
  --concurrency 4 --runs "" | tail -25
podman rm -f asi-smoke
echo BUILD_IMAGE_DONE
