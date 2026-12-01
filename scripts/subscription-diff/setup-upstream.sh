#!/usr/bin/env bash
# Prepares the reference upstream backend used by scripts/subscription-diff:
#   scripts/subscription-diff/setup-upstream.sh <work-dir>
# It extracts the upstream backend at the pinned commit from a local clone
# (UPSTREAM_REPO overrides the legacy default checkout location), migrates its
# npm lockfile for Bun, installs locked dependencies and generates the Prisma client.
set -euo pipefail
WORK=${1:?work directory required}
REPO=${UPSTREAM_REPO:-$HOME/remnawave-backend}
COMMIT=010b365ab1fabea01192b5e6ade4e98e66ee1dbd
mkdir -p "$WORK"
cd "$WORK"
if [ ! -f upstream/bun.lock ]; then
    git -C "$REPO" cat-file -e "$COMMIT" 2>/dev/null || git -C "$REPO" fetch --quiet origin
    mkdir -p upstream
    git -C "$REPO" archive "$COMMIT" | tar -x -C upstream
    (cd upstream && bun pm migrate) >&2
fi
(
    cd upstream
    bun install --frozen-lockfile --ignore-scripts
    # Prisma spawns other generators with node shebangs. --bun supplies the shim.
    bun run --bun prisma generate --no-engine
) >&2
printf 'UPSTREAM_DIR=%s/upstream\n' "$PWD"
