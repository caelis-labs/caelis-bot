#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/env.sh"
mode="${1:-all}"
case "$mode" in all|portable|portable-shared|frontend) ;; *) exit 2;; esac
if [[ "$mode" != frontend ]]; then
  go run ./cmd/contract-gen --check
  if [[ "$mode" == all ]]; then node script/check-public-tree.mjs; fi
  python3 script/test_go_cache.py
  python3 script/test_caelis_runtime.py
  python3 internal/botskills/test_extensions.py
  python3 script/test_linux_installer.py
  node script/check-caelis-protocol.mjs
fi
if [[ "$mode" == all || "${CI_CHECK_ART:-false}" == true ]]; then
  npm run smoke:assets
  whale=frontend/public/models/whale-girl-maid-v1.glb
  node art/whale-girl/check-acting.mjs "$whale" --jaw
  node art/whale-girl/check-outfit.mjs "$whale" --continuous
  node art/whale-girl/check-hands.mjs "$whale"
  node art/whale-girl/check-portrait.mjs "$whale"
fi
# Portable Go tests consume real bundled A2UI assets even on Go-only PRs.
if [[ "$mode" != portable-shared || "${CI_CHECK_FRONTEND:-true}" == true ]]; then
  npm run check:a2ui-reference
  npm run check:i18n
fi
npm run build
if [[ "$mode" == portable || "$mode" == portable-shared ]]; then
  # Warm shared non-race Go packages before frontend tests (web-approval-url runs a Go fixture).
  bash script/check-portable-go.sh portable
  # The scheduler is covered under race. Exercise its built-bundle iLink path
  # separately because the real compiler fixture is selected only without race.
  test -s frontend/dist/a2ui-channel.js
  go test -p 1 -count=1 -run '^TestBundledA2UICardsUseOriginalWeixinTextAndQuota$' ./internal/weixin
  if [[ "$mode" == portable || "${CI_CHECK_FRONTEND:-true}" == true ]]; then
    node script/frontend-tests.mjs
  fi
  if [[ "$mode" == portable ]]; then
    bash script/check-portable-go.sh race
  else
    bash script/check-portable-go.sh race-light
  fi
elif [[ "$mode" == frontend ]]; then
  node script/frontend-tests.mjs
elif [[ "$mode" == all ]]; then
  node script/frontend-tests.mjs
  bash script/check-release-fixtures.sh
  node --test script/ci-scope.test.mjs script/release-version.test.mjs script/caelis-runtime-pin.test.mjs script/telegram-keychain.test.mjs script/signing.test.mjs
  bash script/hotkey-native-test.sh
  go test -tags private_mac_apis ./...
  go test -tags webfixture ./cmd/web-fixture
  git diff --check
fi
