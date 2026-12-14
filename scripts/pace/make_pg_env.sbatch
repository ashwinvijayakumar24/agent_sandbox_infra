#!/bin/bash
# One-time setup: a conda environment with PostgreSQL 16 in project storage,
# for the control plane's database on PACE (rootless Podman there maps a
# single UID, which the postgres image cannot use). Ends by starting and
# stopping a throwaway server to prove the binaries work.
#SBATCH --job-name=asi_make_pg_env
#SBATCH --qos=embers
#SBATCH --partition=cpu-small
#SBATCH --nodes=1
#SBATCH --ntasks=1
#SBATCH --cpus-per-task=4
#SBATCH --mem=8G
#SBATCH --time=00:45:00
set -eu
STORE=$HOME/${ASI_PACE_STORAGE:-ps-simpliearn-0}
ENV=$STORE/envs/asi_pg
module load mamba/1.4.9
if [ ! -x "$ENV/bin/pg_ctl" ]; then
  mamba create -y -q -p "$ENV" -c conda-forge postgresql=16
fi
D=/tmp/asi-pgtest-$SLURM_JOB_ID
"$ENV/bin/initdb" -D "$D" -U asi --auth=trust > /dev/null
"$ENV/bin/pg_ctl" -D "$D" -o "-p 15499 -k /tmp -c listen_addresses=127.0.0.1" -l "$D.log" -w start
"$ENV/bin/psql" -h 127.0.0.1 -p 15499 -U asi -d postgres -tAc "select version()"
"$ENV/bin/pg_ctl" -D "$D" -m fast stop
rm -rf "$D" "$D.log"
echo PG_ENV_OK
