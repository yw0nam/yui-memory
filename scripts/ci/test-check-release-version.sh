#!/usr/bin/env bash
# Self-tests for scripts/ci/check-release-version.sh using throwaway copies.
set -euo pipefail

script_dir=$(cd "$(dirname "$0")" && pwd)
check="$script_dir/check-release-version.sh"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

passed=0

write_repo() {
  local repo=$1 version=$2
  mkdir -p "$repo/charts/yui-memory" "$repo/integrations/hermes/yui_memory" "$repo/integrations/openclaw"
  cat > "$repo/charts/yui-memory/Chart.yaml" <<EOF
apiVersion: v2
name: yui-memory
version: $version
appVersion: "$version"
EOF
  cat > "$repo/integrations/hermes/yui_memory/plugin.yaml" <<EOF
name: yui_memory
version: $version
kind: exclusive
EOF
  cat > "$repo/integrations/hermes/pyproject.toml" <<EOF
[project]
name = "yui-memory-hermes"
version = "$version"
EOF
  cat > "$repo/integrations/hermes/uv.lock" <<EOF
version = 1

[[package]]
name = "yui-memory-hermes"
version = "$version"
source = { virtual = "." }
EOF
  cat > "$repo/integrations/openclaw/package.json" <<EOF
{
  "name": "yui-memory-openclaw-plugin",
  "version": "$version"
}
EOF
  cat > "$repo/integrations/openclaw/openclaw.plugin.json" <<EOF
{
  "id": "yui-memory",
  "version": "$version"
}
EOF
}

edit_file() {
  local path=$1 expr=$2
  sed "$expr" "$path" > "$path.tmp"
  mv "$path.tmp" "$path"
}

run_case() {
  local name=$1 want_code=$2 want_file=$3 want_value=$4 repo=$5 tag=$6
  local got_code=0 out
  out=$(cd "$repo" && "$check" "$tag" 2>&1) || got_code=$?
  if [[ "$got_code" != "$want_code" ]]; then
    echo "FAIL $name: exit $got_code, want $want_code" >&2
    echo "$out" >&2
    exit 1
  fi
  if [[ -n "$want_file" ]] && ! printf '%s\n' "$out" | grep -Fq "$want_file"; then
    echo "FAIL $name: output did not contain '$want_file'" >&2
    echo "$out" >&2
    exit 1
  fi
  if [[ -n "$want_value" ]] && ! printf '%s\n' "$out" | grep -Fq "$want_value"; then
    echo "FAIL $name: output did not contain '$want_value'" >&2
    echo "$out" >&2
    exit 1
  fi
  passed=$((passed + 1))
}

# Case 1: matching tag passes.
repo="$tmp/match"
write_repo "$repo" 0.1.0
run_case "matching-tag-passes" 0 "check-release-version: ok" "" "$repo" v0.1.0

# Case 2: prerelease tag must match the files in full.
repo="$tmp/prerelease"
write_repo "$repo" 0.2.0-rc.1
run_case "prerelease-tag-matches" 0 "check-release-version: ok" "" "$repo" v0.2.0-rc.1
edit_file "$repo/integrations/hermes/yui_memory/plugin.yaml" 's/^version: .*/version: 0.2.0/'
run_case "prerelease-mismatch-fails" 1 "integrations/hermes/yui_memory/plugin.yaml" "found '0.2.0'" "$repo" v0.2.0-rc.1

# Case 3: a tag without the leading v fails.
repo="$tmp/nov"
write_repo "$repo" 0.1.0
run_case "tag-without-v-fails" 1 "must start with v" "0.1.0" "$repo" 0.1.0

# Case 4: each checked file rejects a different version and names it and the found value.
check_file() {
  local name=$1 file=$2 expr=$3
  local repo="$tmp/$name"
  write_repo "$repo" 0.1.0
  edit_file "$repo/$file" "$expr"
  run_case "$name" 1 "$file" "found '9.9.9'" "$repo" v0.1.0
}

check_file "chart-version" charts/yui-memory/Chart.yaml 's/^version: .*/version: 9.9.9/'
check_file "chart-appversion" charts/yui-memory/Chart.yaml 's/^appVersion: .*/appVersion: "9.9.9"/'
check_file "hermes-plugin-yaml" integrations/hermes/yui_memory/plugin.yaml 's/^version: .*/version: 9.9.9/'
check_file "hermes-pyproject" integrations/hermes/pyproject.toml 's/^version = .*/version = "9.9.9"/'
check_file "hermes-uv-lock" integrations/hermes/uv.lock 's/^version = "0.1.0"/version = "9.9.9"/'
check_file "openclaw-package-json" integrations/openclaw/package.json 's/"version": "0.1.0"/"version": "9.9.9"/'
check_file "openclaw-plugin-json" integrations/openclaw/openclaw.plugin.json 's/"version": "0.1.0"/"version": "9.9.9"/'

# Case 5: a version that cannot be found is a mismatch.
repo="$tmp/missing"
write_repo "$repo" 0.1.0
edit_file "$repo/integrations/hermes/yui_memory/plugin.yaml" '/^version:/d'
run_case "missing-version-fails" 1 "integrations/hermes/yui_memory/plugin.yaml" "not found" "$repo" v0.1.0

repo="$tmp/missing-lock"
write_repo "$repo" 0.1.0
edit_file "$repo/integrations/hermes/uv.lock" 's/^name = "yui-memory-hermes"$/name = "other"/'
run_case "missing-lock-entry-fails" 1 "integrations/hermes/uv.lock" "not found" "$repo" v0.1.0

echo "test-check-release-version: ok ($passed/$passed)"
