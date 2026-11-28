# Sourced by the native installer checks.
check_combined_backup() (
  executable="$1"
  check_root="$(mktemp -d)"
  trap 'rm -rf "$check_root"' EXIT
  mkdir "$check_root/source"
  printf 'installed Hoba Light backup smoke test\n' > "$check_root/source/example.txt"
  printf 'storage: repository\n' > "$check_root/agent.yaml"
  "$executable" --config "$check_root/agent.yaml" backup "$check_root/source"
  sessions=("$check_root"/repository/objects/*/*S)
  test "${#sessions[@]}" -eq 1
  test -f "${sessions[0]}"
  "$executable" --config "$check_root/agent.yaml" restore-to "${sessions[0]##*/}" . "$check_root/restored"
  original_bytes="$(od -An -v -tx1 "$check_root/source/example.txt")"
  restored_bytes="$(od -An -v -tx1 "$check_root/restored/example.txt")"
  test "$original_bytes" = "$restored_bytes"
)
