# Releases and installation

See [development](development.md) for builds and [content packs](content-packs.md) for finished asset provenance.
Private modeling sources are not release dependencies.

## Required checks and branch policy

`main` requires a PR, the **product** check against the current base, resolved conversations and linear
history, including administrators. Force pushes and branch deletion are blocked. Only squash merges are
enabled; merged branches are deleted. The single-maintainer policy requires zero independent approvals. A tag
ruleset prevents updates/deletion of `v*` tags while allowing new tags.

[Product checks](../.github/workflows/ci.yml) compares the event base to the checked-out merge.
It combines both paths of a rename and includes deletions. Run `CI_BASE_SHA=<base-sha> node script/ci-scope.mjs`
against committed changes to inspect the plan offline when the base is available locally.

| Change | Checks in addition to scope and `product` |
| --- | --- |
| Docs or verified release version bump | None |
| Frontend, web transport or character assets | Linux frontend contracts, Go HTTP/SSE proof and build, plus asset checks for art |
| Shared Go | Linux portable and race partitions, Darwin arm64 pure Go compilation and applicable Windows checks |
| Darwin or Windows adapter | Darwin pure Go build or Windows native tests and both entrypoint links |
| Worker delivery | Headless Codex fixture on Linux for shared changes |
| Runtime pin | Protocol, both Linux archive identities and pinned Windows Host |
| Managed update, launcher or installer | Dual-architecture QA builds, upgrade and rollback under umask 077 |
| Release automation | Offline release fixtures and workflow lint for workflow edits |
| Routing, shared toolchains, unknown paths or manual dispatch | Full Linux and Windows plan |

Go suites keep the real frontend build for bundled A2UI delivery tests. Only frontend-related changes
also run the JS suite. The Linux Darwin build uses `CGO_ENABLED=0` and cannot exercise AppKit or cgo.
The required `product` gate requires successful scope and every selected Linux and Windows job.
Missing, cancelled, failed or unexpectedly skipped jobs fail the gate. Unselected jobs must be skipped.

[macOS native](../.github/workflows/macos-native.yml) is independent and optional for merge.
Direct native paths trigger it on PRs and pushes to main. New runs cancel older runs on the same ref.
Generic Go changes, unknown paths and manual **Product checks** never request a Mac.
Dispatch **macOS native** separately to check Apple Silicon, SDK, deployment flags, Darwin Go,
Carbon, capture, Keychain, signing, pinned Codex Worker delivery, system SSH and Sparkle updates.

[Release macOS arm64](../.github/workflows/release.yml) requires the same checks
on the same credential-free macOS runner that builds the app. It resolves the tag to a main commit,
checks out that SHA and loads the toolchains and tests from it. The workflow supplies the two shell
drivers so recovery also works with tags predating the split. Missing tests or a source mismatch
stop the release. Only a successful build job can reach the separate signing environment.

Release-please maintains one version PR. Merging it through the protected gate authorizes release-please to
create the stable tag and draft. The same workflow matches the tag against release-please's SHA and package
metadata, then starts macOS, Linux and Windows in parallel. Platform publishers stage and read back their
assets on the same draft. One promotion job makes it public after all three jobs succeed and the complete
inventory is present. Platform R2 jobs then run independently. GitHub Latest moves after the macOS feed
passes readback. Native hardware acceptance is tracked separately from release qualification.

Exact-tag build jobs use pinned toolchains/actions, read-only permissions and no signing credentials.
PR CI has no Apple/App secrets. Apple credentials stay in main-only `macos-release`; Windows/Linux update
keys stay in main-only `windows-release`/`linux-release`. Within tag workflows, only publication jobs get
ephemeral Contents write.
Release-please mints a scoped token with `RELEASE_APP_ID`/`RELEASE_APP_PRIVATE_KEY`; asset PR automation
has its own configured copy. No private modeling credentials enter public builds.

## Bundled Caelis pin

The [Caelis runtime pin workflow](../.github/workflows/caelis-runtime-pin.yml) checks GitHub Latest
daily and accepts a published stable tag newer than Bot's pin. It waits when the latest release is
missing a bundled target, the checksum file or an uploaded asset digest. It verifies the four
archives Bot bundles against both the published checksums and GitHub asset digests, then updates
the runtime manifest and the public Control contract from the exact tag commit. The protocol
checker runs before a PR is opened. The preparation step reads archive members without running
the downloaded executables. Platform package checks still apply when building Bot.

