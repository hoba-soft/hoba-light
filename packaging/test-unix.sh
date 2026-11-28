#!/usr/bin/env bash
# Run only in disposable CI runners/containers: installs into system locations.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/check-combined.sh"
version="$1"
previous="$2"
current="$3"
system="$4"
arch="$5"
base="hobalight_${version}_${system}_${arch}"
old="hobalight_0.0.0_${system}_${arch}"
test_home="$(mktemp -d)"
trap 'rm -rf "$test_home"' EXIT
check_version() {
  "$1" --version | grep -F "$(basename "$1") $2-"
}
if [[ "$system" == linux ]]; then
  sudo dpkg -i "$previous/$old.deb"
  check_version /usr/bin/hobalight-agent 0.0.0
  HOME="$test_home" /usr/bin/hobalight-agent info
  cp "$test_home/.hobalight/hobalight.conf" "$test_home/config.before"
  echo 'keep user data' > "$test_home/.hobalight/preserve"
  sudo dpkg -i "$current/$base.deb"
  check_version /usr/bin/hobalight-storage "$version"
  check_combined_backup /usr/bin/hobalight
  test -x /usr/bin/hobalight-plugin-fs
  cmp "$test_home/config.before" "$test_home/.hobalight/hobalight.conf"
  sudo dpkg -r hoba-light
  test ! -e /usr/bin/hobalight-agent
  test ! -e /usr/bin/hobalight-storage
  test ! -e /usr/bin/hobalight-plugin-fs
  cmp "$test_home/config.before" "$test_home/.hobalight/hobalight.conf"
  test -f "$test_home/.hobalight/preserve"
  # Native arm64 and amd64 Fedora images exercise RPM transactions too.
  docker run --rm -v "$(pwd):/packages:ro" -e RELEASE_VERSION="$version" -e TARGET_ARCH="$arch" fedora:43 bash /packages/packaging/test-rpm.sh
else
  sudo installer -pkg "$previous/$old.pkg" -target /
  check_version /usr/local/bin/hobalight-agent 0.0.0
  HOME="$test_home" /usr/local/bin/hobalight-agent info
  cp "$test_home/.hobalight/hobalight.conf" "$test_home/config.before"
  echo 'keep user data' > "$test_home/.hobalight/preserve"
  sudo installer -pkg "$current/$base.pkg" -target /
  check_version /usr/local/bin/hobalight-storage "$version"
  check_combined_backup /usr/local/bin/hobalight
  test -x /usr/local/bin/hobalight-plugin-fs
  cmp "$test_home/config.before" "$test_home/.hobalight/hobalight.conf"
  test -f "$test_home/.hobalight/preserve"
  # macOS receipts do not offer file removal; remove only package-owned paths.
  sudo rm /usr/local/bin/hobalight /usr/local/bin/hobalight-storage /usr/local/bin/hobalight-agent /usr/local/bin/hobalight-plugin-fs
  sudo rm -rf /usr/local/share/doc/hobalight
  sudo pkgutil --forget com.hoba-soft.hobalight
  cmp "$test_home/config.before" "$test_home/.hobalight/hobalight.conf"
  test -f "$test_home/.hobalight/preserve"
fi
