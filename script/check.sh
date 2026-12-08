#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/env.sh"
mode="${1:-all}"
case "$mode" in all|portable|frontend) ;; *) exit 2;; esac
if [[ "$mode" != frontend ]]; then
  go run ./cmd/contract-gen --check
  if [[ "$mode" == all ]]; then node script/check-public-tree.mjs; fi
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
  node art/whale-girl/check-hands.mjs "$whale" --continuous --compact
  node art/whale-girl/check-portrait.mjs "$whale"
fi
npm run check:a2ui-reference
npm run check:i18n
npm run build
node --test \
  script/build-config.test.mjs script/windows-task-order.test.mjs \
  script/permission-actions.test.mjs script/settings-dialog.test.mjs script/native-call.test.mjs script/web-transport.test.mjs script/telegram-link.test.mjs script/web-csrf.test.mjs script/web-operations.test.mjs script/managed-update-client.test.mjs script/read-recovery.test.mjs script/login-at-login.test.mjs \
  script/runtime-settings.test.mjs script/remote-machines.test.mjs script/connections-loader.test.mjs script/context-navigation.test.mjs script/composer-document.test.mjs script/attachment-menu.test.mjs script/codex-runtime-panel.test.mjs \
  script/content-pack.test.mjs script/asset-pack.test.mjs \
  script/question-presentation.test.mjs script/chat-presentation.test.mjs script/chat-observation.test.mjs script/chat-time.test.mjs script/connection-notice.test.mjs script/capture-editor.test.mjs script/capture-recovery.test.mjs script/worker-output.test.mjs script/scrollbar-visibility.test.mjs script/media-preview.test.mjs script/web-approval-url.test.mjs \
  script/pet-hit-mask.test.mjs script/pet-resolution.test.mjs script/pet-interaction.test.mjs script/reduced-motion.test.mjs script/streaming-text.test.mjs script/markdown-chunks.test.mjs script/chat-a2ui.test.mjs
if [[ "$mode" == portable ]]; then
  bash script/check-portable-go.sh
elif [[ "$mode" == all ]]; then
  bash script/check-release-fixtures.sh
  node --test script/ci-scope.test.mjs script/release-version.test.mjs script/caelis-runtime-pin.test.mjs script/telegram-keychain.test.mjs script/signing.test.mjs
  bash script/hotkey-native-test.sh
  go test -tags private_mac_apis ./...
  go test -tags webfixture ./cmd/web-fixture
  git diff --check
fi
