#!/bin/sh
# Read-only CI gate. Build/test only. Does not tag, upload, sign or deploy.
# Run in an isolated clean checkout with approved toolchain and no signer keys.
set -eu
usage() { echo 'Usage: release-v2-ci.sh <reviewed-40hex-commit> <2.X.Y> <new-output-dir-outside-repo>' >&2; exit 2; }
[ "$#" -eq 3 ] || usage
commit=$1; version=$2; out=$3
printf '%s\n' "$commit" | grep -Eq '^[0-9a-f]{40}$' || usage
printf '%s\n' "$version" | grep -Eq '^2\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$' || usage
[ "$(git rev-parse HEAD)" = "$commit" ] || { echo 'HEAD differs from approved source' >&2; exit 1; }
[ -z "$(git status --porcelain --untracked-files=normal)" ] || { echo 'Source tree is not clean' >&2; exit 1; }
repo=$(git rev-parse --show-toplevel); cd "$repo"
case "$out" in /*) ;; *) usage;; esac
out_parent=$(cd "$(dirname "$out")" && pwd -P); repo_real=$(pwd -P)
case "$out_parent/" in "$repo_real/"*) usage;; esac
umask 077; mkdir "$out"; out=$(cd "$out" && pwd -P)
test "$(go env GOVERSION)" = go1.26.2
test "$(node -p 'process.versions.node.split(".")[0]')" = 24
export GOTOOLCHAIN=local
stamp=$(git show -s --format=%ct "$commit")
date_utc=$(date -u -d "@$stamp" '+%Y-%m-%dT%H:%M:%SZ')
# Generate in detached clean source, not in the worktree: locale generation
# rewrites tracked files and Go embeds ALL of web/static and web/templates.
: "${DRIVECLOUD_LEGACY_VENDOR_CACHE:?pre-stage verified vendor archives in a private absolute external directory}"
: "${DRIVECLOUD_LEGACY_INVENTORY_SHA256:?set independent complete legacy inventory digest}"
stage=$(mktemp -d "$out_parent/.drivecloud-v2-build.XXXXXXXXXX")
clean_stage() {
    case "$stage" in "$out_parent"/.drivecloud-v2-build.??????????) ;; *) return 1;; esac
    [ -d "$stage" ] && [ ! -L "$stage" ] && [ "$(cd "$stage" && pwd -P)" = "$stage" ] || return 1
    rm -rf -- "$stage"
}
trap 'clean_stage' EXIT
trap 'exit 1' HUP INT TERM
mkdir "$stage/src" "$stage/front"
git -c core.autocrlf=false -c core.eol=lf archive --format=tar -o "$stage/inputs.tar" "$commit"
tar -xf "$stage/inputs.tar" -C "$stage/src"
tar -xf "$stage/inputs.tar" -C "$stage/front" web web-next scripts/legacy-assets-v2
(cd "$stage/front/web" && npm ci --offline --ignore-scripts --include=optional --no-fund --no-audit && node build.js --release-offline "$DRIVECLOUD_LEGACY_VENDOR_CACHE")
cp -R "$stage/front/web/static/." "$stage/src/web/static/"
(cd "$stage/front/web-next" && npm ci --offline --ignore-scripts --include=optional --no-fund --no-audit && node tests/prepare-office-release.mjs && node tests/admin-updater-recovery.mjs && npm run build)
mkdir -p "$stage/src/web-next/dist"
# The committed checkout must not carry stale SPA distribution files.
if [ -n "$(git ls-tree -r --name-only "$commit" -- web-next/dist)" ]; then
    echo 'web-next/dist must not contain tracked prebuilt files' >&2; exit 1
fi
cp -R "$stage/front/web-next/dist/." "$stage/src/web-next/dist/"
cd "$stage/src"
python3 scripts/release-verify-legacy.py
go test -mod=readonly ./... -count=1
go vet -mod=readonly ./...
test -z "$(git -C "$repo_real" status --porcelain --untracked-files=normal)"
# Build the host package from the very same reviewed source. Its non-loadable
# ELF section is included in the ONLY signed product artifact, before hashing.
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOARM64=v8.0 go build -mod=readonly -trimpath -buildvcs=false -ldflags "-s -w" -o "$stage/stock-supervisor" ./cmd/drivecloud-update-supervisor
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOARM64=v8.0 go build -mod=readonly -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$version -X main.commit=$commit -X main.date=$date_utc" -o "$stage/product-elf" .
go run -mod=readonly ./cmd/drivecloud-hostpack pack "$stage/product-elf" "$stage/stock-supervisor" packaging/updater "$version" "$commit" "$out/drivecloud-v2-linux-arm64"
chmod 0755 "$out/drivecloud-v2-linux-arm64"
(cd "$out" && sha256sum drivecloud-v2-linux-arm64 > SHA256SUMS && wc -c drivecloud-v2-linux-arm64 > SIZE)
printf 'Build complete. Before signing: native ARM64 run (-version), test the deployed UI, data and the real updater on an isolated Docker host. No release has been published.\n'
