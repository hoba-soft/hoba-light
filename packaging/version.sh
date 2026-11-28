#!/usr/bin/env bash
set -euo pipefail
major="${VERSION_MAJOR:-0}"
[[ "$major" =~ ^[0-9]+$ ]] || { echo "Invalid major version" >&2; exit 1; }
version="$major.0.0"
if [[ "$GITHUB_REF" == refs/heads/main && "$GITHUB_EVENT_NAME" != pull_request ]]; then
  count=$(git rev-list --first-parent --count "$GITHUB_SHA")
  version="$major.$count.0"
fi
printf 'version=%s\ncommit=%s\n' "$version" "$GITHUB_SHA" >> "$GITHUB_OUTPUT"
