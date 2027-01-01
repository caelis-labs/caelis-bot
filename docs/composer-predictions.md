# Composer predictions

## Verified protocol, 2026-12-31

The installed `codex-cli 0.179.0` generated the following experimental v2 schemas
with `codex app-server generate-json-schema --experimental --out DIR`.
The separate baseline for existing methods remains unchanged.

| File under v2 | SHA-256 |
| --- | --- |
| ThreadSampleCancelParams.json | 199d639a7aef0983f740e59d384c1e51949f03d768eb581c753feca58c619d1f |
| ThreadSampleCancelResponse.json | 3de53c3b5e7120bdeda31b49058ceb75b90065b7ca4e530f6dc13ef10105760f |
| ThreadSampleParams.json | c45d63d9f2d01a9682e6c8e9c3e00736a82f82ca1a7f36573345157724f7195b |
| ThreadSampleResponse.json | 573c194687d053ef70c599e73b86ff2255c3166d18728adf3b823b866dfe28a7 |
| ThreadSampleTextDeltaNotification.json | d44cb27fc551e5c1ff7c6f2ef97f4918b0ef186a1dcffa36f795f26d5b9c1e5f |

The [release implementation](https://github.com/openai/codex/blob/def35dcf1e9d26e96d542cbe87d9db15d088cb6b/codex-rs/app-server/src/thread_sample.rs)
and [main at inspection](https://github.com/openai/codex/blob/cfbdbdcc4a6308425c91e70d30fca332f1bdd530/codex-rs/app-server/src/thread_sample.rs)
had identical SHA-256 `319448da5c56eaac24ec75af6f121aa7bfa1e23c26d7c07fc660e280e989439a`.
See also the [request definitions](https://github.com/openai/codex/blob/def35dcf1e9d26e96d542cbe87d9db15d088cb6b/codex-rs/app-server-protocol/src/protocol/v2/thread_sample.rs).

* The source must be a loaded persistent root. The server checks the latest turn,
  restores parent settings in an ephemeral fork and intercepts one response.
  Bot sends only the native source IDs and sampling options. It never assembles a transcript.
  Bot leaves in-progress sampling off. Predictions additionally require a successful live main turn.
* A missing model inherits the source model. The server applies an explicit effort only
  for an OpenAI provider and model supporting cache-preserving updates. A requested
  effort is not proof of effective effort. The response reports neither effective value.
* The deadline is 30 seconds. Streaming text is provisional, capped at 64 KiB.
  Tool attempts or empty output can produce null final text. Cancellation targets
  the original JSON-RPC ID on the same connection. Bot requests upstream interruption.
  Optional usage fields describe that sample.
* Experimental initialization is necessary but insufficient. Bot caches method-not-found
  per connection. Errors, missing support and stale responses produce no preview or retry.
  A normal turn is never used as a substitute.

## Runtime enablement on 0.179.0

With an isolated HOME and CODEX_HOME, the installed CLI returned 254 entries
from both `codex features list` and paginated `experimentalFeature/list` after
experimental initialization. `config/read` returned 109 top-level config keys.
No public composer prediction enablement was found. This check used no user
thread, inference request, private App preferences or remote configuration.

* The only matching feature was [prediction_preserve_parent_tools](https://github.com/openai/codex/blob/def35dcf1e9d26e96d542cbe87d9db15d088cb6b/codex-rs/features/src/lib.rs#L364-L365).
  It preserves parent tool declarations in MCP-disabled prediction forks.
  The [feature registry](https://github.com/openai/codex/blob/def35dcf1e9d26e96d542cbe87d9db15d088cb6b/codex-rs/features/src/lib.rs#L2102-L2107) marks it stable
  and enabled by default. The [config schema](https://github.com/openai/codex/blob/def35dcf1e9d26e96d542cbe87d9db15d088cb6b/codex-rs/core/config.schema.json)
  exposes it under both features and profile features. An isolated CLI override
  `-c features.prediction_preserve_parent_tools=false` changed enabled to false
  while defaultEnabled stayed true. The generated ExperimentalFeatureListParams
  schema allows threadId to resolve refreshed thread and project configuration.
  The probe used global scope. Bot leaves tool inheritance to the Runtime.
* The [protocol](https://github.com/openai/codex/blob/def35dcf1e9d26e96d542cbe87d9db15d088cb6b/codex-rs/app-server-protocol/src/protocol/common.rs#L622-L634)
  marks sampling experimental. The separate thread/prediction/request schema
  takes threadId and sourceTurnId. Its [handler](https://github.com/openai/codex/blob/def35dcf1e9d26e96d542cbe87d9db15d088cb6b/codex-rs/app-server/src/message_processor.rs#L1650-L1652)
  returns method-not-found. It cannot establish support or user preference.
* The [sample handler](https://github.com/openai/codex/blob/def35dcf1e9d26e96d542cbe87d9db15d088cb6b/codex-rs/app-server/src/request_processors/thread_processor.rs#L730-L764)
  resolves the loaded parent, checks its provider and calls generate_sample.
  The handler checks no composer preference. When enabled, Bot uses the first eligible
  request itself and remembers method-not-found for that transport. There is
  no extra probe, version allowlist or fallback turn. This behavior is independent of any private
  official App preference or rollout described below.

## Official client observation

Inspected the installed application's JavaScript statically
(ChatGPT.app 26.1218.102019, [official feed](https://persistent.oaistatic.com/codex-app-prod/appcast.xml),
Resources/app.asar SHA-256 `ae9f7458936080367bfb1f6f1f371cf8651557f06545f0c1fd0e5c03086eb5f9`).
Search for `runPrediction`, `/wham/predictions/config`, `composer_predictions` and `sampleThread`.

The client reads remote enablement, live and catch-up sampling rates, unsupported
models, prompt, model and reasoning effort. It prefers a prompt with schema,
otherwise appends a JSON schema. It parses a suggestion and scoring fields.
It skips plan mode and non-OpenAI providers on this path, cancels on a new turn,
and uses a 30-second timer. The inspected prediction call sets disableMcp and
labels the source and trigger. The generic helper can separately enable streaming.
Client version checks include sample at 0.164.0-alpha.11, interrupt override at
0.167.0-alpha.1, model override at 0.173.0-alpha.4 and streaming at 0.175.0-alpha.2.
These are observations of that build only.

In this build, `runPrediction` passes the thread ID, latest turn ID and
generation trigger to `sampleThread` as `responsesapiClientMetadata`. The
paired `Resources/webview.asar` (SHA-256
`a86afd07a59a80f4f4f2c980f919725d1f862be4206926edbe06f2d278ecbaa1`)
shows two `requestUserMessagePrediction` paths. The completion handler uses
`generationTrigger:"live"`. The composer query uses `generationTrigger:"catch_up"`.

Bot maps the sending panel's immediate completion to `live` and a deferred
request after clearing a draft or reopening the panel to `catch_up`.
The Codex adapter sets `prediction_source_thread_id` and
`prediction_source_turn_id` from the same native IDs as `threadId` and
`expectedTurnId`. It omits `prediction_trigger` for unrecognized values.
These labels confer no eligibility and make no claim about metering.

No private config was fetched. Exact prompt, rollout, account-specific gates and
effective model settings remain unknown. Observed High could be inherited or
configured. Neither High nor a community proposal such as openai/codex#71376
establishes a default.

## Usage and billing

The [OpenAI Composer Predictions FAQ](https://help.openai.com/en/articles/20001601-composer-predictions)
states that generation in the supported official feature does not count toward
usage limits or consume credits. Sending a message, including an accepted
prediction, follows the normal usage and billing rules. The FAQ does not
establish how third-party `thread/sample` calls are metered. That treatment
remains publicly unconfirmed. Token counters alone cannot determine it.

## Bot choices and verification

Only the resident Codex adapter implements prediction target and cache
operations. Other Runtimes can provide ThreadSampler without enabling this UI.
The desktop preference **Show predictions** in **Settings → Extras** defaults
off. Bot stores it locally in composer-predictions.json, independent of Codex
configuration and generic ThreadSampler calls. Only direct foreground sends
with this preference enabled can arm a prediction. The [Bot prompt](../internal/backend/prediction.go)
asks for one complete user message in JSON and omits model and effort overrides.
Only final text is shown. No new model tool or Bot workflow is exposed.

| Event | Behavior |
| --- | --- |
| Disable predictions | Hide the preview and cancel pending work. Keep completed text and the consumed state. Re-enabling can display a matching cached result without resampling. |
| Active composer sends while enabled | Record eligibility on the actual new root turn returned by Codex. Exclude steering, Workers, scheduled and other background input. |
| Latest eligible turn succeeds | Wait for an active, focused, empty editor with no attachments or marked text. Opening or clearing later can spend this opportunity once. |
| Typing, IME, attachment, blur or panel close during sampling | Cancel and ignore late output. Empty output, failure and cancellation all spend the attempt. |
| Same events after completion | Hide the preview. Restore it when visible and empty again. Tab inserts an editable draft without sending. Clearing that draft restores the preview. |
| New turn or changed binding | Cancel outstanding work and invalidate the previous text. |
| Process restart | Restore only an exact cached result. Never sample from a persisted receipt, an unfinished attempt or replayed history. |

The adapter verifies the native thread, live request, latest completed turn and
idle state before exposing an opaque key. The service fences calls by Runtime
epoch and consumes the key before sampling. The existing private Codex binding
stores one key and one short result, independent of the chat transcript.
Reopening may read this cache through the bridge without a model request.
The renderer keeps preview text in memory only.

The key includes thread and turn IDs and an account scope derived locally from
the existing ChatGPT account/read email and workspace name. These fields are
not written to the record. The protocol does not guarantee an immutable
workspace ID here. Missing email or another authentication type restricts reuse
to the connection instance. Account updates withdraw eligibility. Persistence
is best effort. A missing cache never authorizes a new request after restart.

The preference and preview lifecycle were tested with counted synthetic responses in Chromium
and WebKit, native RPC fixtures and private binding reload tests. Chromium left
an empty text node after the final BR on selection deletion. The document
reader now ignores empty text siblings when identifying this placeholder.
The previous live run below predates this revision. No additional live inference
was used to test timing or persistence.

Run `go test -race ./internal/backend ./internal/backend/codex -run 'Test(Sample|Prediction|Suggestion)'`.
Start `node script/input-menu-preview.mjs` and pass its printed URL to
`node script/composer-prediction-browser.mjs URL` with WORKER_PEER_PLAYWRIGHT_MODULE
pointing at an installed Playwright ESM entry. This browser fixture uses synthetic responses.

A separate isolated macOS run used a private 0.179.0 server, a synthetic two-step
translation request, gpt-6-luna with low effort requested on the parent, real
Bot Service and Session, and headless WebKit with a test bridge replacing Wails.
The parent reported 11,538 input, 9,600 cached input and 5 output tokens.
The sample reported 11,647 input, 11,535 cached input and 18 output tokens.
Cached input is a subset. Thread and turn lists each stayed at one before and
after sampling and after Tab plus an edit. One submission and one sample were
observed. The counters describe tokens only. Native window focus, system IME
and live cancellation were not exercised.
