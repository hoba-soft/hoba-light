#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/check-combined.sh"
version="$RELEASE_VERSION"
arch="$TARGET_ARCH"
rpm -i "/packages/dist-previous/hobalight_0.0.0_linux_$arch.rpm"
hobalight-agent --version | grep -F 'hobalight-agent 0.0.0-'
export HOME="$(mktemp -d)"
hobalight-agent info
cp "$HOME/.hobalight/hobalight.conf" "$HOME/config.before"
echo 'keep user data' > "$HOME/.hobalight/preserve"
rpm -U "/packages/dist/hobalight_${version}_linux_$arch.rpm"
hobalight-storage --version | grep -F "hobalight-storage $version-"
check_combined_backup /usr/bin/hobalight
[[ "$(cat "$HOME/config.before")" == "$(cat "$HOME/.hobalight/hobalight.conf")" ]]
test -x /usr/bin/hobalight-plugin-fs
rpm -e hoba-light
test ! -e /usr/bin/hobalight-agent
test ! -e /usr/bin/hobalight-storage
test ! -e /usr/bin/hobalight-plugin-fs
[[ "$(cat "$HOME/config.before")" == "$(cat "$HOME/.hobalight/hobalight.conf")" ]]
test -f "$HOME/.hobalight/preserve"
