#!/usr/bin/env bash
# Enforces top-level repository layout so ad-hoc files do not accumulate at root.
set -euo pipefail

allowed_dirs="^.github$|^charts$|^cmd$|^docs$|^eval$|^hack$|^integrations$|^internal$|^scripts$|^test$"
allowed_files="^\.dockerignore$|^\.gitignore$|^\.golangci\.yml$|^AGENTS\.md$|^CLAUDE\.md$|^CONTRIBUTING\.md$|^Dockerfile$|^GLOSSARY\.md$|^LICENSE$|^Makefile$|^README\.md$|^docker-compose\.yml$|^go\.mod$|^go\.sum$"

bad=0
while IFS= read -r path; do
  [ -z "$path" ] && continue
  top="${path%%/*}"
  if [[ "$path" == */* ]]; then
    if ! [[ "$top" =~ $allowed_dirs ]]; then
      echo "verify-layout: disallowed top-level dir: $top ($path)" >&2
      bad=1
    fi
  else
    if ! [[ "$top" =~ $allowed_files ]]; then
      echo "verify-layout: disallowed top-level file: $top" >&2
      bad=1
    fi
  fi
done < <(git ls-files)

if [ "$bad" -ne 0 ]; then
  exit 1
fi
echo "verify-layout: ok"
