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
renderer, which can block the UI. Rendering failure leaves the poster.

The worker returns raw ImageData. IndexedDB stores only generated frames,
keyed by the built-in appearance, portrait source SHA-256, clip, frame
and recipe revision. Bump the revision for rendering changes. Writes
enforce a shared 480-frame budget (30 MiB of pixel payload per origin,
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

## Local cache results and remaining blockers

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
