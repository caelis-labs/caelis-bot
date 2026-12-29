# Caelis Bot

## Product and ownership

- Read [product](docs/product.md) and [architecture](docs/architecture.md) before changing behavior. Keep one resident assistant. Chat, settings and task views open on demand. Avoid dashboards, session navigation, raw protocol details and developer controls in ordinary flows.
- Preserve drafts, active work and pending decisions when views close or the pet hides. Appearance never changes identity, permissions or tasks. Drive expression from real facts and local context. Respect input and reduced motion. Never run an idle model loop or infer approval from animation.
- Go owns lifecycle, durable state, bytes and authorization. Adapters project native protocols. The renderer owns presentation and temporary interaction. Preserve request targets, execution owners, native options, IDs and receipts across reconnects and Worker handoffs.
- Use the pinned public Caelis runtime and contracts. Discover the user's local Codex via App Server. Never bundle or silently install Codex. Its tested schema baseline is not a CLI allowlist. Preserve native discovery, Codex auto_review and the explicit built-in Bot tool allowlist. Do not extend approval to other tools implicitly.
- For asset changes read [content packs](docs/content-packs.md). Keep editable sources and attribution in art/, preserve licenses and ship verified versioned assets. App builds must work without Blender, private credentials or sibling checkouts.

## Failure and recovery

- Recover at the owning boundary with bounded retries for safe reads. Reconcile uncertain writes against authoritative state before any retry. Never duplicate effects, erase uncertainty, bypass approval or report success without evidence.
- Preserve unaffected work and degrade only the failing capability. Keep transient failures quiet. Sanitize and deduplicate diagnostics. Never expose raw errors, secrets, private conversations or internal retry chatter in UI or logs.
- Show progress in place and ask only for necessary decisions. When safe recovery is exhausted, offer one calm recovery surface with privacy-safe copyable details and restart. Test failure, recovery and restart alongside success.

## Development and verification

- Follow [development](docs/development.md). Use GOWORK=off, the Go and Node pins in go.mod and .node-version, and committed lockfiles. Keep private sibling imports out. Preserve unrelated edits and shared caches. Isolate test profiles, credentials and content stores.
- Change Go product types or renderer interfaces first. Run `go run ./cmd/contract-gen`, review and commit frontend/src/backend/contract.ts, then run `go run ./cmd/contract-gen --check`. Never hand-edit generated types. Check desktop and Web routing and authorization separately.
- For a capability, workflow, tool or recovery change, review internal/botskills/skills/bot-core/. Write instructions in English to the Bot, keep routing in SKILL.md and link conditional references. Verify Bot-only discovery in Caelis and Codex without leaking into Workers or ordinary sessions. Explain when no update is needed.
- Match checks to the change using [CI](.github/workflows/ci.yml) and script/ci-scope.mjs. For shared Go, frontend and art together run `CI_CHECK_FRONTEND=true CI_CHECK_ART=true CI_CHECK_GO=true bash script/check.sh portable-shared` on Linux. Heavy race and platform jobs run separately. A frontend build alone misses contract drift.
- On macOS use `make check`, `make smoke` and `make build` for their respective checks, smoke probes and packaging inputs. Launch via `make run` only when native UI testing is appropriate. Inspect real windows before claiming GUI acceptance. Distinguish fixtures, live runtime tests, platform builds and published artifacts. Report gaps.

## Pull requests and releases

- Preserve the user's scope. Commit and push only when authorized. Merge and release require separate authorization. Check the current PR head, base and required product gate. Optional macOS native CI is separate.
- Use `type(scope): summary` or `type: summary`. Use lowercase English types, an optional short lowercase area and a concise action in English or Chinese. Prefer one language per summary. Describe the user-visible result. Omit PR numbers and status prefixes.
- Use feat for new behavior, fix for corrections, perf for performance. Use docs, test, refactor, build, ci, chore or revert for their respective changes. Classify art by impact. Examples include `feat(appearance): 支持单件 GLB 混搭`, `fix(web): keep settings responsive` and `docs: clarify installation`.
- GitHub defaults the squash subject to the PR title. Keep the final subject conventional because release-please reads commits on main. Do not rely on maintenance types to trigger a release. Leave generated release PRs such as `chore(main): release 0.41.0` unchanged.
- Follow [release](docs/release.md). Merging the release PR starts tag and draft creation. Verify exact source and all three platform inventories before promotion. macOS requires Developer ID, hardened runtime, timestamps, notarization, stapling and Gatekeeper. Keep signing credentials in protected release environments. Windows x64 Setup/ZIP are unsigned with signed update metadata. Linux ships headless with browser access.