An open PR targeting `main` that already changes the pin or its contract takes precedence,
including drafts. Otherwise the workflow keeps one ordinary PR on
`automation/caelis-runtime-pin`. It preserves the branch history and repeats a successful run
without another commit or PR when the pin and base are current. If the base moves before the
write, the next run prepares against the new base. Product fixes needed for compatibility still
go through review and the normal `product` check.

Dispatch the workflow on `main` with its default dry run to check the candidate without a remote
write. The write path uses the existing `RELEASE_APP_ID` and `RELEASE_APP_PRIVATE_KEY`. The App
must be installed on `caelis-bot` with Contents and Pull requests write access, and repository
policy must allow it to push the automation branch and open PRs. The scoped App token lets the
ordinary `pull_request` workflow run on open and synchronize. GitHub's built-in workflow token
can require human approval of those runs. If the App is unavailable, the write step fails and a
maintainer can prepare the pin in a clean worktree for a manual PR. The pin workflow never merges
PRs or creates tags or releases.

```sh
node script/caelis-runtime-pin.mjs candidate
node script/check-caelis-protocol.mjs
```

## macOS

### Install and use

Published macOS packages are Apple Silicon (`arm64`). The app requires macOS 13.3 for the system WebKit
matching Vite's Safari 16.4 build target. The renderer uses native dialogs, CSS cascade layers and
`color-mix()`. Caelis Computer Use requires macOS 14.2.

