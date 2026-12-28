# Model-backed chat portraits

The built-in 0.8.0 pack uses contract v8. Only four neutral PNGs and the
existing models supply the Caelis chat portraits. The normal renderer now
owns this path. No build flag, second model payload or installation job.

## Paths and lifetime

Desktop History and WebApp → ContextWindow → History both use Panel,
WorkingMessage and BotAvatar. Only live rows, pending prompts and the brief
completion edge request motion. PortraitAvatar owns the canvas. Native appearance selection, explicit PNG overrides,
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
to a replacement group. Worker setup or draw failure permits one shared
replacement per outfit session, then leaves the poster. Never create a
document WebGL renderer. The worker deadline is five seconds per attempt.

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
rows. It compares rendered samples with the neutral posters.

```sh
node script/asset-pack.mjs verify
for engine in chrome webkit; do
  node script/portrait-browser.mjs "$engine"
done
export PORTRAIT_NATIVE="$(mktemp -d)/native"
clang -fobjc-arc -framework Cocoa -framework WebKit script/portrait-native.m -o "$PORTRAIT_NATIVE"
for engine in native webkit chrome; do
  node script/portrait-timing.mjs "$engine" 'ms=1350&order=01230' 2
  node script/portrait-timing.mjs "$engine" 'ms=7400&order=00' 2
done
make build
```

Vite copies the listed
resources into frontend/dist. main.go embeds that directory in the executable.
The local macOS build also copies the pack manifest into Resources.

The browser writes motion, quiet and Sage sleep comparison sheets to
`output/playwright/portraits/`. Each pair shows the neutral PNG above the
live result. Columns follow companion, think, scan,
focus, waiting, listen, delight and dreaming. The script reports mean absolute
premultiplied RGB difference on a 0–255 scale. These are sampled pixels, not
a perceptual score or a full-loop equivalence test.

## Native cutover evidence

A standalone Wails v3 nonactivating panel served the real BotAvatar with
synthetic appearance events, two animated rows and 500 still rows. The
original helper called AppKit orderFront after ordering out. Even unlocked,
on the active Space with a screen, the panel stayed occluded. Switching to
the panel's Wails Hide and Show methods restored native exposure and page
visibility. The worker retired while hidden. After return, first and next
changed poses took 165/215 ms at b4407174 and 161/211 ms on the v8 path.
No activation or keyboard focus was observed. The intentional hidden
interval is excluded from visible playback comparisons.

| Eight cache-disabled switches, ms | v7 sheets | v8 model |
| --- | ---: | ---: |
| Poster ready median | 21.5 | 22 |
| First changed sample median | 56 | 256.5 |
| Worst interval during playback | 101 | 67 |
| Maximum synthetic input timer gap | 23 | 29 |
| WebContent peak MiB | 196 | 209.6 |

The sheet canvas may retain an outgoing frame during crossfade. A v8
switch always remounts the canvas. The v8 poses arrived in 149–249 ms.
These are RAF samples before composition, not physical display or keyboard
measurements. This is a fixture, not a paired product session.

At b4407174, a 120-frame loop took 200/250 ms for first pose/change and
50/100 ms on process restart with 120 hits and zero workers. A 31-frame
prefix regenerated the missing 89. Rapid changes settled in 151/167 ms.
A malformed reply recovered in 250 ms. Dropping a draw request delayed
motion to 5283 ms, with a poster and 22 ms input gaps. Denying worker
creation blocked input for 83–100 ms in the document fallback. Removed
that fallback. In the final denial test the two visible rows shared two
attempts total and retained the poster with a 22 ms input gap.

## Earlier failures and controls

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
This was the original failed restore before correcting the test panel above.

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
node script/portrait-timing.mjs chrome 'order=012300&ms=6900&memory'
node script/portrait-timing.mjs webkit 'order=01230123&ms=1200&nocache'
```

The first concurrent WebKit restart gap and the 214 ms trimmed Wails
interval remain outliers with no established cause. Keep the raw timings
when repeating these checks. Compare visible playback separately from
the first changed sample, intentional hiding and injected failures.

## Distribution and subsequent model changes

On the v8 checkout the ad-hoc app measured 259,492,560 bytes (regular
files, excluding symlinks) against 274,835,180. The frontend measured
59,245,375 against 74,532,050. The embedded executable contained all
five posters and none of the 32 old sheet payloads. The copied manifest
matched the source. The v8 pack has 19 files totaling 49,493,379 bytes.

An isolated encoder check used the distribution function and wardrobe
encoder from #679 at 88418957 with this branch's manifest validation.
Emission and reuse both counted 20 pieces at 33,741,145 bytes. Repeating
with #680 c3f96518 models, posters, notice and source hashes projected into
v8 gave 33,741,316 bytes. These are encoder checks, not combined app builds.

When integrating, retain the newer outfit URLs, model hashes, poster paths
and attribution. Apply the v8 shape to each portrait. Keep the shared
encoder's distribution and verify-dist checks, drop its obsolete probe
option and use the same loader URLs. Never reinstate the removed sheet
files. Refresh the recipe key if rendering changes independently of the
GLB. Repeat the browser tests and native pet/chat switches together after
integration.
