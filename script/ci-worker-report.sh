#!/usr/bin/env bash
set -euo pipefail
# Release recovery runs the workflow driver against the checked-out tag.
source script/env.sh
prefix="${RUNNER_TEMP:?}/worker-report-codex"
npm install --prefix "$prefix" --no-audit --no-fund --ignore-scripts --no-package-lock --no-save @openai/codex@0.173.0
node script/build-worker-report-bot.mjs .cache/worker-report-bot
CAELIS_BOT_TEST_PRODUCT="$PWD/.cache/worker-report-bot" \
  CAELIS_BOT_TEST_CODEX="$prefix/node_modules/.bin/codex" \
  node script/worker-report-resident.mjs