1. Compare [GitHub Latest](https://github.com/caelis-labs/caelis-bot/releases/latest) with the
   [macOS manifest](https://releases.caelis.dev/caelis-bot/latest.json); pause on mismatched tags/missing assets.
2. Download `.dmg` and same-named `.dmg.sha256`; run `shasum -a 256 -c EXACT-FILENAME.dmg.sha256`.
3. Quit the old app, open the DMG, copy **Caelis Bot.app** to Applications and open it normally.
   Retain `~/Library/Application Support/Caelis Bot` when replacing the app.
4. App and DMG carry Developer ID signatures and notarization staples. On verification failure, obtain a fresh
   official copy; do not remove quarantine, disable Gatekeeper or re-sign it.

Click the desktop character for chat or use menu-bar settings. Closing panels/hiding the pet leaves work
running; Quit ends the app. Choose bundled Caelis or compatible local Codex and configure your model/account.
Permissions are requested when needed; notifications/start-at-login are opt-in.

Settings → Updates controls daily/manual checks. Confirm installation; active/uncertain work postpones
relaunch until safe handoff. Dev builds have separate identity/data and no public updater.
Releases predating updater support need a manual upgrade.

### Signing and publication

Public releases require **Developer ID Application**, hardened runtime, secure timestamps, notarization,
valid app/DMG staples, mounted-DMG verification and independent Gatekeeper checks. Invalid identity/team,
missing credentials, rejected/pending/unknown notarization or verification failure stops publication.
No ad-hoc fallback; Apple Development/ad-hoc builds are not notarized releases.

Configure `APPLE_TEAM_ID` and these secrets in the protected `macos-release` environment:
`APPLE_DEVELOPER_ID_P12_BASE64`, `APPLE_DEVELOPER_ID_P12_PASSWORD`, `APPLE_NOTARY_APPLE_ID`,
`APPLE_NOTARY_PASSWORD`. Export only the selected encrypted Developer ID identity. Use a dedicated
app-specific notary password; never store an Apple primary password or two-factor code in CI. Credentials
enter only signing.

The build embeds tag/source SHA; signing verifies it. After security checks, pinned Sparkle signs the final
DMG/appcast. Ed25519-signed `latest.json` binds source/tag, DMG size/hash and appcast hash.
Keep `SPARKLE_PUBLIC_KEY` embedded and persistent `SPARKLE_PRIVATE_KEY` backed up; pass the private key
via stdin. Never generate a new update identity per build.

The macOS job reconciles exact GitHub names and bytes and stages its immutable platform receipt.
After the three-platform promotion, R2 verifies signatures/source/receipt, uploads and reads back immutable `caelis-bot/releases/vX.Y.Z/`
objects, then updates the stable feed under `caelis-bot/feeds/macos/arm64/stable/` and installed-client
aliases `caelis-bot/appcast.xml`, `latest.json`, `latest.json.sig`. Only after this succeeds does GitHub
Latest move. Mutable feeds must retain `no-cache, max-age=0, must-revalidate`. Existing clients read the
appcast alias.

Reuse organization R2 secrets `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY`, `R2_ENDPOINT`, selected for required
repositories and scoped to `caelis-releases`. Organization storage alone does not enforce environment isolation;
workflows consume them in protected publication jobs. Keep secrets out of logs/artifacts and rotate trust deliberately.

### Recover publication

Never move tags or replace published bytes. Reconcile lost upload responses by original name/hash and reuse
original artifacts. Pending notarization retains signed bytes and submission IDs for 14 days. Inspect the
original run, query `notarization-status.yml`, then resume that completed main run with the same immutable tag.
The recovery workflow validates the source and run on Ubuntu, then runs native validation on the exact tag
before the packaging job restores the retained checkpoint. It skips the app build and `unsigned-app` transfer.
Recovery requires the signed app archive, its digest and Apple submission ID. It checks any recorded DMG submission and its bytes
before proceeding. Once Apple accepts the app, recovery creates or submits a DMG only if that stage is still
needed. Missing or uncertain submission evidence must be reconciled before retrying.

```sh
gh workflow run release.yml --ref main -f tag=vX.Y.Z -f resume_run_id=COMPLETED_RELEASE_RUN_ID
gh workflow run sync-r2.yml --ref main -f tag=vX.Y.Z
```

Re-run the failed jobs of the original release for platform failures while the original artifacts are
available. Manual platform workflows stage assets for an existing stable draft. They reconcile their
platform's R2 feed directly when that release is already public. After separate recovery of a draft, run
`gh workflow run release-please.yml --ref main -f promote_tag=vX.Y.Z` to download and verify the existing signed
assets against the stable tag, source SHA and platform public keys before opening the draft and syncing
its feeds. This dispatch requires the same native validation and matching SHA before promotion.
It skips version creation, app packaging and signing.
For R2-only failures, dispatch `sync-r2.yml` for the affected platform using the same tag.
Recognized transient reads have
bounded retry; authentication, TLS, signature/digest failures and notary submissions do not enter that read
loop. Fix blocking public versions with higher SemVer. Exceptional owner-authorized feed rollback requires
verification/readback of the older signed feed, DMG, manifest and receipt; immutable bytes/tags stay intact.
Normal publication rejects rollback. Sparkle does not downgrade an already newer installation.

## Windows

### Install and update

Windows x64 targets Windows 10 22H2+ with WebView2; review is on Windows 11. No ARM64/Server Core claim.

1. Choose `windows-amd64-stable-Setup.exe` or `windows-amd64-stable.zip` and its `.sha256` from
   [GitHub Releases](https://github.com/caelis-labs/caelis-bot/releases). Latest may contain macOS only;
   use `vX.Y.Z-windows.preview.N` only for Preview testing.
2. Compare PowerShell `(Get-FileHash -Algorithm SHA256 -LiteralPath 'PACKAGE').Hash` with the checksum's
   first field; stop on mismatch.
3. Run Setup or extract the complete ZIP and launch `caelis-bot.exe`. Keep Runtime/resources/licenses together.
4. Packages are **unsigned**. If blocked, verify the source/contact your administrator; do not disable
   protections. Open the tray/character and configure Caelis or local Codex.

Stable, Preview and Dev have separate identities and update subscriptions. Use a separate
directory for each channel. Setup uses the account profile (Stable uses
`%LOCALAPPDATA%\Caelis Bot`) and owns its notifications, protocol, shortcuts and startup
integration. Uninstalling Setup retains the profile. ZIP creates no shell registrations.

**Portable ZIP**. Extract the complete package into a writable, private NTFS folder.
Keep `portable.json` next to `caelis-bot.exe`. The default profile is the sibling
`Data` directory, including `Logs`, `WebView2`, `Updates`, the Notebook, private temporary
files, runtime home and bundled Caelis service staging. Bot refuses an invalid marker
or unwritable/private-storage failure. It never searches account profiles for a replacement.
Select an external Codex executable explicitly if needed. Windows credentials and
sandbox protection still belong to the OS account. External tools and Windows may
maintain their own state outside Data. Never share Data or assume credentials transfer
between machines. Deleting the extracted folder **also deletes Data**.

**Moving from an earlier ZIP**. Quit Bot and let active tasks finish first. Back up the
old profile privately. Start fresh by extracting to a new directory, then reconnect
accounts. Alternatively, keep using the old profile by setting the process-only
`CAELIS_BOT_DATA_DIR` to its absolute path before launching. For example, in a fresh
PowerShell window for Stable, run `$env:CAELIS_BOT_DATA_DIR = Join-Path $env:LOCALAPPDATA 'Caelis Bot'`
then `.\caelis-bot.exe`. Close that shell when finished. To migrate files, with all
owners stopped, copy the complete backed-up profile into an empty private `Data`
on the same account, preserving permissions. Leave the original intact. Check the
Notebook, external runtime paths, task ownership and sign-in before resuming work.
Do not merge existing profiles or copy credential stores separately. No automatic
migration or deletion occurs. An older updater can pass its original profile for
one relaunch. A fresh launch without an override follows the new ZIP default.

**Startup diagnostics**. Check `Logs\startup.jsonl` in the selected profile.
Group by `Launch` and `PID`, then compare UTC time, stage, exit source, numeric code
and sanitized cause. A previous file is retained at rotation. A missing exit record
does not establish the cause of a forced stop. If storage could not be opened, the
startup dialog contains the stage and launch ID. Share only the affected records
after reviewing them.

Use Settings → Updates only for releases with valid signed update metadata, or install newer official Setup
into the existing directory. Quit before manual ZIP replacement and retain user data. Setup remembers its
location; changing it needs uninstall/reinstall. Automatic update manifests and Authenticode are separate: a
signed update manifest does not make Setup/ZIP Authenticode-signed.

Windows Stable Setup v0.34.0 and v0.35.0 can fail before checking signatures when the first
100 releases exceed 2 MiB ([#558](https://github.com/caelis-labs/caelis-bot/issues/558)).
Both automatic and manual checks use that same reader. Once a Stable Windows release containing
the pagination fix is available, affected users need a one-time manual upgrade. Verify the new
Stable Setup checksum as above, quit Bot and run Setup in the existing directory. Reopening
Settings or installing v0.35.0 over v0.34.0 does not fix discovery.

### Publish and recover

Stable release-please calls `windows-preview.yml` with the stable tag, exact source SHA and signed
automatic updates enabled. The same workflow accepts existing main tags for manual preview and stable
recovery. It verifies source, version, clean build, artifact hashes and lengths for the unsigned Setup
and ZIP. A preview can create its own prerelease while stable stages on the release-please record.

```sh
gh workflow run windows-preview.yml --ref main -f tag=vX.Y.Z-windows.preview.N
gh workflow run windows-preview.yml --ref main -f tag=vX.Y.Z -f publish_updates=true -f resume_run_id=COMPLETED_RELEASE_RUN_ID
gh workflow run sync-r2.yml --ref main -f platform=windows -f tag=TAG
```

Preview updates are optional. Any signing run uses the existing `WINDOWS_UPDATE_PRIVATE_KEY` matching
`internal/windowsupdate/public-key.txt` in `windows-release`; failure cannot fall back to unsigned updates.
The signature binds source/tag/channel/platform and both artifacts' sizes/hashes. Back up this identity;
replacing it breaks old clients' trust. Reuse the original build artifact on retry and reconcile existing
assets; never overwrite different bytes.

R2 uses `caelis-bot/releases/windows-amd64/TAG/`; its download `latest.json` is a link/hash index, not update
authority. Retention follows Windows' latest successful baseline independently; stable supersedes previews of
that baseline. Readback failure retains the old baseline. Historical assets remain on GitHub.

Update handoff preserves original receipts, waits for the owner to close and commits before replacement. ZIP
replaces only owned files on the same volume with private staging/backup and rollback; NSIS failure may
require manual reinstall. Waiting/installing/missing receipts stay unknown rather than replaying effects. CLI
management uses a private host-workspace in the selected local cache (under Data for ZIP). An already shared Host may
retain its old directory until it exits; Bot exit and uninstall do not authorize killing that Host or its
active work.

## Linux headless

### Install and access

Linux amd64/arm64 and WSL use complete signed archives: Caelis, Web assets and launcher included; no Go/Node
needed. Require an ordinary user, Python 3, Ed25519 OpenSSL, bubblewrap/unprivileged namespaces and a running
systemd user manager, including WSL; no foreground installer fallback. Linux desktop, Web terminals and
Linux/WSL Computer Use are unavailable. No official Docker image or Runtime compatibility claim follows from
its source build.

```sh
curl -fsSL https://releases.caelis.dev/caelis-bot/install.sh | sh
# Upgrade/launcher repair; retain the profile:
curl -fsSL https://releases.caelis.dev/caelis-bot/install.sh | sh -s -- --upgrade
systemctl --user status caelisbot.service
systemctl --user stop caelisbot.service
systemctl --user start caelisbot.service
```

Save/inspect the bootstrap if preferred. It pins production trust and verifies the signed architecture index
and every file's hash/size before execution; checksums cannot replace signatures. No sudo, weakened sandbox,
linger or firewall changes. Foreign paths/units and incomplete installs are refused, not deleted.

Launcher: `~/.local/bin/caelisbot-launcher`; immutable installation: `$XDG_DATA_HOME/caelisbot-install`;
private profile: `$XDG_DATA_HOME/caelisbot` (default base `~/.local/share`). Open `http://127.0.0.1:9317`.
Direct loopback needs no pairing; exact Host/Origin and CSRF checks remain. Caelis is bundled; Codex uses
explicit Install/Sign in actions and native device authentication. Model URLs and paths refer to the service
machine, not the browser computer.

For remote/private proxies, configure exact `--origin` and `--require-pairing` on the upstream. The latter
explicitly disables direct-loopback trust when a forwarder makes the original peer indistinguishable. Example
unmanaged/development server:

```sh
caelisbot serve --require-pairing --listen 127.0.0.1:9317 \
  --origin https://your-machine.your-tailnet.ts.net
# Host-only SSH forwarding; use http://127.0.0.1:9317 as the allowed origin instead:
ssh -N -L 127.0.0.1:9317:127.0.0.1:9317 user@guest
```

Managed installations record these options at launcher `init`; do not launch a second managed-version process. Proxies must preserve allowed Host, SSE and unbuffered responses.
Private network membership is not browser authority; forwarding headers never grant local trust. Pairing uses
a private, one-use 10-minute code; `caelisbot pair --data-dir /same/private/profile` renews it. Do not place
codes in URLs/logs. Remote cookies expire after seven idle days and retain their original receipt ownership.
Tokens are profile-scoped; browser grants do not authorize the separately authenticated Bot-peer endpoint.
An optional `cmd/caelisbot-local-proxy` uses private proof for host-loopback access; never expose it remotely.

### Update ownership, publication and rollback

Settings → Updates verifies signed offers. Install and restart stops admission and can interrupt the current
Bot conversation while preserving independent Worker owners and original receipts. The `--upgrade` installer
uses the idle handoff and replaces the launcher after candidate health. A running version still applies its own
handoff policy until the launcher selects the candidate. External/manual directories and container images
are operator-managed. Use one live profile with one same-user launcher, which owns the profile lock,
atomic selector and immutable version directories.

Linux managed installations v0.38.0 and earlier can fail with `response_invalid` before checking signatures
when the first 100 releases exceed 2 MiB. Because `caelisbot-launcher` is installed separately from the Bot
package (`~/.local/bin/caelisbot-launcher`) and `--upgrade` replaces it for the next start rather than
restarting a live launcher PID, affected hosts need a one-time `--upgrade` run followed by a user-service
restart once a release containing the pagination fix is published:

```sh
curl -fsSL https://releases.caelis.dev/caelis-bot/install.sh | sh -s -- --upgrade
systemctl --user restart caelisbot.service
```

`linux-release.yml` builds both architectures from exact stable main-tag source without credentials.
`LINUX_RELEASE_ED25519_PRIVATE_KEY` in `linux-release` signs against `internal/managedupdate/release-key.txt`;
QA keys never authorize production. Signed manifests bind source/version/platform, launcher/state
compatibility, archive size/hash and every allowed member's path/mode/size/hash. Links, traversal, extra
members and expansion beyond declared limits fail before old-owner shutdown. Publication reconciles exact
GitHub bytes and mirrors architecture assets under `caelis-bot/releases/linux-<arch>/<tag>/`, reads them back,
moves signed download pointers, then publishes `install.sh`. Retention is architecture-scoped and cannot
delete another platform's assets. Reuse original signed bytes on recovery.

Accepted commands are not installation success: reconcile the original command receipt and read back the
expected signed identity and new boot. Preserve original operation IDs/receipts; do not delete unknown journals
or replay effects. The idle handoff waits for unsettled work. Explicit restart checkpoints uncertainty and
requires that original owners can safely detach. Candidate health checks local state/listener/lock and applicable Runtime
handshake, not model authentication or task success. A failed candidate restarts the previous Bot once; failed
rollback stops as unknown. Code fallback never rolls back user data or downgrades a shared Caelis Host. Core
owns idle Host replacement; bundled and actually running Host versions remain distinct until authenticated
readback.
