#!/usr/bin/env bash
set -euo pipefail

# Keep the existing race coverage and serialize packages with short I/O or
# process deadlines. Each package runs in only one of the two suites.
race=(
  internal/backend/codex internal/backend/caelis internal/machines
  internal/sshtransport internal/tasks internal/taskterminal internal/weixin
  internal/secretstore internal/app internal/chatlog internal/plugins
  internal/managedupdate internal/headless internal/websurface internal/localproxy
)
all=$(go list ./...)
module=$(go list -m)
portable=()
while IFS= read -r pkg; do
  skip=false
  for target in "${race[@]}"; do
    if [[ "$pkg" == "$module/$target" ]]; then skip=true; break; fi
  done
  if [[ "$skip" == false ]]; then portable+=("$pkg"); fi
done <<< "$all"
go test -p 2 "${portable[@]}"
go test -p 1 -race -count=1 "${race[@]/#/.\/}"
go test -tags webfixture ./cmd/web-fixture
