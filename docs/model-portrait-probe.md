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

A six-second loop samples 120 poses at 20 fps. Reduced motion holds frame 60
and preserves the 4.8 s breath. Each group allows one outstanding render.
The shared FIFO holds at most 120 128-square RGBA frames (7.5 MiB of pixels,
excluding model, textures, browser and GPU overhead). Removing the last
consumer stops the frame clock immediately. A one-shot 250 ms grace period
allows the next visible row to reuse the renderer. Outfit changes invalidate
the entire session. Terminating the worker releases its realm and context.
Returned bitmaps are closed on eviction or disposal. If worker setup fails,
one document-local renderer is tried, with the same main-thread cost as the
first experiment. Rendering failure leaves the poster.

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
make build
BOT_MODEL_PORTRAIT_PROBE=1 make build
```

Record each build before the next one replaces it. Vite copies the listed
resources into frontend/dist. main.go embeds that directory in the executable.
The local macOS build also copies the pack manifest into Resources.

The browser writes motion and quiet comparison sheets to
`output/playwright/portraits/`. Each pair shows the shipped frame above the
live result at the same sample index. Columns follow companion, think, scan,
focus, waiting, listen, delight and dreaming. The script reports mean absolute
premultiplied RGB difference on a 0–255 scale. These are sampled pixels, not
a perceptual score or a full-loop equivalence test.

## Local observations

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
gap. The current 2D transfer requests frequent readback. Cold loads vary
with concurrent work. WebKit outfit changes reached 96–125 ms gaps and a
950 ms first frame for Sakura Tea during local checks. Both engines used
one worker for the simultaneous portraits and zero history canvases.
These fixtures do not establish Wails worker support, native window latency,
resident GPU memory, typing performance or cross-machine reliability.

| Local payload | Baseline bytes | Probe bytes |
| --- | ---: | ---: |
| Listed asset files, excluding manifest | 65,433,707 | 49,493,477 |
| Built frontend | 74,532,050 | 59,262,416 |
| Ad-hoc macOS app, regular files excluding symlinks | 274,835,180 | 259,535,404 |

The second asset column counts retained files. It is not a new validated
pack version. The 32 WebPs total 15,940,230 bytes. Worker code adds about
665 KB. No DMG, release signing or native GUI acceptance was attempted.

Before cutover, validate real desktop and paired Web starts and switches,
resolve the WebKit spikes, recover or approve Sage's motion, then replace
the built-in pack contract and retire its sheet generation and assertions.
The Telegram and message-image tests need an independent WebP fixture.
Preserve the historical import validators and community PNG path.
