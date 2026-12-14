#!/usr/bin/env bash
# Deletes the kind cluster "asi" (and nothing else).
set -euo pipefail
kind delete cluster --name "${CLUSTER:-asi}"
