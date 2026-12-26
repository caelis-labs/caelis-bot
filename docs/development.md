# Development and verification

Read [product](product.md) and [architecture](architecture.md) before changing
behavior. [Release and installation](release.md) covers public packages and
publication; [content packs](content-packs.md) covers finished asset delivery.

## Toolchain and source boundaries

- `.node-version` is the canonical Node pin. Go and Wails are pinned in `go.mod`;
  the Windows Wails CLI uses that library version. Keep npm lockfiles committed.
- `internal/backend/codex/schema/manifest.json` pins schema generation, smoke
  reports and the adapter's tested Codex baseline. This is a regression baseline,
  not a user CLI allowlist; compatibility uses the standard App Server handshake
  and the protocol semantics Bot consumes.
- Use `GOWORK=off`. Never import private sibling Caelis source. Runtime integration
  uses public contracts and explicitly pinned released binaries and hashes.
- Public builds consume finished character resources. Modeling sources and
  authoring tools live under `art/` in this checkout. Blender is optional for app builds.
  See [Star Witch](../art/caelis/star-witch/README.md) for costume export, 3D
  motion and fit probes, clock boundaries and reduced-motion verification.
- `script/env.sh` selects the pinned Node major, `GOWORK=off` and the
  macOS deployment target from `resources/macos/Info.plist` without modifying the
  user's shell. Ordinary builds do not regenerate protocol schemas.

### Go build cache for local tasks and reviews

Builds, tests, review scripts and CI inherit a nonempty `GOCACHE`. Otherwise Go
selects its usual per-user cache, shared by worktrees. Check the effective path
with `GOWORK=off go env GOCACHE` (on macOS normally `~/Library/Caches/go-build`).
If a sandbox cannot write there, pass a writable absolute directory for the
command. The caller owns that directory, even when using the wrapper below.

```sh
GOCACHE="/absolute/path/to/shared-cache" make check
python3 script/with-go-cache.py make build
python3 script/with-go-cache.py bash -c 'source script/env.sh && go test ./internal/bot'
python3 script/with-go-cache.py node script/check-portability.mjs
```

On Windows use `python script/with-go-cache.py pwsh -File script/check-windows.ps1`.
Use one wrapper per independent task. With no inherited `GOCACHE`, it creates
a private `caelis-go-*` directory under the system temporary directory. Nested
wrappers and parallel steps inside that task reuse it. To opt out of an
inherited directory for one POSIX task, prefix the wrapper with `env -u GOCACHE`.
Keep logs, review evidence and build outputs outside this disposable directory.

The wrapper runs in its own process, leaves shell traps alone and propagates
the command's exit status. On macOS and Linux it forwards INT, TERM, HUP and
QUIT to the task process group. Windows uses console cancellation and a Job.
It waits for the command and remaining task processes before removing the
original cache, including after failure or cancellation. Use foreground tasks
whose children stay in the group. Detached services can outlive supervision.
SIGKILL, forced Windows termination, power loss or failed supervision can
leave a directory behind. No startup sweep, global configuration change or
cache purge runs. Existing checkout caches, module downloads, frontend
dependencies and review artifacts have separate lifetimes.

Run `python3 script/test_go_cache.py` for the focused cache contracts.

## Standard commands

From the public repository on macOS:

```sh
make setup
make doctor
make check
make smoke
make build
```

`make setup` installs locked npm and Go dependencies. First builds also fetch
pinned Sparkle and Caelis Runtime artifacts; their versions and hashes are in source.

| Command | Contract |
| --- | --- |
| `make check` | Generated contracts, schema hashes, public-tree/asset boundaries, frontend/i18n, Node contracts and Go tests; no native window launch or permission request |
| `make smoke` | Installed Codex handshake and asset checks; no conversation or model call |
| `make smoke-codex-native` | Opt-in macOS App Server protocol and Worker tests using disposable profiles, local model fixtures and the race detector |
| `make build` | Native development app, ad-hoc signed by default |
| `make package` | Local app plus verified read-only DMG/checksum; pinned dmgbuild tools use `.cache/dmg-tools` |
| `make check-portability` | CGO-free shared-core tests and Windows amd64/Linux arm64 cross-compilation |
| `make schema` | Explicit Codex schema regeneration from the pinned baseline |

