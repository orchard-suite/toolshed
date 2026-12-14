#!/usr/bin/env bash
# No source file grows past 600 lines.
set -euo pipefail
status=0
while IFS= read -r file; do
  lines=$(wc -l < "$file")
  if [ "$lines" -gt 600 ]; then
    echo "$file has $lines lines; the limit is 600" >&2
    status=1
  fi
done < <(git ls-files --cached --others --exclude-standard -- '*.go' '*.sql' '*.sh')
exit $status
