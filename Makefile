.PHONY: setup doctor dev check check-portability build run package smoke smoke-adapter smoke-workflow smoke-bot smoke-caelis smoke-caelis-live schema
.PHONY: check-updater e2e-worker-peer-real-url smoke-codex-native
setup:
	./script/npm.sh ci
	GOWORK=off go mod download
doctor:
	./script/doctor.sh
dev:
	./script/npm.sh run dev
check:
	./script/check.sh
check-updater:
	bash script/updater-native-test.sh
	bash script/updater-feed-test.sh
check-portability:
	./script/npm.sh run check:portability
build:
	./script/build.sh
run:
	./script/build_and_run.sh
package:
	./script/package.sh
smoke:
	./script/npm.sh run smoke:codex
	./script/npm.sh run smoke:assets
smoke-codex-native:
	bash script/smoke-codex-native.sh
smoke-adapter:
	./script/smoke-adapter.sh
smoke-workflow:
	./script/smoke-workflow.sh
schema:
	./script/npm.sh run schema:codex

smoke-bot:
	bash -c 'source script/env.sh; go run ./cmd/bot-workflow-smoke'

# Uses a separately built/installed Caelis binary, never a sibling Go import.
smoke-caelis:
	bash -c 'set -e; source script/env.sh; : "$${CAELIS_BOT_TEST_BINARY:?Set an external Caelis binary}"; go test -race -v -count=1 -timeout 480s -run "^(TestNativeHostIntegration|TestGuardianHostIntegration|TestNativeWorkerCompletionBatch|TestNativeWorkerFailureRecovery|TestNativeWorkerUserSteer|TestNativeSetupIntegration|TestNativeChatGPTDiscovery|TestNativeACPWorkerInterruptedOutput|TestLegacyCallbackUpgrade)$$" ./internal/backend/caelis'

# Opt-in, billable model calls through an already configured isolated Host.
smoke-caelis-live:
	bash -c 'set -e; source script/env.sh; : "$${CAELIS_BOT_LIVE_STORE:?Set an isolated configured Caelis store}" "$${CAELIS_BOT_LIVE_MODEL:?Set the model name}"; go test -race -v -count=1 -timeout 25m -run "^TestConfiguredModelIntegration$$" ./internal/backend/caelis'

.PHONY: build-headless build-headless-image
build-headless:
	./script/build-headless.sh

BOT_HEADLESS_IMAGE ?= caelisbot:local
build-headless-image:
	docker build -f deploy/headless/Dockerfile \
		--build-arg NODE_VERSION="$(shell cat .node-version)" \
		--build-arg GO_VERSION="$(shell awk '$$1 == "go" {print $$2; exit}' go.mod)" \
		-t "$(BOT_HEADLESS_IMAGE)" .

# Opt-in real App/HTTP/React acceptance using a synthetic native Runtime.
.PHONY: e2e-worker-peer
e2e-worker-peer:
	bash script/e2e-worker-peer.sh

# Opt-in real installed Codex + isolated mock model/MCP; no download/account.
e2e-worker-peer-real-url:
	bash script/e2e-worker-peer-real-url.sh

.PHONY: e2e-worker-peer-ssh
e2e-worker-peer-ssh:
	bash script/e2e-worker-peer.sh --ssh

# Real system OpenSSH against an isolated password server and generated keys.
.PHONY: test-ssh-auth
test-ssh-auth:
	bash -c 'set -e; source script/env.sh; mkdir -p .cache/ssh-auth; go -C script/ssh-auth-fixture build -o ../../.cache/ssh-auth/server .; CAELIS_BOT_SSH_AUTH_FIXTURE="$$PWD/.cache/ssh-auth/server" CAELIS_BOT_TEST_SSHD=1 go test -count=1 -v ./internal/sshtransport -run TestNativeOpenSSH'