Use `make check`, `make smoke` and `make build` for affected preparation paths.
On macOS, `bash script/hotkey-native-test.sh --synthetic` checks shortcut
callbacks and conflicts against an isolated registry. The GitHub-hosted macOS
native job also checks cross-process Carbon registration. Local `make check` remains independent
of PR routing. To exercise the separate macOS suite on Apple Silicon, run
`bash script/ci-macos-native.sh` and `RUNNER_TEMP="$(mktemp -d)" bash script/ci-worker-report.sh`
from the repository root. The latter installs the pinned Codex CLI into that temporary directory
and uses an isolated synthetic provider. Both native CI and release validation also require `make check-updater`.
Check protocol generation only when changing its inputs; commit the manifest and
consumed generated contracts together. CI routing and exact-source release gates
are described in [branch policy](release.md#required-checks-and-branch-policy).

### Native Codex protocol fixtures

Run `make smoke-codex-native` after changing delegation, approval routing,
Skill discovery, read receipts or channel input. It uses the installed
`codex` on PATH or the executable in `CAELIS_BOT_TEST_CODEX`. It creates
synthetic conversations and launches local MCP helpers under temporary
homes. The fixture providers use loopback and require no account. The suite
includes revision-checked unread state, so it exercises more CLI capabilities
than the baseline handshake. It does not qualify a live model or IM account.

Keep frontend builds that replace `frontend/dist` separate from test runs
that read the bundled card projector. `make check` already orders these steps.

### Weixin inbound attachments

The adapter tests use synthetic iLink updates and encrypted CDN bytes. To also
exercise an installed Codex App Server with a disposable profile and a loopback
model fixture on macOS or Linux, run:

```sh
GOWORK=off CAELIS_BOT_TEST_CODEX="$(command -v codex)" \
  go test ./internal/weixin -run '^TestWeixinInbound' -count=1 -v
```

The fixture checks native image pixels, ordinary file bytes, mixed content order,
the returned summaries and desktop attachment handles. It uses no Weixin account
or external model endpoint.

### Worker completion delivery

For Caelis use the verified [pinned release](../protocol/caelis/manifest.json).
Set `CAELIS_BOT_TEST_BINARY` to its absolute path. For two-process acceptance set `CAELIS_BOT_TEST_APP_BINARY`
to the matching Bot executable and run `make smoke-caelis`. Core will launch
the real private stdio server with `--bot-tools`. The G12 case also starts
Bot `serve`, submits a user input through the HTTP composer and checks the
Worker and report receipts alongside the next resident request. The test owns disposable
Stores and uses synthetic model responses.

Run the following test to isolate Worker delivery. A loopback model holds one resident Turn
while three native Workers finish. The test counts actual system submissions,
resident Turns and model calls, then checks every task's saved receipt.

```sh
GOWORK=off go test -race -count=1 -v -run '^TestNativeWorkerCompletionBatch$' ./internal/backend/caelis
```

The opt-in product acceptance uses the actual Bot `serve` entry and an installed
Codex App Server with disposable stores and local synthetic model responses.
It observes the original Worker terminal turn, task execution key, report ID,
resident input and durable delivery receipt in both healthy and faulted event
storage. In the healthy case the resident follows completion notices through
its private MCP tools for two long results on one Worker thread. A separate
app-server checks that the folded preview preserves unread and full collection
across pages and chunks clears it. The storage-fault case checks the real
event write on expiry, restores the obstructed document, and verifies that the
original resident receives both the Worker report and the recovered scheduled
wake exactly once.

```sh
source script/env.sh
go build -tags production -o .cache/worker-report-bot .
CAELIS_BOT_TEST_PRODUCT="$PWD/.cache/worker-report-bot" \
  CAELIS_BOT_TEST_CODEX="$(command -v codex)" \
  node script/worker-report-resident.mjs
```

The script writes a summary containing only synthetic identities under
`.cache/worker-report-resident`.

## Native macOS review

Launch through `script/build_and_run.sh`. Use synthetic conversations and a
separate profile; an explicit development data directory also namespaces the
native instance lock so review can coexist with the daily Dev app.

```sh
mkdir -p "$PWD/.cache/native-review"
CAELIS_BOT_DATA_DIR="$PWD/.cache/native-review" \
  bash script/build_and_run.sh --verify
```

The Bot profile does not isolate every external Runtime store. For a fully
isolated integration test, also use separate HOME/CODEX_HOME or the Runtime's
explicit Store configuration. Never point destructive fixtures at daily data.

Default local/PR builds use `Caelis Bot Dev.app`, `dev.caelis.bot.dev` and
`~/Library/Application Support/Caelis Bot Dev`. Release builds use
`Caelis Bot.app`, `dev.caelis.bot` and `~/Library/Application Support/Caelis Bot`.
Dev builds do not use the public updater; data and system permissions do not
migrate automatically between those identities. Release instances keep one
product lock. Closing a panel or hiding the pet does not quit the application.

Desktop assistant replies can include A2UI Express blocks. The chat panel renders
complete blocks offline with embedded images and retained chat media. Telegram and Weixin present those blocks and owned
A2UI attachments as static Markdown at their original position. Buttons can update bounded local bindings or, after
an explicit click, fill the template with the current field values and submit it
as a user message to the Session that produced the card. A quoted reply uses
the original message's Session. An unavailable original shows refusal in its
own interaction. Local control updates and reading history make no deliveries.
The composer draft remains independent. The card stays editable after sending, and reopening history renders its initial values
without sending anything. Saved root `Form` replies continue to work. The pet bubble
shows the prose. Desktop and Web chat replace failed cards with bounded
literal text or table rows from unconditional layouts. Otherwise they drop the
slot. Only the authoring preview exposes source and validation diagnostics.
Text channels display a short unavailable-card label.

The Notebook rules carry four everyday Express examples. During a reply, a
standalone literal Status, Metrics or Table can show up to 12 complete rows
from a prefix of up to 16,384 UTF-16 units. Each preview uses a disposable SDK
stream with synthetic closing delimiters, without modifying the transcript.
Details and richer expressions wait for the closed block. The final source is
compiled independently. An interrupted open block loses its preview.
After the build, set `A2UI_PLAYWRIGHT_MODULE` to a local Playwright entry file
and run `node script/chat-a2ui-everyday-browser.mjs` with Chromium and WebKit
installed. It exercises the compiled chat surfaces, Worker file links and
thumbnail fallback with a synthetic bridge. See [document reader](document-reader.md)
for authenticated Web downloads. For the native fixture run
`BOT_PREVIEW_FIXTURE=a2ui BOT_PREVIEW_A2UI_CASE=everyday BOT_PREVIEW_AUTO_CAPTURE=1 BOT_PREVIEW_WIDTH=390 BOT_PREVIEW_HEIGHT=740 bash script/build_and_run.sh --chat-preview`.

The desktop chat fusion browser fixture uses the built React frontend and an
isolated loopback transport to the Go chat service. Build with
`GOWORK=off go build -tags webfixture ./cmd/web-fixture` and run the fixture with
`-chat-fusion -data-dir <temp-dir> -assets frontend/dist -listen 127.0.0.1:0`.
Read its URL from `<temp-dir>/origin`, open `/?surface=history`, and run
`playwright-cli run-code --filename script/chat-fusion-browser.cjs`. Restart
the fixture against the same data directory. Run the same script with
`&verify=restart` on the chat URL to check persisted history, then use
`&verify=restored-action` to exercise a quote from that history. Native receipt
fixtures and `fixture-chat.sqlite` are written under the temporary directory.

For the Web Worker workbench, run `bash script/e2e-worker-peer.sh --workbench`
with `WORKER_PEER_PLAYWRIGHT_MODULE` pointing at an installed Playwright
`index.mjs`. The journey uses two isolated product HTTP services and the real
browser UI, with a synthetic Codex App Server on private sockets. It checks
the Worker card, split ratio, browser history, drafts, exact remote follow-up
and stale editor fencing. Evidence is under `output/playwright/worker-peer-*`.

For Worker tabs, start `script/input-menu-preview.mjs`, open its loopback
acceptance URL with `?renderer=web` or `?renderer=desktop`, and run
`playwright-cli run-code --filename script/worker-tabs-browser.mjs`. The fixture
checks compact tab hit targets, reordering, targeted menu actions, Web history
and desktop restore. It holds original reads and follow-up receipts across
tab changes and saves synthetic dense-strip and menu screenshots to `output/playwright/worker-tabs`. To check a native macOS window,
run `BOT_PREVIEW_FIXTURE=worker-tabs BOT_PREVIEW_SURFACE=context BOT_PREVIEW_WIDTH=1150 BOT_PREVIEW_AUTO_CAPTURE=1 bash script/build_and_run.sh --chat-preview`.

For file authoring, open the installed `app-skills/caelis-visualization/assets/a2ui-preview.html` locally and choose a UTF-8 `.a2ui` draft. Inspect diagnostics or exercise the controls, edit the draft and select it again. The page uses the production chat compiler and catalog, runs offline without Node.js or Python, and keeps preview actions local. The UTF-8 source limit is 256 KiB, including inline image data. The browser loads author-specified HTTP(S) images and resolves relative paths against the page when hosted. For `file:` previews, use **Choose companion images** for relative filenames. When the network is unavailable and the browser has no cached copy, remote images show their description or the unavailable placeholder. Chat resolves retained image attachments and generated media through their existing host handles. A filesystem path on its own grants no access. For automated JSON diagnostics, use the optional Node.js 24+ checker: `node frontend/dist/a2ui-authoring/a2ui-check.mjs FILE.a2ui [--preview NEW.html]` after the frontend build. The packaged desktop installs this checker alongside the preview.

The checker uses the same pinned Express parser and strict v1.0 processor as chat.
The Bot catalog defines `compare` (required `op`, optional operands) and
`FlowChart` (forward links only). These constraints belong to this catalog.
On success, optional `notes` identify a Row or Column that places a Button's
Text child beside the Button. Shared references remain valid. The checker
does not run actions or guarantee that dynamic values will render.

Open [media sources](../script/fixtures/a2ui/media-sources.a2ui) and choose its [companion image](../script/fixtures/a2ui/companion-landscape.svg) to try data binding and remote fallback offline. The example's reserved remote URL is replaced with synthetic media by the fixtures. Run the native chat fixture above with `BOT_PREVIEW_A2UI_CASE=media`, or run `A2UI_PLAYWRIGHT_MODULE=/path/to/playwright/index.mjs node script/chat-a2ui-author-preview-browser.mjs` after building the frontend for hosted and offline file preview coverage.

In Caelis and Codex, put a standalone Markdown link such as `[Summary](card.a2ui)` in the assistant reply. Bot retains the Notebook file and displays just the card at that paragraph. Include the link within a sentence to offer an ordinary file link. Append the checker's `#sha256=…` fragment to require the exact checked bytes. The retained definition survives later draft edits and history reload. Restoring a missing definition requires a matching pin. Desktop also renders a pinned absolute link outside Notebook through a local handle while the original file remains available. Unpinned links outside Notebook remain ordinary files. Web and remote Workers cannot use that handle. Current button, input and tab state is temporary. The SDK limits structural depth to 50. Bot chat limits expressions to five nested calls per branch. Component references use SDK topology validation, with a separate Bot render budget for expanded instances.

Desktop and Web render cards as the reader scrolls, including cards after the
first 12 in a reply. Telegram and Weixin project at most 12 cards per reply,
counting inline cards and card files together. The file checker validates one
body at a time. [Session decision](../script/fixtures/a2ui/session-decision.a2ui)
is the seventh card in the multi-card regression. [Flow and timeline](../script/fixtures/a2ui/flow-timeline.a2ui)
exercises a branching flow, dated events and a 30-day trend. Line and bar charts
accept up to 60 inline labels and points per series. Bound arrays, ordinary
lists and pie slices keep the 12-entry limit.

After the frontend build, run `node script/chat-a2ui-scroll-browser.mjs --recovery`
for synthetic desktop and Web checks of pinned file placement, streaming,
failed reads, renderer exceptions, static recovery, omission and replay.
Screenshots are under `.cache/a2ui-scroll/`.

Run `npm run build` and `node script/chat-a2ui-scroll-browser.mjs` with Node 24
and local Chrome (`CHROME_PATH` overrides detection). The test serves the built
desktop and Web entries on loopback. Each entry and card count uses its own
Chrome process and temporary profile with synthetic snapshots, delayed file
reads, pagination and receipts. No Bot process is needed. A separate cold
replay checks accepted, unknown and rejected receipts for two historical forms
following a fenced card example and a Markdown chunk boundary.
It writes measurements for every sampled animation frame and screenshots under
`.cache/a2ui-scroll/`. For 20 and 100 mixed cards, require at most 1.5 CSS px
of peak anchor drift or tail gap, including during scrolling, width changes,
attachment resolution, prepend and remount. Subtract only the requested motion.
The test checks input focus and selection, edits, pending and accepted forms on
first remount, a single submission and Web restrictions. It fails if any timed
jump takes 500 ms or more, or if peak mounted surfaces exceed the peak number
of visible report cards by more than 26.

An earlier shared-profile Windows run with Chrome 158 at 970 × 780, DPR 1, narrowed the
scroller to 362 CSS px and back. Each case sampled the same anchor or tail gap
for 142 frames across nine phases. The largest drift occurred on width changes.
The tail gap and drift on remount were zero in all four cases.

| Entry | Cards | Initially mounted | Peak mounted | Peak drift (CSS px) | Longest jump (ms) | P95 frame interval (ms) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Desktop | 20 | 13 | 16 | 0.391 | 19 | 13.9 |
| Desktop | 100 | 15 | 23 | 0.391 | 40 | 7.1 |
| Web | 20 | 12 | 16 | 0.484 | 25 | 7.1 |
| Web | 100 | 14 | 22 | 0.484 | 43 | 7.1 |

Each isolated case starts with a two-card reply before its measured report.
Jump timing includes the wait for a rendered target and one animation frame.
Timing depends on host load. Synthetic wheel events and scroll offsets exercise
the production layout. Native gestures and WKWebView need separate verification.

The catalog drives compilation, rendering and the bundled `caelis-visualization` references.
After updating it, run `node script/generate-chat-a2ui-reference.mjs` using the
pinned Node toolchain. `make check` verifies the generated reference and tests
the A2UI Markdown and interaction contract. For native Mac panel coverage, run
`BOT_PREVIEW_FIXTURE=a2ui BOT_PREVIEW_A2UI_CASE=interactive BOT_PREVIEW_AUTO_CAPTURE=1 bash script/build_and_run.sh --chat-preview`.
The `comparison`, `collection`, `draft`, `exam` and `exam-error` cases cover
saved read-only and form behavior. The `calculator-file` case checks file placement, local operations and history reopen. The `responsive` case runs native resizes
from 1340 to 360 CSS pixels and checks the shared composer boundary, reading
measure, individual block scrolling and multi-column card reflow.

The Bot catalog retains the shipped Express format and pinned Web Core and React
SDK. Row and Column use the standard alignment and weight properties. Bot adds
finite spacing, group width, and narrow stacking options to its catalog. Icon
uses packaged glyphs and Image resolves the packaged Caelis avatar. Regular
chat image attachments continue to use the existing owned-media path. See
[A2UI Basic Catalog v1.0](https://a2ui.org/specification/v1.0-basic-catalog-implementation-guide/)
and the [official Travel walkthrough](https://a2ui.org/quickstart/step-by-step/).

Open [Telegram connection](../script/fixtures/a2ui/telegram-connection.a2ui),
[two-column settings](../script/fixtures/a2ui/two-column-settings.a2ui), and
[list detail](../script/fixtures/a2ui/list-detail.a2ui) in the installed preview.
Use `DEMO-CAELIS` in the Telegram sample. All three use local sample state.
To run them as retained files in the production chat renderer, use the native
preview command above with `BOT_PREVIEW_A2UI_CASE` set to
`layout-telegram-connect`, `layout-telegram-verify`, `layout-telegram-success`,
`layout-settings` or `layout-list`. Use `BOT_PREVIEW_WIDTH=420` for a narrow
chat and `BOT_PREVIEW_APPEARANCE=dark` for dark appearance.

Use `BOT_PREVIEW_FIXTURE=chat-combined` with the same native preview command
to exercise a form and image, file and website links in one reply. The preview
checks native WebKit keyboard activation and focus, the file and website
bridge calls, and a synthetic submission receipt across a history reopen.
Set `BOT_PREVIEW_COMBINED_SUBMITTED=1` to capture the settled reply and preserved draft.

For desktop local-file links, run `TestLocalChatFileDelivery` in
`./internal/desktop`. Set `BOT_CHAT_FILE_EVIDENCE_DIR` to the directory of the four
`combined-*.png` captures to test their original absolute paths. To capture the
rendered chat, set `BOT_CHAT_FILE_CAPTURE_INPUT` to a scratch JSON path for both
the test and `BOT_PREVIEW_FIXTURE=chat-local-files` in the native chat preview.
The test checks the original file bytes and persisted chat. The preview uses that
result to check WebKit rendering, enlargement, keyboard focus and reopening.

Inspect the actual desktop/chat/settings windows before claiming visual behavior.
`bash script/run-ui-review.sh --verify` supplies an isolated review profile.
The native launch script also supports `--bubble-preview`, `--chat-preview` and
`--input-menu-preview` for focused production-component fixtures. Synthetic
fixtures prove their controlled behavior, not live Runtime or OS input acceptance.
Set `BOT_INPUT_MENU_BASELINE` to a commit SHA to preview that commit's renderer,
fixtures and assets. If its dependency lockfile differs, run the preview from a
checkout of that commit with its own installed dependencies.
Check real focus, hit regions, display scaling and permissions when affected.

For the model picker, run `BOT_SETTINGS_MODEL_PICKER=1 bash script/build_and_run.sh --settings-preview`.
The native settings preview captures the wide and narrow light and dark layouts using
a synthetic model catalog. It exercises cancellation, provider switching, scroll
position, and confirmation and readback for conversation, Worker and onboarding.
It also opens Magpie from the welcome provider list at 640 and 360 pixels,
checks the back link, margins and parameter spacing, then changes the draft
model and returns without starting a connection. The gateway catalog is mocked.
Screenshots and JSON readback are written to `.cache/settings-acceptance`.

The main-chat placeholder uses only local calendar and foreground snapshot facts.
An active Worker can supply a hint while the resident composer accepts new
submissions. Completion requires an observed successful transition. If the
adapter clears the resident turn identity, or the task outcome is uncertain, the
composer can still use calendar, weekday and general prompts.

Run the deterministic rules with `node --test script/ambient-placeholder.test.mjs`.
Set `AMBIENT_PLAYWRIGHT_MODULE` to an installed Playwright `index.mjs` and run
`node script/ambient-placeholder-browser.mjs` for Chromium and WebKit on both
browser and desktop renderer entry points. It captures synthetic screenshots
under `output/playwright/ambient-placeholder`. The native AppKit/WKWebView preview
uses real dwell intervals, native minimize/restore and native input delivery.

```sh
BOT_PREVIEW_FIXTURE=ambient-placeholder BOT_PREVIEW_AUTO_CAPTURE=1 \
  bash script/build_and_run.sh --chat-preview
```

### Development signing and permissions

Ad-hoc is the default and remains the CI mode. For stable local permission
identity, explicitly choose an existing **Apple Development** certificate:

1. Create/manage the certificate in Xcode → Settings → Apple Accounts. The user
   handles account login and system Keychain confirmation.
2. Run `security find-identity -v -p codesigning`; put the selected 40-character
   fingerprint on one line in the Git-ignored `.development-signing-identity`.
3. Run `bash script/build_and_run.sh --verify`. The build checks the certificate
   type and private key, signs nested components, and verifies Apple identity.
   An invalid selection fails instead of falling back to another identity.

A linked worktree inherits the main checkout's selection unless it has its own.
`BOT_DEVELOPMENT_IDENTITY=<fingerprint>` overrides one invocation; `-` explicitly
selects ad-hoc. CI ignores these local selections. Keep private keys in Keychain;
do not export them, change Keychain ACLs or use release credentials for development.
Apple Development signing is not Developer ID distribution or notarization.

Changing from ad-hoc requires fresh system permission approval. Stable certificate,
bundle ID and path can reduce repeated prompts but cannot override macOS policy.
If a running process has stale permission state, use
`bash script/build_and_run.sh --restart` to quit normally and reopen the same
binary without rebuilding. `--recall` only recalls it. Do not reset system
permissions automatically. Login-item registration targets the installed bundle;
after moving it, disable the old item and explicitly enable the new location.

For an already Developer ID-signed app, use
`BOT_SIGNING_TEAM_ID=TEAMID bash script/build_and_run.sh --verify-signed`.
This preserves the signature and checks startup; it does not establish notarization.

## Native Windows development

Use PowerShell 7 on Windows x64 with the exact Node and Go versions in
`.node-version` and `go.mod`. The full check calls `python` and needs Python
3.11+ with `tomllib`. In a fresh checkout, install the locked dependencies first.

```powershell
. ./script/windows-env.ps1
Invoke-BotCommand npm.cmd ci
```

Run `./script/check-windows.ps1` for the full Windows check. To isolate failures
in the same shell (`GOWORK=off`), build before testing assets so the bundle
contains `frontend/dist/ASSET-LICENSE.md`. Only Linux and macOS support the Web service
fixture. There the frontend runner requires the named Go HTTP/SSE test to pass
and produce a fresh `proof.json` on loopback.

```powershell
Invoke-BotCommand npm.cmd run build
Invoke-BotCommand node script/frontend-tests.mjs
Invoke-BotCommand go test -p 1 -count=1 -v ./internal/botworkspace
Invoke-BotCommand go test -p 1 -count=1 -v -run '^TestBotProjectProjectionAndWorkerIsolation$' ./internal/backend/codex
```

Windows CI uses `-NativeOnly`. It requires explicit passes for the selected
Notebook, Codex projection, Worker isolation and Python lock cases in
`script/windows-workspace.ps1`. It also runs the asset junction and portable Web
tests without npm installation. Native Windows explicitly skips only the Web
case that needs the Unix service. The built license check needs the full build.

For changes affecting the pinned Host or its dependencies and for full checks,
Windows CI also stages and verifies the pinned Core with `script/caelis-runtime.py`
and requires both idle renewal cases to pass. For a manual run use a disposable
Windows profile. The restricted-token backend can keep sandbox receipts in
the Windows LocalAppData known folder even when the fixture sets `LOCALAPPDATA`.

```powershell
. ./script/windows-env.ps1
$env:CGO_ENABLED = '0'
./script/windows-workspace.ps1 -PinnedHost
```

`TestNativeIdleResidentRenewal` requires separate desktop and synthetic Telegram
passes. Each starts a private foreground Host with a fresh Store, sibling
workspace and Notebook, and a loopback model. The first prompt must be accepted
before aging activity. The replacement must read the projected history and
retries must retain both owners and receipts without extra model requests.
Omit `-PinnedHost` for just the seven workspace cases.

To compare Host and sandbox runs in a checkout and linked worktree, use
`go test -c` once per package and run the same binaries from the corresponding
package directories. Keep the commit and temporary directory layout fixed.
Record the actual backend and first failing operation in each environment.

For native smoke, build and launch, use a separate review profile.

```powershell
./script/smoke-windows.ps1 -CodexBinary 'C:/absolute/path/to/codex.exe'
./script/build-windows.ps1
./script/build_and_run-windows.ps1 -SkipBuild -DataDirectory 'C:/private/bot-review'
```

For installer changes, build into a fresh non-development output directory and
package the complete bundle:

```powershell
./script/build-windows.ps1 -Channel preview -PreviewRevision 2 -OutputDirectory dist/windows-preview-2
./script/package-nsis-windows.ps1 -SkipBuild -Channel preview -ApplicationDirectory dist/windows-preview-2
./script/package-zip-windows.ps1 -SkipBuild -Channel preview -ApplicationDirectory dist/windows-preview-2
```

Without `BOT_RELEASE_TAG`, candidates carry `-local`, use Dev identity/data and
cannot use public updates. Tagged release builds require clean exact source.
Test custom paths, upgrade and uninstall when changing installers. NSIS Setup
and ZIP are the distribution paths; MSIX is a development fixture only.
Windows native checks and cross-builds do not prove interactive GUI behavior.
See [Windows](release.md#windows) for channel, registration and shared-Host rules.

Use the Windows build script for desktop launches. It applies
`script/wails-windows.patch` to a temporary copy of the pinned module using
`script/windows-go.py`. A plain Windows build without this patch refuses
desktop startup. Revalidate the patch at each Wails upgrade. It preserves
SmartScreen defaults, denies unnecessary renderer device access, isolates
optional capture controllers and reports message-loop outcomes.
For native verification test an extracted ZIP, a non-writable profile,
duplicate launches and a tray exit on a disposable Windows account.

On an interactive Windows desktop, run the following in PowerShell to
exercise tray teardown inside the native popup message loop. The test
creates its own menu owner and ends tracking without keyboard or pointer
input. Also quit a packaged build from the tray and check both its process
exit code and the final startup log record.

```powershell
$env:CAELIS_BOT_TEST_TRAY = '1'
try {
  python script/windows-go.py test -count=1 -timeout 30s ./internal/desktop -run '^TestWindowsTrayOwnerDestroyedWhileMenuCloses$'
} finally {
  Remove-Item Env:CAELIS_BOT_TEST_TRAY
}
```

To test reception locally, point `WORKER_PEER_PLAYWRIGHT_MODULE` to an installed
Playwright index.mjs, then run `node script/worker-reception-ui.mjs` for a
synthetic settings transport and `bash script/e2e-worker-peer.sh --reception`
for two isolated Apps using the synthetic native catalog.

## Headless development

Linux headless uses the shared application and Web UI; no display, Wails or GTK
is needed. Run with an ordinary user, bubblewrap and working unprivileged user
namespaces. The bundled Runtime must retain its sandbox boundary.

```sh
make setup
make build-headless
# On the Linux target, retain the complete architecture directory:
./dist/headless/linux-arm64/caelisbot serve --data-dir /absolute/private/profile
```

The build defaults to the host architecture; set `BOT_HEADLESS_ARCH=amd64` or
`arm64` explicitly for a cross-build. Keep Helpers, Resources and licenses with
the executable. The listener defaults to `127.0.0.1:9317`; the profile must be
private and must not be shared with another running desktop/headless owner.
Service installation, origins, pairing and update ownership are in
[Linux headless](release.md#linux-headless).

`make build-headless-image` builds `caelisbot:local`; override the tag with
`BOT_HEADLESS_IMAGE`. It passes `NODE_VERSION` from `.node-version` and
`GO_VERSION` from `go.mod`. The Dockerfile has no toolchain defaults.
This is a development image, not a published/accepted Docker distribution.
Docker's outer sandbox may prevent the Runtime sandbox from starting; do not
use privileged mode, unconfined system paths or Runtime sandbox bypasses.
Image updates belong to the operator, not the managed Linux updater.

## Verification boundaries

| Change | Evidence to collect |
| --- | --- |
| Shared behavior, recovery or persistence | Targeted failure/recovery regression, affected Go/race tests and full check |
| Runtime contract or configuration | Pinned schema/hash, adapter lifecycle tests and isolated external Runtime |
| UI, character or permissions | Native launch and actual window/input observation on the affected OS |
| Packaging | Complete local package, component verification and affected install/update/uninstall lifecycle |
| Public distribution | Exact-source CI and platform artifact/security/publication checks in the release guide |

`make smoke-adapter` uses an installed Codex; `make smoke-workflow` makes real
model/tool calls. Inspect each smoke's requirements before running it.
`CAELIS_BOT_TEST_BINARY=/absolute/path/to/caelis make smoke-caelis` runs an
external Caelis Host with temporary stores and a synthetic provider.
Use the verified release binary matching the runtime pin. The suite checks
ChatGPT account discovery and Codex CLI availability without browser sign-in.
A local ACP peer returns a completed command and a cancelled prompt. The
workbench must show both the output and the interrupted turn.
Set `CAELIS_BOT_TEST_PREVIOUS_BINARY` to the callback-capable v0.85.0 release
to also verify that upgrading the same Store preserves the resident Session and
settles the original pending callback receipt.
To test a compatible upgrade on macOS, run
`GOWORK=off go test -race -count=1 -run '^TestCompatibleRuntimeUpgrade$' ./internal/backend/caelis`
separately with `CAELIS_BOT_TEST_PREVIOUS_BINARY` set to the prior pinned
release. This covers a busy Host, resident and Worker bindings, the original
receipt and a counted MCP effect across the transition.

On macOS, use separate disposable directories outside the system scratch
roots for `TMPDIR` and `CAELIS_BOT_TEST_EFFECT_DIRECTORY`. Core permits writes
under `/tmp` (including `/private/tmp`). The execution sandbox case checks a
write to the fixture HOME under `TMPDIR`, while Guardian checks writes under
the effect directory.

For the legacy callback upgrade and clock scheduling matrix (including loopback
HTTP protocol, concurrent retries, burst coalescing, pagination interruption
and restart recovery, read-only history, port conflicts and expiry), run:

```bash
GOWORK=off go test -race -v -count=1 ./internal/eventcallback ./internal/eventplan
GOWORK=off go test -race -v -count=1 -run 'Test(ClockOnly|RetiredShell|.*Callback|CompactSchedule)' ./internal/bot
GOWORK=off go test -race -v -count=1 -run Callback ./internal/app
```

To verify cross-turn legacy delivery, use an isolated temporary store and
synthetic local provider. Set `CAELIS_BOT_TEST_BINARY` for Caelis Host and run
`TestNativeLegacyEventCallbackCrossTurn` and `TestNativeCoreACPEventCallbackWake`.
Set `CAELIS_BOT_TEST_CODEX` for Codex App Server and run
`TestNativeCodexLegacyEventCallbackCrossTurn`. These fixtures seed old tickets
directly and deliver from the test client after an ordinary turn.

`make smoke-caelis-live` is separately opt-in and billable; it requires an
isolated configured `CAELIS_BOT_LIVE_STORE` and `CAELIS_BOT_LIVE_MODEL`.
A skipped external-binary test is not evidence of native integration.

Tests, fixtures, compilation, live model work, native GUI observation and published
artifact acceptance establish different facts. Cross-platform manual hardware
acceptance is not a publication prerequisite. Platform requirements and mandatory
artifact checks live in [release](release.md); compilation does not establish
minimum-OS, permission, display/DPI or real-account acceptance.

For recovery changes, verify bounded retries, preserved drafts/original receipts,
no duplicate effects, no technical warning flashes and no credential leakage.
Keep credentials and full private conversation content out of smoke output.
For every feature/behavior change, inspect `internal/botskills/skills/bot-core/`:
update English Bot-facing guidance if capabilities, tools or workflows changed;
otherwise record why no skill update is needed. Keep documentation factual and
current; source tests and contracts carry detailed regression cases.

### App test isolation

`internal/app` runs ordinary tests with a temporary user profile, default
Caelis Store, Codex home and private CLI lookup. Keep the initial provider
open separate from connection and activation in catalog fixtures. A missing
CLI alone cannot isolate an already running Host or Codex control socket.

Use absolute executable paths and dedicated test directories for opt-in
probes. Native Host fixtures still take `CAELIS_BOT_TEST_BINARY` and create
their own Stores. For preconfigured probes, use these additional inputs:

- `CAELIS_BOT_TEST_LOCAL_WORKERS=1` requires `CAELIS_BOT_TEST_LOCAL_CAELIS_STORE`,
  `CAELIS_BOT_TEST_CODEX_HOME` and `CAELIS_BOT_TEST_CODEX_BINARY`.
- `CAELIS_BOT_TEST_LIVE_QUOTA=1` requires the same Codex inputs plus
  `CAELIS_BOT_TEST_GEMINI_HOME` and `CAELIS_BOT_TEST_AGY`.
- An optional `CAELIS_BOT_TEST_AGY_RESIDENT` needs its explicit
  `CAELIS_BOT_TEST_AGY_RESIDENT_BIN` and either `CAELIS_BOT_TEST_AGY_RESIDENT_STORE`
  for Caelis or `CAELIS_BOT_TEST_CODEX_HOME` for Codex.
- Windows `CAELIS_BOT_PERF_PROFILE` needs fixture profiles with explicit
  CLI paths. Supply the same separate Store and Codex home as local Workers.

### ACP process checks

Run the adapter fixtures with `go test ./internal/backend/acp`. To exercise
the installed agents, set `CAELIS_BOT_TEST_AGY` to an isolated launcher for
official `agy acp` and `CAELIS_BOT_TEST_CORE_ACP` to an isolated Core launcher
with standard v2 negotiation, as in Core v0.91.0. Then run
`TestLiveNegotiatedAgentSessions` in that package.
The Antigravity case sends a synthetic image to its selected model.

`TestCoreACPBotWaitsForRealV2ForegroundSettlement` uses
`CAELIS_BOT_TEST_BINARY` and a synthetic provider on an isolated Core Host.
With an isolated agy launcher, `TestLiveACPReminderAndLocalCallback` exercises
calendar reminder and legacy callback wake delivery over the real ACP
receipt path.

`GOWORK=off go test -race -count=1 -run 'Test(V1WorkerSteer|AGYV1WorkerSteer)' ./internal/backend/acp`
uses a controlled stdio peer for Worker steering, without an account or model.
It covers generic undeclared v1 servers (including non-Antigravity names and
arbitrary versions), clean-write non-terminal `sent` outcomes across first
dispatch, idle continuation and pre-first-output mid-turn steer, `delegate` and
`tasks read` visibility while RPCs remain open, queued vs early-handoff
prompts, explicit RPC refusals (`-32601`, `-32602`, `-32000`, and
waiting-for-decision `-32603`) transitioning `sent` to `rejected`, disconnects,
cancellations and save failures demoting `sent` to `unknown` without replay,
explicit capability opt-outs, concurrent steers, stop/permission races,
1.5.27 without message IDs, and the step IDs observed on 1.6.x. ACP v2 keeps its
native `MessageId` receipt regression tests.
The separate `TestLiveAntigravityV1WorkerSteer` requires both an isolated
`CAELIS_BOT_TEST_AGY` launcher and `CAELIS_BOT_LIVE_AGY_STEER=1`. Run only
`-run '^TestLiveAntigravityV1WorkerSteer$' -count=1` for this billable check.
Each path (workbench service and Bot `delegate`) requests Gemini 4 Hydrogen
with Low effort in a fresh Worker. The adapter must confirm both choices
before dispatch. The test sends a second code during streamed output and
checks that the verified `tasks` result combines both inputs on one execution.
The resident tool caller and report sink are local fixtures.

### Private Caelis Host fixtures

Run the focused macOS lifecycle checks with a released CLI that includes Desktop World.

```sh
CAELIS_BOT_TEST_BINARY=/absolute/path/to/caelis GOWORK=off \
  go test ./internal/backend/caelis -count=1 -v -timeout 90s \
  -run '^(TestPrivateHostReadinessFailureCleanup|TestNativePrivateHostLifecycle)$'
```

The checks use an isolated Store, a synthetic local provider and native Host and
DTW processes. They report scoped PIDs, cleanup elapsed time and the size of
regular files sampled in the private fixture. The reconnect case verifies the
original Session on a new managed Host. The readiness case uses a subprocess
that stays alive without publishing discovery.

Set `CAELIS_BOT_TEST_EVIDENCE_DIR` to a private directory on the same filesystem
to retain a failed fixture after verified process exit. An exit before foreground
readiness in the native Host fixture always bypasses retention. The test reports
the exit code, furthest observed Store marker and allowlisted stage and error
class from the last log line. These are diagnostic hints. Default cleanup removes
the fixture. If teardown cannot confirm exit, the test reports the cleanup
error and leaves the original path available for diagnosis.
