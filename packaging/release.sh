#!/usr/bin/env bash
set -euo pipefail
version="$RELEASE_VERSION"
tag="v$version"
draft=""
if draft=$(gh release view "$tag" --repo "$GITHUB_REPOSITORY" --json isDraft --jq '.isDraft'); then
  [[ "$draft" == "true" ]] || { echo "Release already published: $tag" >&2; exit 1; }
else
  draft=""
fi
notes=$(mktemp)
trap 'rm -f "$notes"' EXIT
git show "${RELEASE_COMMIT}:CHANGELOG.md" | awk -v version="$version" '
  /^##[[:space:]]/ {
    selected = ($2 == version)
    if (selected) matches++
    next
  }
  selected {
    if (!content && !NF) next
    if (NF) content = 1
    print
  }
  END { if (matches != 1 || !content) exit 1 }
' > "$notes" || { echo "Expected one non-empty CHANGELOG.md section for $version" >&2; exit 1; }
mkdir -p collected dist
gh run download "$GITHUB_RUN_ID" --repo "$GITHUB_REPOSITORY" --pattern 'hobalight-*' --dir collected
for platform in linux-amd64 linux-arm64 darwin-arm64 windows-amd64 windows-arm64; do
  system="${platform%-*}"
  arch="${platform##*-}"
  suffixes=(tar.gz)
  case "$system" in
    linux) suffixes+=(deb rpm) ;;
    darwin) suffixes+=(pkg) ;;
    windows) suffixes=(zip msi) ;;
  esac
  for suffix in "${suffixes[@]}"; do
    name="hobalight_${version}_${system}_${arch}.$suffix"
    cp "collected/hobalight-$platform/$name" "dist/$name"
  done
done
(cd dist && sha256sum hobalight_* > SHA256SUMS)
ref="refs/tags/$tag"
if git show-ref --verify --quiet "$ref"; then
  [[ "$(git rev-parse "$ref^{commit}")" == "$RELEASE_COMMIT" ]] || { echo "Conflicting tag: $tag" >&2; exit 1; }
else
  git tag "$tag" "$RELEASE_COMMIT"
  git push origin "$ref"
fi
if [[ "$draft" == "true" ]]; then
  gh release upload "$tag" dist/* --repo "$GITHUB_REPOSITORY" --clobber
else
  gh release create "$tag" dist/* --repo "$GITHUB_REPOSITORY" --verify-tag --target "$RELEASE_COMMIT" --title "Hoba Light $version" --draft
fi
gh release edit "$tag" --repo "$GITHUB_REPOSITORY" --notes-file "$notes" --draft=false
