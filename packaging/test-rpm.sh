#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/check-combined.sh"
version="$RELEASE_VERSION"
arch="$TARGET_ARCH"
rpm -i "/packages/build/dist-previous/hobalight_0.0.0_linux_$arch.rpm"
hl --version | grep -F 'hl 0.0.0-'
HOME="$(mktemp -d)"
export HOME
hl info
cp "$HOME/.hobalight/hobalight.conf" "$HOME/config.before"
echo 'keep user data' > "$HOME/.hobalight/preserve"
rpm -U "/packages/build/dist/hobalight_${version}_linux_$arch.rpm"
hl --version | grep -F "hl $version-"
check_combined_backup /usr/bin/hl
[[ "$(cat "$HOME/config.before")" == "$(cat "$HOME/.hobalight/hobalight.conf")" ]]
check_single_binary /usr/bin
rpm -e hoba-light
test ! -e /usr/bin/hl
[[ "$(cat "$HOME/config.before")" == "$(cat "$HOME/.hobalight/hobalight.conf")" ]]
test -f "$HOME/.hobalight/preserve"
