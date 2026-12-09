#!/usr/bin/env bash
set -euo pipefail

node --test \
  script/stable-release.test.mjs script/release-network.test.mjs \
  script/windows-version.test.mjs script/windows-check-build.test.mjs script/windows-update-manifest.test.mjs script/windows-publication.test.mjs \
  script/linux-update-manifest.test.mjs script/linux-release.test.mjs script/verify-linux-build.test.mjs \
  script/update.test.mjs script/publication.test.mjs script/release-channel.test.mjs script/notarization.test.mjs

GOWORK=off go test ./script/release-workflow
