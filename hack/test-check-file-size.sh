#!/usr/bin/env bash
# Self-tests for hack/check-file-size.sh using isolated throwaway git repos.
set -euo pipefail

script_dir=$(cd "$(dirname "$0")" && pwd)
check="$script_dir/check-file-size.sh"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

passed=0

make_lines() {
  local path=$1 count=$2
  mkdir -p "$(dirname "$path")"
  awk -v n="$count" 'BEGIN { for (i = 1; i <= n; i++) print "// line " i }' > "$path"
}

run_case() {
  local name=$1 want_code=$2 want_pattern=$3 repo=$4
  shift 4
  local got_code=0 out
  out=$(cd "$repo" && "$@" "$check" 2>&1) || got_code=$?
  if [[ "$got_code" != "$want_code" ]]; then
    echo "FAIL $name: exit $got_code, want $want_code" >&2
    echo "$out" >&2
    exit 1
  fi
  if [[ -n "$want_pattern" ]] && ! printf '%s\n' "$out" | grep -Fq "$want_pattern"; then
    echo "FAIL $name: output did not contain '$want_pattern'" >&2
    echo "$out" >&2
    exit 1
  fi
  passed=$((passed + 1))
}

# Case 1: production file under limit + long test files (exempt) -> pass.
repo1="$tmp/case1"
mkdir -p "$repo1"
git -C "$repo1" init -q
make_lines "$repo1/internal/foo/foo.go" 10
make_lines "$repo1/internal/foo/foo_test.go" 40
make_lines "$repo1/integrations/hermes/tests/test_x.py" 40
make_lines "$repo1/integrations/openclaw/tests/helper.ts" 40
git -C "$repo1" add -A
run_case "under-limit-and-exempt-tests" 0 "check-file-size: ok" "$repo1" env MAX_LINES=15

# Case 2: Go production file over limit without allowlist -> fail.
repo2="$tmp/case2"
mkdir -p "$repo2"
git -C "$repo2" init -q
make_lines "$repo2/internal/foo/big.go" 16
git -C "$repo2" add -A
run_case "go-over-limit-fails" 1 "limit 15" "$repo2" env MAX_LINES=15

# Case 3: Python/TS production files over limit -> fail.
repo_poly="$tmp/case_poly"
mkdir -p "$repo_poly"
git -C "$repo_poly" init -q
make_lines "$repo_poly/integrations/openclaw/src/big.ts" 16
git -C "$repo_poly" add -A
run_case "ts-over-limit-fails" 1 "limit 15" "$repo_poly" env MAX_LINES=15

# Case 4: grandfathered file at exact allowlist cap -> pass.
repo3="$tmp/case3"
mkdir -p "$repo3/hack"
git -C "$repo3" init -q
make_lines "$repo3/internal/foo/legacy.go" 25
printf 'internal/foo/legacy.go 25\n' > "$repo3/hack/file-size-allowlist.txt"
git -C "$repo3" add -A
run_case "allowlisted-at-cap-passes" 0 "check-file-size: ok" "$repo3" env MAX_LINES=15

# Case 5: grandfathered file grows past its allowlist cap -> fail (ratchet).
make_lines "$repo3/internal/foo/legacy.go" 26
git -C "$repo3" add -A
run_case "allowlisted-growth-fails" 1 "grandfathered file grew" "$repo3" env MAX_LINES=15

# Case 6: grandfathered file shrinks while still > MAX_LINES -> fail so cap tightens.
make_lines "$repo3/internal/foo/legacy.go" 20
git -C "$repo3" add -A
run_case "allowlisted-shrink-ratchets" 1 "lower allowlist cap to 20" "$repo3" env MAX_LINES=15

# Case 7: stale allowlist entry already under MAX_LINES -> fail so allowlist shrinks.
make_lines "$repo3/internal/foo/legacy.go" 12
git -C "$repo3" add -A
run_case "stale-allowlist-fails" 1 "stale allowlist entry" "$repo3" env MAX_LINES=15

# Case 8: deleted allowlisted file -> fail as stale.
git -C "$repo3" rm -fq internal/foo/legacy.go
run_case "deleted-allowlist-fails" 1 "stale allowlist entry" "$repo3" env MAX_LINES=15

# Case 9: malformed allowlist line -> fail.
printf 'internal/foo/legacy.go notanumber\n' > "$repo3/hack/file-size-allowlist.txt"
run_case "malformed-allowlist-fails" 1 "invalid allowlist entry" "$repo3" env MAX_LINES=15

# Case 10: duplicate allowlist entry -> fail.
printf 'internal/foo/legacy.go 20\ninternal/foo/legacy.go 25\n' > "$repo3/hack/file-size-allowlist.txt"
run_case "duplicate-allowlist-fails" 1 "duplicate allowlist entry" "$repo3" env MAX_LINES=15

echo "test-check-file-size: ok ($passed/$passed)"
