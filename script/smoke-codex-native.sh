#!/usr/bin/env bash
# Real macOS App Server and isolated synthetic providers. Never run the
# account-backed smoke commands or inherit an existing Codex profile here.
set -euo pipefail
source "$(dirname "$0")/env.sh"

[[ $(uname -s) == Darwin ]] || { echo 'Requires the macOS native fixtures.' >&2; exit 1; }
codex="${CAELIS_BOT_TEST_CODEX:-$(command -v codex || true)}"
[[ -f "$codex" && -x "$codex" ]] || { echo 'Set CAELIS_BOT_TEST_CODEX to an installed Codex executable.' >&2; exit 1; }
[[ "$codex" == /* ]] || codex="$PWD/$codex"

root="$(mktemp -d /tmp/bot-native.XXXXXXXX)"
trap 'rm -rf -- "$root"' EXIT
run_suite() (
  package=$1
  shift
  # Build with the project's Go environment. Only the test process gets
  # a fresh home and a minimal environment without provider credentials.
  go test -race -tags private_mac_apis -c -o "$root/suite" "./$package"
  cd "$package"
  home="$root/${package##*/}"
  mkdir -p "$home/.codex"
  IFS='|'
  env -i PATH="$PATH" GOWORK=off HOME="$home" CODEX_HOME="$home/.codex" TMPDIR="$root" \
    CAELIS_BOT_TEST_CODEX="$codex" CAELIS_BOT_TEST_CODEX_READ_STATE=1 \
    "$root/suite" -test.v -test.timeout=8m -test.run="^($*)$" | tee "$home/result"
  # A renamed or skipped opt-in fixture must not silently pass.
  [[ $(grep -c '^--- PASS: ' "$home/result") == "$#" ]] || { echo "Incomplete native tests in $package." >&2; exit 1; }
)

run_suite internal/backend/codex \
  TestNativeCombinedReview TestNativeMCPInterruptDuringToolCall TestNativeCodexLegacyEventCallbackCrossTurn \
  TestNativeReviewedPluginActivation TestNativePrivateStdioWorkerRoundTrip TestNativeResidentReadState \
  TestNativeProgressiveSkill TestNativeUnifiedSystemDelivery TestNativeSharedWorkerClient \
  TestWorkerRequestIsolatesResidentContext TestNativeWorkerWorkbenchRecovery
run_suite internal/weixin TestWeixinInboundDownload TestWeixinInboundMediaFailureAndRecovery TestWeixinInboundCodexRuntime
