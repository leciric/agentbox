#!/usr/bin/env bash
# Adds to the image `agentbox image build-for-publishing` wrote into <dir> a
# delta from the image published before it (internal/image/delta.go): the
# newest image release of another version, which scripts/github-images.sh
# keeps for this. A machine that still has that image downloads the delta
# instead of the whole image.
#
#   scripts/github-image-delta.sh <agentbox> <dir>
#
# The Published image workflow runs it before uploading. No previous release,
# or one without this architecture's zstd image, means no delta, which is not
# an error: machines download the whole image, as before.
#
# It needs gh (GH_TOKEN, contents: read) and python3.
set -euo pipefail

[ $# -eq 2 ] || { echo "usage: $0 <agentbox> <dir>" >&2; exit 2; }
agentbox=$1 dir=$2

field() { python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$1" "$2"; }

manifest=$(ls "$dir"/image-*.json)
version=$(field "$manifest" version)
arch=$(field "$manifest" arch)

# Newest first; the release being replaced, of this same version, doesn't count.
prev=$(gh release list --limit 200 --json tagName,createdAt \
  --jq 'sort_by(.createdAt) | reverse | .[].tagName' | grep '^image-' | grep -vxF "image-$version" | head -1 || true)
if [ -z "$prev" ]; then
  echo "No image release of another version: no delta"
  exit 0
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
echo "==> Downloading $prev ($arch) to make the delta from"
if ! gh release download "$prev" -D "$tmp" -p SHA256SUMS -p "image-$arch.json" -p "agentbox-base-$arch.tar.zst.*"; then
  echo "$prev has no zstd image for $arch: no delta"
  exit 0
fi
(cd "$tmp" && sha256sum --quiet --ignore-missing -c SHA256SUMS)
"$agentbox" image make-delta "$dir" "$tmp"
