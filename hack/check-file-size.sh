#!/usr/bin/env bash
# Enforces a hard line cap on tracked production source files with a self-tightening ratchet allowlist.
# Portable across POSIX awk + bash 3.2+ (Linux and macOS).
set -euo pipefail

MAX_LINES="${MAX_LINES:-450}"
ALLOWLIST="${ALLOWLIST:-hack/file-size-allowlist.txt}"

is_checked_prod_file() {
  local p=$1
  case "$p" in
    *_test.go|test/*|*/test/*|*/tests/*|*/test_*.py|test_*.py|*/conftest.py|conftest.py|*.test.ts|*.d.ts|*/vitest.config.ts|vitest.config.ts)
      return 1
      ;;
    cmd/*.go|internal/*.go|eval/*.py|integrations/*.py|integrations/*.ts)
      return 0
      ;;
    *)
      return 1
      ;;
  esac
}

if ! [[ "$MAX_LINES" =~ ^[0-9]+$ ]] || (( MAX_LINES < 1 )); then
  echo "check-file-size: invalid MAX_LINES=$MAX_LINES" >&2
  exit 1
fi

tmp_counts=$(mktemp)
trap 'rm -f "$tmp_counts"' EXIT

while IFS= read -r path; do
  [[ -z "$path" ]] && continue
  if ! is_checked_prod_file "$path"; then
    continue
  fi
  if [[ ! -f "$path" ]]; then
    continue
  fi
  lines=$(awk 'END { print NR + 0 }' "$path")
  printf '%s\t%s\n' "$path" "$lines" >> "$tmp_counts"
done < <(git ls-files)

awk -v max_lines="$MAX_LINES" -v allow_file="$ALLOWLIST" '
BEGIN {
  bad = 0
  checked = 0
  allow_count = 0
  if (allow_file != "") {
    line_no = 0
    while ((rc = (getline raw < allow_file)) > 0) {
      line_no++
      sub(/#.*/, "", raw)
      gsub(/^[[:space:]]+|[[:space:]]+$/, "", raw)
      if (raw == "") continue
      n = split(raw, parts, /[[:space:]]+/)
      if (n != 2 || parts[2] !~ /^[0-9]+$/) {
        printf("check-file-size: invalid allowlist entry at %s:%d: %s\n", allow_file, line_no, raw) > "/dev/stderr"
        exit 1
      }
      rel = parts[1]
      cap = parts[2] + 0
      if (rel in allow) {
        printf("check-file-size: duplicate allowlist entry %s at %s:%d\n", rel, allow_file, line_no) > "/dev/stderr"
        exit 1
      }
      allow[rel] = cap
      allow_count++
    }
    if (rc == 0) close(allow_file)
  }
}
{
  FS = "\t"
  split($0, f, "\t")
  path = f[1]
  lines = f[2] + 0
  checked++
  if (path in allow) {
    seen[path] = 1
    cap = allow[path]
    if (lines <= max_lines) {
      printf("check-file-size: stale allowlist entry %s (%d lines <= %d); remove it from %s\n", path, lines, max_lines, allow_file) > "/dev/stderr"
      bad = 1
    } else if (lines > cap) {
      printf("check-file-size: grandfathered file grew: %s has %d lines (allowlist cap %d)\n", path, lines, cap) > "/dev/stderr"
      bad = 1
    } else if (lines < cap) {
      printf("check-file-size: grandfathered file shrank: %s has %d lines (< allowlist cap %d); lower allowlist cap to %d\n", path, lines, cap, lines) > "/dev/stderr"
      bad = 1
    }
  } else if (lines > max_lines) {
    printf("check-file-size: %s has %d lines (limit %d); split by concern within the package\n", path, lines, max_lines) > "/dev/stderr"
    bad = 1
  }
}
END {
  for (rel in allow) {
    if (!(rel in seen)) {
      printf("check-file-size: stale allowlist entry %s (file missing or not a checked production file); remove it from %s\n", rel, allow_file) > "/dev/stderr"
      bad = 1
    }
  }
  if (bad != 0) exit 1
  printf("check-file-size: ok (checked %d files, %d allowlisted, max %d lines)\n", checked, allow_count, max_lines)
}
' "$tmp_counts"
