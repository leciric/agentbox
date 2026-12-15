#!/usr/bin/env bash
# Writes releases.json, the list of releases that installations read to find
# updates (internal/update's DefaultReleasesURL) and the install scripts read
# to find the latest release (internal/installsh), to the Cloudflare R2 bucket
# behind https://downloads.useagentbox.dev:
#
#   releases.json   the newest stable release and the newest nightly, newest
#                   first, in the shape of GitHub's release list, with
#                   html_url its GitHub page and each asset's
#                   browser_download_url its GitHub download
#
#   index.html      the downloads page useagentbox.dev/downloads serves
#                   (scripts/r2-page.py), made from the same list: the newest
#                   stable and nightly with a link per platform, then any older
#                   releases in it
#
# Only the list and its page are on R2. Every file downloads from the release
# on GitHub (https://github.com/leciric/agentbox/releases/download/<tag>/<file>): the
# repository is public. The list stays on our own domain because GitHub's API
# allows an address 60 unauthenticated requests an hour, and because every
# installation already out there reads it here.
#
# The release workflow runs it after publishing a release, and the nightly
# workflow after publishing a nightly. Run it by hand for a release that
# missed it (a rerun is harmless):
#
#   scripts/r2-releases-json.sh v0.11.0
#
# It needs gh with read access to the repository, the AWS CLI, jq, python3, and an R2
# API token's S3 credentials: R2_ACCESS_KEY_ID, R2_SECRET_ACCESS_KEY and
# CLOUDFLARE_ACCOUNT_ID. Writing an older release than the one listed (by
# published_at) leaves the newer one.
set -euo pipefail

tag=${1:?usage: $0 <tag>}
repo=${GITHUB_REPOSITORY:-leciric/agentbox}
bucket=${R2_BUCKET:-agentbox-releases}
nightly='^v[0-9]+\.[0-9]+\.[0-9]+-nightly\.[0-9]{8}\.[0-9]+$'

: "${R2_ACCESS_KEY_ID:?R2_ACCESS_KEY_ID is not set}"
: "${R2_SECRET_ACCESS_KEY:?R2_SECRET_ACCESS_KEY is not set}"
: "${CLOUDFLARE_ACCOUNT_ID:?CLOUDFLARE_ACCOUNT_ID is not set}"
export AWS_ACCESS_KEY_ID=$R2_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY=$R2_SECRET_ACCESS_KEY
export AWS_DEFAULT_REGION=auto AWS_ENDPOINT_URL=https://$CLOUDFLARE_ACCOUNT_ID.r2.cloudflarestorage.com
# R2 rejects the checksums newer AWS CLIs send by default.
export AWS_REQUEST_CHECKSUM_CALCULATION=when_required AWS_RESPONSE_CHECKSUM_VALIDATION=when_required

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "==> Reading $tag from $repo"
gh release view "$tag" -R "$repo" --json tagName,name,isDraft,isPrerelease,publishedAt,url,assets >"$tmp/release.json"
if [ "$(jq -r .isDraft "$tmp/release.json")" = true ]; then
  echo "$tag is still a draft: publish it on GitHub first" >&2
  exit 1
fi

# The entry: the fields internal/update, the install scripts and the site read,
# under GitHub's names, every download GitHub's.
jq --arg base "https://github.com/$repo/releases/download/$tag/" '{
  tag_name: .tagName,
  name: .name,
  html_url: .url,
  draft: false,
  prerelease: .isPrerelease,
  published_at: .publishedAt,
  assets: [.assets[] | {name, size, browser_download_url: ($base + (.name | @uri))}]
}' "$tmp/release.json" >"$tmp/entry.json"

echo "==> Rewriting releases.json and index.html"
if ! aws s3 cp "s3://$bucket/releases.json" "$tmp/old.json" --only-show-errors 2>/dev/null; then
  echo '[]' >"$tmp/old.json"
fi
# The release kept from the old list is pointed at GitHub too: one written
# when files were still copied to R2 points at the bucket.
jq --slurpfile entry "$tmp/entry.json" --arg nightly "$nightly" --arg gh "https://github.com/$repo/releases" '
  [.[] | select(.tag_name != $entry[0].tag_name)] + $entry |
  group_by(.tag_name | test($nightly)) | map(max_by(.published_at)) |
  sort_by(.published_at) | reverse |
  map(.tag_name as $t | .html_url = "\($gh)/tag/\($t)" |
    .assets |= map(.browser_download_url = "\($gh)/download/\($t)/\(.name | @uri)"))
' "$tmp/old.json" >"$tmp/new.json"
# The page comes from the new list, and is made before either is uploaded, so
# that a failure here leaves the old list and the old page.
python3 -I "$(dirname "$0")/r2-page.py" "$tmp/new.json" >"$tmp/index.html"
aws s3 cp "$tmp/new.json" "s3://$bucket/releases.json" \
  --content-type application/json --cache-control 'max-age=60' --only-show-errors
aws s3 cp "$tmp/index.html" "s3://$bucket/index.html" \
  --content-type 'text/html; charset=utf-8' --cache-control 'max-age=60' --only-show-errors

echo "Listed $tag at https://downloads.useagentbox.dev/releases.json"
