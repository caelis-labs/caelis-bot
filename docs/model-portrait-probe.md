# Model-backed chat portrait probe

This is a local experiment against v0.40.0 (86df0f77). Keep the v7 pack and
the normal build until the WebKit stalls and Sage expression differences are
resolved. Do not distribute a probe build. Its original manifest still lists
the 32 WebPs intentionally omitted from its embedded frontend.

## Paths and lifetime

Desktop History and WebApp → ContextWindow → History both use Panel,
WorkingMessage and BotAvatar. Only live rows, pending prompts and the brief
completion edge request motion. The Vite probe selects ModelPortraitAvatar
at that import boundary. Native appearance selection, explicit PNG overrides,
Whale Girl's static PNG, community v1 and the existing SVG path stay intact.
The neutral poster remains below the canvas. The existing 40 px round mask
uses the theme hover fill (#ededf2 or #292931).

Visible consumers in one document share an outfit, a renderer and a clock per
clip and motion policy. The worker loads the bundled GLB through loadCharacter,
uses the pet lighting, corrected morphs and the offline portrait pose recipes,
and returns just the requested frame. No inference or remote asset service is
involved. Sage's original authoring recipe was absent from this checkout.
Its camera and broader gestures are approximations based on the shipped frames.

A visible group requests one pose at a time, at most four frames ahead.
It retains one 120-frame loop (7.5 MiB raw) per visible clip. Quiet mode
requests only frame 60 and retains the existing 4.8 s breathing scale.
An empty group immediately stops its clock and drops its working set.
A 150 ms handoff allows a new row to reuse the same worker. After 750 ms
without render requests the renderer retires even during visible replay.
A different outfit cancels the old session. Late replies cannot publish
to a replacement group. Worker setup failure still tries one document
renderer, which can block the UI. A draw failure permits one shared
replacement per outfit session, then leaves the poster.

The worker returns raw ImageData. IndexedDB stores only generated frames,
keyed by the built-in appearance, portrait source SHA-256, clip, frame
and recipe revision. Bump the revision for rendering changes. Writes
enforce a shared 128-frame budget (8 MiB of pixel payload per origin,
plus database overhead) by removing an older different clip in the same
transaction. Storage denial, a 300 ms read timeout or a quota abort leaves
memory playback available. A partial loop may need to decode again.
A changed origin, ephemeral data store or browser eviction loses reuse.
There is no install scan, hidden prewarm or background refresh.

Sage history through c96a774e, d23a437f and ec0b9687 and the individual
v3 art commits contains the finished atlases. The original generation
script was excluded. The calibration compares head rotations against selected shipped
128 px frames and measures iris disappearance across all 120 samples.
Ordinary blinks cluster at 18 and 92. Sleep holds closed lids from
about frame 21 through 105 and returns to neutral before looping.
The new recipe approximates these poses. Mouth shape, highlights and
the sleep transition still differ.

## Reproduction

Use an isolated checkout, the pinned Node version, installed project dependencies,
Chrome and Playwright with its WebKit browser. PLAYWRIGHT_MODULE can point to
an external Playwright index.mjs. The browser script intercepts requests and
uses synthetic appearance events, two simultaneous live avatars and 500 still
rows. It loads the original sheets only for comparison in review mode.

```sh
node script/asset-pack.mjs verify
for engine in chrome webkit; do
  node script/portrait-browser.mjs "$engine" base
  node script/portrait-browser.mjs "$engine" review
done
export PORTRAIT_NATIVE="$(mktemp -d)/native"
clang -fobjc-arc -framework Cocoa -framework WebKit script/portrait-native.m -o "$PORTRAIT_NATIVE"
for engine in native webkit chrome; do
  node script/portrait-timing.mjs base "$engine" 'ms=1350&order=01230' 2
  node script/portrait-timing.mjs probe "$engine" 'ms=1350&order=01230' 2
  node script/portrait-timing.mjs probe "$engine" 'ms=7400&order=00' 2
done
make build
BOT_MODEL_PORTRAIT_PROBE=1 make build
```

Record each build before the next one replaces it. Vite copies the listed
resources into frontend/dist. main.go embeds that directory in the executable.
The local macOS build also copies the pack manifest into Resources.

The browser writes motion, quiet and Sage sleep comparison sheets to
`output/playwright/portraits/`. Each pair shows the shipped frame above the
live result at the same sample index. Columns follow companion, think, scan,
focus, waiting, listen, delight and dreaming. The script reports mean absolute
premultiplied RGB difference on a 0–255 scale. These are sampled pixels, not
a perceptual score or a full-loop equivalence test.

## Wails availability investigation

The original three 1450 ms failures remain unresolved. All had a loaded
poster, a live worker and a ready message. None recorded an image reply,
a worker failure, a trace after readback or a canvas frame.

| Original outfit | Poster ms | Ready ms | Longest RAF gap ms | Input timer gap ms |
| --- | ---: | ---: | ---: | ---: |
| Sage | 23 | 142 | 76 | 23 |
| Star Witch | 16 | 112 | 59 | 21 |
| Berry Winter | 16 | 253 | 18 | 21 |

The window continued scrolling. The old sampler checked visibility on RAF
only. It lacked independent visibility events, storage counts and a draw
receipt. A cache lookup had already yielded control to generation by ready.
No evidence identifies which step between ready and receipt failed or
whether switching cancelled an unfinished draw. Sakura Tea then reached
ready at 395 ms, replied at 984 ms and displayed at 1016 ms. Its render
and copy took 538 and 51 ms. That does not prove a shader stall on the
first three. Later hidden samples have a different signature.

A standalone, nonactivating Wails panel used the same instrumented bundle
and worker in full / trimmed / trimmed / full order at f9b938cd before
the recovery changes. Each process cycled 01230123 at 1450 ms per outfit.
IndexedDB was disabled with zero gets and puts. All four documents
transitioned to visible before sampling. The panel never became key or
activated its app in 100 ms samples. All 32 windows recorded a first
request, draw receipt, render return, readback, image reply and changed
40 px sample. No run reproduced the three misses.

| 16 samples per loader | Full | Trimmed |
| --- | ---: | ---: |
| Poster median / max ms | 17 / 40 | 18 / 96 |
| First pose median / max ms | 214.5 / 566 | 198 / 328 |
| First change median / max ms | 266 / 632 | 249.5 / 379 |
| Longest changed-pixel interval ms | 68 | 214 |
| Longest synthetic input timer gap ms | 42 | 25 |
| WebContent peak per process MiB | 292.4, 292.1 | 225.9, 220.5 |

Worker event times reflect message delivery. Ready to draw took 0–2 ms,
draw to render return 67–183 ms and copy 2–54 ms. The full 566 ms case
included a 253 ms RAF gap before ready at 431 ms. The trimmed 214 ms
interval coincided with a 151 ms RAF gap and a maximum input timer gap
of 21 ms in that window. The synthetic timer does not establish keyboard
latency or visible composition. Keep the loader change for the repeated
WebContent reduction. Neither GPU memory nor cold driver state was controlled.

The subsequent hide/restore trial recorded visible at 71 ms and hidden
at 733 ms. After the panel was ordered back, 478 samples reported visible
but occluded. No document-visible event followed before the 50 s watchdog.
Testing stopped there. No forced focus or desktop change. Final native
acceptance still needs an unlocked, awake desktop with the nonactivating
panel unobscured before and after restoration. Confirm visibility, RAF and
changed pixels after return, rapid replacement, persistent cold/restart,
worker failure recovery and the shipped sheet control on the same setup.

Browser review now truncates a real sleep loop to 43 frames, withholds the
44th read callback until regeneration, waits for the last transaction to
commit and checks replay after reload. Previously the slow read disabled
writes for the entire suffix. A timeout after opening now ends the read
scan while permitting writes. A blocked open still falls back to memory.
A malformed worker reply also exercises one replacement and repeated
failure exercises poster fallback.

## Generation cost experiment

The camera uses procedural head rotation and facial weights. None of the
five embedded action clips plays in this path. The ordinary loader previously
allocated morph attributes before removing zero targets. The shared lighting
profile also disables frustum culling. In portrait mode the GLTFLoader now
skips action clips and meshes' entirely empty target lists before decoding.
This avoids requesting 38.6–56.2 MiB of nominal float arrays per load. That
number describes accessor lengths, not physical memory savings. Keep sparse
accessors, all actual geometry, the full joint hierarchy and corrective
expressions. The 61 matrix palette is only 3904 bytes before texture
padding. Remapping skin indices would endanger the joint hierarchy for
little benefit. The actor path is unchanged. This uses the original URL from
characterSource and does not assume any GLB hash. The reconstructed URLs
described in #679 at 9bf5a1aa have the same contract. No combined build
was tested.

An experiment dropping primitives whose bind-space maximum Y was below
0.76 reduced triangle submissions including shadows by only 5–10%. During
eight WebKit switches the middle two first-frame observations went from
266/282 to 249/266 ms. First draw still took 113–170 ms. This test rule
would be unsafe for future poses lifting the hands. It was discarded.
Removing shadows also changed lighting and left a 782 ms first draw in a
slow run. Keep the original lighting and never crop an accessory or collar
using a name or a fixed height. The 64 samples on each browser matched
the previous sample indices and rounded error measurements.

A temporary Wails v3 harness launched its own window and used its custom
scheme to serve the local synthetic BotAvatar fixture. There was no Bot
backend. The expected initial Appearance binding lookup was unavailable.
Synthetic changes supplied the outfits. Eight full-loader requests with
storage disabled showed 43–67 ms to fetch and parse, 4–9 ms to set up the
renderer, 66–108 ms for the first render call and 1–7 ms for copy/readback.
The render call includes shader and upload work. It does not separate GPU
execution from driver waits. Poster readiness after switching took 15–16 ms,
a rendered pose 165–232 ms and a changed sample 215–282 ms. Synthetic page
input gaps during switches reached 23 ms. The sampled WebContent peak was
267.6 MiB, dropping to about 187 MiB during the five seconds after unmount.
Neither persistent writes nor the 7.5 MiB visible loop explain that peak.

The first Wails trial skipping padding timed out of three consecutive
1.45 s outfit windows without a moving frame. The fourth took 1016 ms.
A second pass reached 150–266 ms on three uncached appearances. Later
native windows stopped receiving RAF and reported hidden. Exclude those
runs. There is no matched final Wails memory or cold-start acceptance.
On Chrome with persistence disabled, eight switches sampled every 150 ms
showed the largest renderer RSS fall from 321.3 to 309.6 MiB and from
212.0 to 199.9 MiB five seconds after removal. This small single-run
difference needs replication. Worker retirement does not guarantee prompt
allocator return. Neither measurement includes GPU process memory.

The previous 30 MiB budget was reduced to 8 MiB and the old database store
is discarded on upgrade. A complete loop plus eight isolated poses fit.
An older loop may be evicted and regenerated. In a Chrome profile the
012300 sequence at 6900 ms per step ended with 120 records and 3868 KiB
allocated under IndexedDB after shutdown. This is a footprint sample,
not cumulative writes or a filesystem quota. The final remount took 51 ms
and created no new worker. This single-loop cap trades cross-outfit
replay for a smaller footprint.

During concurrent Go checks one WebKit restart reread the GLB and observed
a 579 ms display gap and a 214 ms input timer gap. A separate instrumented
run took 346 ms on the 44th missing frame lookup, exceeding the storage
deadline and leaving 43 records. The following process found frame zero
but fetched the model at the end of that prefix. The exact cause of the
579 ms gap is unknown. Stop looking up missing frames after the first
miss in sequential playback. The next loaded run persisted 120 frames,
had no worker on restart and reached a first frame in 308/211 ms cold/warm.
Repeat with these optional diagnostics.

```sh
node script/portrait-timing.mjs probe chrome 'order=012300&ms=6900&memory'
node script/portrait-timing.mjs probe webkit 'order=01230123&ms=1200&nocache'
```

## Earlier 238c3127 cache results and remaining blockers

Keep this draft. A completed loop reopens without decoding a GLB. A new
outfit still pays for model loading and the first draw, and a partial
loop may hit that cost during playback.

The timing fixture serves the production BotAvatar bundle on loopback.
Two visible avatars share scan while a 500-row history scrolls. Repeated
digits unmount and remount the React tree. Browser runs restart the process
using the same temporary profile and origin. Each native run uses a new
nonpersistent WKWebView in an independent nonactivating panel. Its test-only
WebContent PID probe samples RSS every 20 ms. This excludes the host, GPU
and networking processes. It does not exercise the Wails scheme or a paired
phone. A synthetic input timer and native JS round trip approximate event
loop responsiveness. They do not measure physical keyboard latency.

The following 7.4 s samples are milliseconds from show to first canvas
frame / next changed image. The fixture checks a 40 px copy on animation
frames when the pose changes. It measures submitted pixels before display
composition. Poster decode in the cold rows took 19–42 ms. Interval
columns give the largest per-run p95 and worst observed changed-image
interval across all four samples, including the second remount.

| Engine | Cold | Remount | Restart | p95 | Worst |
| --- | --- | --- | --- | ---: | ---: |
| WKWebView | 402/460, 284/334 | 48/99, 50/100 | ephemeral | 67 | 138 |
| WebKit | 307/357 | 50/116 | 142/192 | 67 | 101 |
| Chrome | 365/432 | 50/117 | 65/131 | 67 | 117 |

Both browser restarts had zero workers and zero model requests. Each
native run requested one model and retired its worker before the remount.
The native first pass peaked at 193.7 MiB. Some runs overlapped other
checks. These local ranges are diagnostic, not acceptance thresholds.

In a final sequential run with other checks stopped, repeat the native
01230 command twice per path with ms=1600. Cold Sage reached a first
frame in 67–83 ms on sheets and 183 ms on the probe. The next changed
image took 117–133 versus 233–234 ms from mount. For the three new
costumes the first changed image took 49–66 versus 232–249 ms. The
sheet canvas can still carry the previous costume during a switch.
Returning to the partially cached Sage took 33 ms to a frame but
loaded the model again near the end of the sample. Peak WebContent RSS
increased from 195.1 to 256.5 MiB. Worst changed-image gaps after the
first frame were 100 and 68 ms respectively. Probe page timer gaps
stayed within 21 ms and native round trips within 5.3 ms. Earlier 1350 ms
runs under load reached 714 ms to a frame and 256.8 MiB on the probe.

Before caching, two native traces placed 107 and 180 ms inside the
worker's first render, with page timer intervals at most 22 ms. The first
render includes WebGL initialization work. Its cost cannot be equated
with a 125 ms UI freeze. A separate Playwright WebKit cold trace showed a
105 ms RAF gap and 89 ms timer gap before worker readiness. A native warm
99 ms RAF gap coincided with a maximum 21 ms timer interval and 3 ms
bridge round trip. The cause of the original 125 ms outlier is unresolved.

The first native timing attempts included an obscured panel, zero-frame
samples and a 2.5 s first frame. An early test also scrolled before the
section mounted. One early loop stopped at 119. An intermediate WebKit
post-restart remount recorded only one change. The revised clock wraps,
unsubscription is idempotent, reads have a deadline and the fixture records
tail time. The later WebKit restart and remount produced 144 and 146 changes.
The isolated stall has no proven single cause. Cache tests initially counted
all costumes as Sage and a forced WebGL failure reused an open database.
The new tests check the exact appearance and use fresh documents for denial.

Chrome and WebKit each sampled all eight poses for all four variants in
motion and quiet mode, plus a Sage sleep loop. The largest sampled Sage
error fell from 25.46 to 9.74. Other costumes remained within 2.67.
The databases held 474 and 470 frames respectively, including all 120
Sage sleep frames. Both exercised offscreen retirement, rapid replacement,
quiet breathing, Whale Girl's PNG, denied storage and forced WebGL failure.

## Initial probe before persistence

One paired run on macOS with Playwright 1.57.0 measured milliseconds from
mount through the first decoded poster and first canvas frame. The 3.5 s
window starts after script load. The last two columns measure page RAF gaps.

| Engine and path | Poster | First animated frame | Distinct frames | p95 ms | Max ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| Chrome 159 sheets | 19 | 77 | 68 | 17.4 | 24 |
| Chrome 159 worker | 19 | 235 | 67 | 17.5 | 18 |
| WebKit 26 sheets | 41 | 124 | 68 | 17 | 41 |
| WebKit 26 worker | 29 | 397 | 62 | 17 | 90 |

The initial main-thread implementation reached 86 ms gaps in Chrome and
169 ms in WebKit. An early worker transfer also produced a 260 ms Chrome
gap. The revised 2D transfer requests frequent readback. Cold loads vary
with concurrent work. WebKit outfit changes reached 96–125 ms gaps and a
950 ms first frame for Sakura Tea during local checks. Both engines used
one worker for the simultaneous portraits and zero history canvases.
These fixtures do not establish Wails worker support, native window latency,
resident GPU memory, typing performance or cross-machine reliability.

## Build sizes

| Local payload after cache changes | Baseline bytes | Probe bytes |
| --- | ---: | ---: |
| Listed asset files, excluding manifest | 65,433,707 | 49,493,477 |
| Built frontend | 74,532,050 | 59,264,635 |
| Ad-hoc macOS app, regular files excluding symlinks | 274,835,180 | 259,535,404 |

The second asset column counts retained files. It is not a new validated
pack version. The 32 WebPs total 15,940,230 bytes. Worker code adds about
665 KB. No DMG, release signing or native GUI acceptance was attempted.

Before cutover, validate real desktop and paired Web starts and switches,
resolve the WebKit spikes, recover or approve Sage's motion, then replace
the built-in pack contract and retire its sheet generation and assertions.
The Telegram and message-image tests need an independent WebP fixture.
Preserve the historical import validators and community PNG path.
