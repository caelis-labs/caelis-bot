#!/usr/bin/env bash
# Run from the source root. Release recovery can target a tag older than this driver.
set -euo pipefail
source script/env.sh
test "$(uname -m)" = arm64
xcrun --sdk macosx --show-sdk-version
clang --version
test "$(go env GOOS GOARCH CGO_ENABLED | xargs)" = "darwin arm64 1"
node --test --test-name-pattern='^macOS cgo flags' script/build-config.test.mjs
node script/check-native-go.mjs
node --test script/telegram-keychain.test.mjs script/signing.test.mjs
bash script/hotkey-native-test.sh
bash script/capture-native-test.sh --fixture-only
test -x /usr/sbin/sshd
make test-ssh-auth
CAELIS_BOT_TEST_SSHD=1 go test -race -count=1 ./internal/machines -run 'TestNativeSSHReconnect|TestNativeDeletedSSHCapacity'
