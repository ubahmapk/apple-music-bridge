#!/usr/bin/env bash
# Signs the zip of a draft release on your own Mac and attaches the signature.
#
#   scripts/sign-release.sh v0.2.0
#
# Run it from a checkout of that tag. The release key stays in 1Password: the
# 1Password CLI hands it to release-sign for one command and asks for Touch ID.
# Needs: gh (logged in), op (1Password CLI), go, git, shasum.
set -euo pipefail

tag="${1:-}"
if [[ ! "$tag" =~ ^v([0-9]+\.[0-9]+\.[0-9]+)$ ]]; then
  echo "usage: $0 vMAJOR.MINOR.PATCH (a plain tag; suffixed tags are never signed)" >&2
  exit 2
fi
version="${BASH_REMATCH[1]}"

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

# The release-sign built here must come from the tagged source, so that its
# built-in public key is the one in the release.
head_tag="$(git describe --tags --exact-match 2>/dev/null || true)"
if [[ "$head_tag" != "$tag" ]]; then
  echo "check out $tag first (this checkout is at: ${head_tag:-no tag})" >&2
  exit 1
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
zip="Apple-Music-Bridge-${version}-arm64.zip"

# The workflow keeps the build as an artifact of the run for this tag.
run_id="$(gh run list --workflow release.yml --branch "$tag" --status success --limit 1 --json databaseId --jq '.[0].databaseId')"
if [[ -z "$run_id" || "$run_id" == "null" ]]; then
  echo "no successful Release run found for $tag" >&2
  exit 1
fi
gh run download "$run_id" --name apple-music-bridge-arm64 --dir "$work"

(cd "$work" && shasum -a 256 -c "$zip.sha256")

go build -o "$work/release-sign" ./cmd/release-sign

# Stop if the bridge in this tag does not trust the key: nobody could install
# the update.
op run --env-file=scripts/sign.env -- "$work/release-sign" check-key
op run --env-file=scripts/sign.env -- "$work/release-sign" sign "$work/$zip" "$version"
test -s "$work/$zip.sig"

# The zip in the draft release must be the one that was signed.
gh release download "$tag" --pattern "$zip" --dir "$work/draft" --clobber 2>/dev/null \
  || echo "note: could not read the draft's zip to compare; compare it by hand" >&2
if [[ -f "$work/draft/$zip" ]] && ! cmp -s "$work/draft/$zip" "$work/$zip"; then
  echo "the zip in the draft differs from the CI artifact; not uploading" >&2
  exit 1
fi

gh release upload "$tag" "$work/$zip.sig"
echo "Attached $zip.sig to the draft $tag. Read the draft, then publish it."
