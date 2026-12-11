#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ $(uname -s) != Darwin ]]; then echo 'SKIP: macOS Carbon hotkeys'; exit 0; fi
if (( $# > 1 )) || [[ -n ${1:-} && $1 != --synthetic ]]; then
  echo "Usage: $0 [--synthetic]" >&2
  exit 2
fi
source script/env.sh
out=$(mktemp -d "${TMPDIR:-/tmp}/caelis-hotkey-test.XXXXXXXX")
trap 'rm -rf -- "$out"' EXIT
compile=(clang -fobjc-arc -Wno-deprecated-declarations -framework Cocoa -framework Carbon script/hotkey-native-test.m)
"${compile[@]}" -DBOT_SYNTHETIC_HOTKEYS -o "$out/synthetic"
"$out/synthetic"

# Only the isolated GitHub-hosted job may contend for session-level registrations.
if [[ ${1:-} == --synthetic || ${GITHUB_ACTIONS:-} != true || ${RUNNER_ENVIRONMENT:-} != github-hosted ]]; then
  exit 0
fi
"${compile[@]}" -o "$out/registry"
python3 - "$out/registry" <<'PY'
import select
import subprocess
import sys

binary = sys.argv[1]

def expect_registration(process, expected, phase):
    if not select.select([process.stdout], [], [], 5)[0]:
        raise AssertionError(f"{phase}: no native registration result")
    result = process.stdout.readline().strip()
    if result != str(expected):
        raise AssertionError(f"{phase}: expected Carbon status {expected}, got {result or 'no status'}")

def start():
    return subprocess.Popen([binary, "registry"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)

def stop(process):
    if process.poll() is None:
        try:
            process.communicate(timeout=6)
        except subprocess.TimeoutExpired:
            process.terminate()
            process.wait(timeout=5)

for cycle in range(5):
    owner = start()
    try:
        expect_registration(owner, 0, "initial owner registration")
        blocked = start()
        try:
            expect_registration(blocked, -9878, "conflicting registration")
            stop(owner)
            if owner.returncode != 0:
                raise AssertionError(f"owner exited with status {owner.returncode}")
            blocked.stdin.write("\n")
            blocked.stdin.flush()
            expect_registration(blocked, 0, "registration after owner exit")
        finally:
            stop(blocked)
    finally:
        stop(owner)
    print(f"PASS native_registry: occupy/reject/release/reacquire cycle {cycle+1}", flush=True)
PY
