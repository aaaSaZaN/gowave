set positional-arguments

default:
    @just --list

# Install locked frontend dependencies.
[working-directory('frontend')]
install:
    bun install --frozen-lockfile

# Build bin/gowave and frontend/dist.
build: build-backend build-frontend

[working-directory('backend')]
build-backend output=(justfile_directory() / 'bin/gowave'):
    CGO_ENABLED=0 go build -o "$1" ./cmd/server

[working-directory('frontend')]
build-frontend:
    bun run vite build

# Build the dashboard with the pinned, precompressed editor assets.
build-frontend-release:
    just editor-assets download
    just build-frontend
    just editor-assets compress

# Check formatting, lint, and types for both components.
check: check-backend check-frontend

[working-directory('backend')]
check-backend:
    #!/bin/sh
    set -e
    unformatted="$(gofmt -l .)"
    if [ -n "$unformatted" ]; then
        printf '%s\n' "$unformatted"
        exit 1
    fi
    go vet ./...

check-frontend: _lint-frontend typecheck
    bun scripts/check-branding.ts
    just --fmt --check

[working-directory('frontend')]
_lint-frontend:
    bun run biome check . --error-on-warnings
    bun run biome check --config-path=biome.json --vcs-enabled=false ../scripts --error-on-warnings
    bun ../scripts/check-svelte-ui.ts

[working-directory('frontend')]
typecheck:
    bun scripts/css-types.ts --check
    bun run svelte-check --tsgo --tsconfig tsconfig.json --fail-on-warnings
    bun ./node_modules/@typescript/native/bin/tsc --project tsconfig.node.json

# Run the backend, frontend, and installer tests.
test: test-backend test-frontend test-installer

[working-directory('backend')]
test-backend *args:
    go test -race -count=1 ./... "$@"

[working-directory('frontend')]
test-frontend:
    bun test ./src
    bun ../scripts/tests/response-rule-headers.ts

test-installer:
    bash -n install.sh
    bash scripts/tests/installer.sh

# Run the browser smoke suite with local Chromium.
[working-directory('frontend')]
test-browser:
    bun tests/run-browser.ts

# Run the API and Vite together, stopping both when either exits.
dev:
    #!/usr/bin/env bash
    set -em
    just dev-backend & backend=$!
    just dev-frontend & frontend=$!
    trap 'kill -- -"$backend" -"$frontend" 2>/dev/null || true; wait' EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    wait -n "$backend" "$frontend"

[working-directory('backend')]
dev-backend *args:
    go run ./cmd/server "$@"

[working-directory('frontend')]
dev-frontend *args:
    bun run vite "$@"

dev-mock *args:
    bun scripts/mock-db.ts --serve "$@"

[working-directory('frontend')]
preview *args:
    bun run vite preview --host 127.0.0.1 --port 3333 --strictPort "$@"

[working-directory('frontend')]
fix:
    bun run biome check --write .
    bun run biome check --config-path=biome.json --vcs-enabled=false --write ../scripts

[working-directory('frontend')]
css-types:
    bun scripts/css-types.ts

[working-directory('frontend')]
i18n-types:
    bun scripts/translation-resources.ts
    bun run biome format --write @types/resources.ts

# Download or compress editor assets, with an optional directory override.
[working-directory('frontend')]
editor-assets action directory='':
    bun scripts/editor-assets.ts "$@"

# Tag HEAD and push the next release or release candidate to origin.
bump part='patch':
    #!/usr/bin/env bash
    set -euo pipefail

    part=$1
    case $part in
        patch|minor|major|patch-rc|minor-rc|major-rc) ;;
        *)
            echo 'Usage: just bump [patch|minor|major|patch-rc|minor-rc|major-rc]' >&2
            exit 1
            ;;
    esac

    refs=$(git ls-remote --refs --tags --sort=-version:refname origin 'v*')
    number='(0|[1-9][0-9]*)'
    release_pattern="^refs/tags/v$number\.$number\.$number$"
    next_tag=
    while read -r _ ref; do
        if [[ $ref =~ $release_pattern ]]; then
            major=${BASH_REMATCH[1]}
            minor=${BASH_REMATCH[2]}
            patch=${BASH_REMATCH[3]}
            case ${part%-rc} in
                patch) next_tag="v$major.$minor.$((patch + 1))" ;;
                minor) next_tag="v$major.$((minor + 1)).0" ;;
                major) next_tag="v$((major + 1)).0.0" ;;
            esac
            break
        fi
    done <<<"$refs"

    if [[ -z $next_tag ]]; then
        echo 'No vMAJOR.MINOR.PATCH release tag found on origin.' >&2
        exit 1
    fi

    tag_pattern="^v$number\.$number\.$number(-rc\.$number)?$"
    latest_tag() {
        local tag
        while read -r tag; do
            if [[ $tag =~ $tag_pattern ]]; then
                # Sort a stable release after the candidates for the same version.
                printf '%s%s %s\n' "${tag%%-*}" "${BASH_REMATCH[4]:--stable}" "$tag"
            fi
        done | LC_ALL=C sort -k1,1Vr | sed -n '1s/^[^ ]* //p'
    }

    origin_latest=$(printf '%s\n' "$refs" | sed -n 's|^.*[[:blank:]]refs/tags/||p' | latest_tag)
    local_tags=$(git tag --list 'v*')
    newest=$(printf '%s\n' "$origin_latest" "$local_tags" | latest_tag)
    if [[ $newest != "$origin_latest" ]]; then
        printf 'Local tag %s is newer than %s on origin. Push it before bumping.\n' \
            "$newest" "$origin_latest" >&2
        exit 1
    fi

    if [[ $part == *-rc ]]; then
        candidate=1
        while read -r _ ref; do
            if [[ $ref =~ ^"refs/tags/$next_tag-rc."$number$ ]]; then
                candidate=$((BASH_REMATCH[1] + 1))
                break
            fi
        done <<<"$refs"
        next_tag="$next_tag-rc.$candidate"
    fi

    commit=$(git rev-parse --verify HEAD)
    if git show-ref --verify --quiet "refs/tags/$next_tag"; then
        if [[ $(git rev-parse --verify "refs/tags/$next_tag^{commit}") != "$commit" ]]; then
            echo "Local tag $next_tag already points to a different commit." >&2
            exit 1
        fi
    else
        git tag -a "$next_tag" -m "$next_tag" "$commit"
    fi
    git push --no-follow-tags origin "refs/tags/$next_tag"
