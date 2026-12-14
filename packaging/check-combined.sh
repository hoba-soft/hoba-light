# shellcheck shell=bash
# Sourced by the native installer checks.
check_combined_backup() (
  executable="$1"
  check_root="$(mktemp -d)"
  trap 'rm -rf "$check_root"' EXIT
  mkdir "$check_root/source"
  printf 'installed Hoba Light backup smoke test\n' > "$check_root/source/example.txt"
  mkdir -p "$check_root/repository"
  printf 'directories: []\n' > "$check_root/repository/hobalight.conf"
  "$executable" --config "$check_root/repository/hobalight.conf" backup "$check_root/source"
  sessions=("$check_root"/repository/objects/*/*S)
  test "${#sessions[@]}" -eq 1
  test -f "${sessions[0]}"
  "$executable" --config "$check_root/repository/hobalight.conf" restore-to "${sessions[0]##*/}" . "$check_root/restored"
  original_bytes="$(od -An -v -tx1 "$check_root/source/example.txt")"
  restored_bytes="$(od -An -v -tx1 "$check_root/restored/example.txt")"
  test "$original_bytes" = "$restored_bytes"
)

check_single_binary() {
  test -x "$1/hl"
  for name in hobalight hobalight-agent hobalight-storage hobalight-plugin-fs; do
    test ! -e "$1/$name"
  done
}
