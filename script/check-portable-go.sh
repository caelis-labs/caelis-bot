#!/usr/bin/env bash
set -euo pipefail

mode="${1:-all}"
case "$mode" in all|portable|race|race-light|race-heavy|list-partitions) ;; *) exit 2;; esac

# Keep the existing race coverage and serialize packages with short I/O or
# process deadlines. Each package runs in exactly one partition.
# race_heavy holds the longest-running race suites so CI can run them in
# parallel with shared-product without weakening -p 1 test isolation.
race_heavy=(
  internal/backend/codex
  internal/app
  internal/backend/caelis
)
race_light=(
  internal/machines
  internal/sshtransport
  internal/tasks
  internal/taskterminal
  internal/weixin
  internal/secretstore
  internal/chatlog
  internal/plugins
  internal/managedupdate
  internal/headless
  internal/websurface
  internal/localproxy
)
race=("${race_heavy[@]}" "${race_light[@]}")

list_portable() {
  local all module pkg target skip
  all=$(go list ./...)
  module=$(go list -m)
  while IFS= read -r pkg; do
    skip=false
    for target in "${race[@]}"; do
      if [[ "$pkg" == "$module/$target" ]]; then skip=true; break; fi
    done
    if [[ "$skip" == false ]]; then printf '%s\n' "$pkg"; fi
  done <<< "$all"
}

run_race_group() {
  local pkgs=("$@")
  # Precompile with full CPU parallelism so -p 1 serializes only test
  # execution, not single-core race compilation of stdlib and dependencies.
  go test -race -run='^$' "${pkgs[@]/#/.\/}"
  go test -p 1 -race -count=1 "${pkgs[@]/#/.\/}"
}

if [[ "$mode" == list-partitions ]]; then
  module=$(go list -m)
  while IFS= read -r pkg; do printf 'portable\t%s\n' "$pkg"; done < <(list_portable)
  for pkg in "${race_light[@]}"; do printf 'race-light\t%s/%s\n' "$module" "$pkg"; done
  for pkg in "${race_heavy[@]}"; do printf 'race-heavy\t%s/%s\n' "$module" "$pkg"; done
  exit 0
fi

if [[ "$mode" == all || "$mode" == portable ]]; then
  portable=()
  while IFS= read -r pkg; do
    portable+=("$pkg")
  done < <(list_portable)
  go test -p 4 "${portable[@]}"
  go test -tags webfixture ./cmd/web-fixture
fi

if [[ "$mode" == all || "$mode" == race ]]; then
  run_race_group "${race[@]}"
elif [[ "$mode" == race-light ]]; then
  run_race_group "${race_light[@]}"
elif [[ "$mode" == race-heavy ]]; then
  run_race_group "${race_heavy[@]}"
fi
