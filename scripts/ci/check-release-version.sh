#!/usr/bin/env bash
# Fails unless the v-prefixed tag matches every shipped version file.
set -euo pipefail

tag="${1:-}"
if [[ -z "$tag" ]]; then
  echo "usage: check-release-version.sh <tag>" >&2
  exit 1
fi
if [[ "$tag" != v* ]]; then
  echo "check-release-version: tag must start with v: $tag" >&2
  exit 1
fi
want="${tag#v}"

failed=0

check() {
  local file=$1 field=$2 found=$3
  local label=$file
  [[ -n "$field" ]] && label="$file ($field)"
  if [[ -z "$found" ]]; then
    echo "check-release-version: $label: version not found, want '$want'" >&2
    failed=1
  elif [[ "$found" != "$want" ]]; then
    echo "check-release-version: $label: found '$found', want '$want'" >&2
    failed=1
  fi
}

yaml_value() {
  [[ -f "$1" ]] || return 0
  awk -v key="$2" '
    index($0, key ":") == 1 {
      sub("^" key ":[[:space:]]*", "")
      sub(/[[:space:]]+$/, "")
      gsub(/["\047]/, "")
      print
      exit
    }
  ' "$1"
}

pyproject_version() {
  [[ -f "$1" ]] || return 0
  awk '
    /^version[[:space:]]*=/ {
      sub(/^version[[:space:]]*=[[:space:]]*"/, "")
      sub(/".*/, "")
      print
      exit
    }
  ' "$1"
}

lock_version() {
  [[ -f "$1" ]] || return 0
  awk -v pkg="$2" '
    $0 == "name = \"" pkg "\"" { found = 1; next }
    found && /^version = / {
      sub(/^version = "/, "")
      sub(/".*/, "")
      print
      exit
    }
  ' "$1"
}

json_version() {
  [[ -f "$1" ]] || return 0
  awk '
    /^[[:space:]]*"version"[[:space:]]*:/ {
      sub(/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"/, "")
      sub(/".*/, "")
      print
      exit
    }
  ' "$1"
}

chart=charts/yui-memory/Chart.yaml
check "$chart" version "$(yaml_value "$chart" version)"
check "$chart" appVersion "$(yaml_value "$chart" appVersion)"
check integrations/hermes/yui_memory/plugin.yaml "" "$(yaml_value integrations/hermes/yui_memory/plugin.yaml version)"
check integrations/hermes/pyproject.toml "" "$(pyproject_version integrations/hermes/pyproject.toml)"
check integrations/hermes/uv.lock "yui-memory-hermes" "$(lock_version integrations/hermes/uv.lock yui-memory-hermes)"
check integrations/openclaw/package.json "" "$(json_version integrations/openclaw/package.json)"
check integrations/openclaw/openclaw.plugin.json "" "$(json_version integrations/openclaw/openclaw.plugin.json)"

if [[ "$failed" != 0 ]]; then
  exit 1
fi
echo "check-release-version: ok ($tag)"
