# Caelis · Star Witch

[Editable Blender scene](star-witch.blend) · [Finished model](../../../frontend/public/models/caelis-star-witch-v1.glb) · [Portraits](../../../frontend/public/portraits/caelis-star-witch-v1) · [Source and license](../../../frontend/public/models/caelis-SOURCES.md)

Compare the [concept sheets](design/README.md) with these **renders of the shipped-format GLB**.
The obliques include one construction view with the lower locks temporarily hidden.
The production hair stays intact.

![Front, back and both sides](review/turnaround.png)

[Obliques and back construction](review/quarters.png) · [Details](review/details.png) · [Desktop sizes](review/desktop.png) · [Action poses](review/motion.png) · [Interrupted actions](review/transitions.png)

![Idle, drowsy, sleeping, waking and working](review/night.png)

## View the model offline

From the repository root with the project Node version and locked dependencies,
build a self-contained HTML viewer. It checks the three embedded GLBs against
the manifest and includes their license notices.

```sh
source script/env.sh
mkdir -p .cache/art/witch
node art/caelis/star-witch/viewer/build.mjs .cache/art/witch/Star-Witch.html
```

Open the file in a browser with WebGL 2. The viewer needs no server or
network. Drag to orbit or use the arrow keys and Home on the stage. The
illustration controls can hide the lower hair, zoom in, pause or switch
outfits on the same pose. Its 32-second demonstration uses the live rig
and a simulated clock. It skips the three-minute idle wait, plays the
15-second onset at normal speed and never changes the desktop preference.

## Construction

The [sage dress scene](../shipped-sage-dress.blend) with the [hand fit](../fit_hands.py) supplies the fitted body,
face, expression targets, hair and rig. The two costumes share the same 61
joint bind pose and all five baked clips. The deflected hat, rolled brim,
crescent bow, hanging star, asymmetrical pins, blouse, gathered sleeves,
flares, lace and boot profiles are geometry. [Skirt](night-sky.svg) and
[sleeve](sleeve.svg) prints wrap to the rear and underside respectively.
The scene packs both raster maps. The artist can open it directly without
external libraries or scripts.

To regenerate the editable scene from the sage model, start at the repository
root. **This overwrites star-witch.blend**, including any direct edits.
Skip this step when exporting a manually edited scene. These commands use
Blender 5.2.1 and librsvg 2.60.0.

```sh
d=art/caelis/star-witch
for print in night-sky sleeve; do
  rsvg-convert "$d/$print.svg" -o "$d/$print.png"
done
master="$(mktemp -d)/shipped-sage-dress.blend"
blender -b --factory-startup --disable-autoexec art/caelis/shipped-sage-dress.blend \
  --python-exit-code 1 --python art/caelis/fit_hands.py -- "$master"
blender -b --factory-startup --disable-autoexec "$master" \
  --python-exit-code 1 --python "$d/make-outfit.py"
```

## Re-export and verify

Use the project Node version and locked dependencies. The export keeps UVs
on garments and accessories only. Extra UV seams split vertices on the
reference face. The second pass recovers expression and view targets.

```sh
source script/env.sh
d=art/caelis/star-witch
out=.cache/art/witch
mkdir -p "$out"
scene="$d/star-witch.blend"
blender -b --factory-startup --disable-autoexec "$scene" --python-exit-code 1 --python art/caelis/check-body.py
blender -b --factory-startup --disable-autoexec "$scene" --python-exit-code 1 --python art/tools/export_glb.py -- "$out/base.glb" --caelis-base --costume-uv
blender -b --factory-startup --disable-autoexec "$scene" --python-exit-code 1 --python art/tools/export_face.py -- "$out/base.glb" "$out/face.glb"
node art/tools/finish-glb.mjs "$out/face.glb" "$out/finished.glb"
cmp "$out/finished.glb" frontend/public/models/caelis-star-witch-v1.glb
node --test script/night-rest.test.mjs
node script/asset-pack.mjs verify
```

The browser checks use Playwright and an installed Chromium. Set
`PLAYWRIGHT_MODULE` to the absolute path of Playwright's `index.mjs`
if installed separately and `CHROME_CHANNEL=chrome` for an installed Chrome.
No bridge or model service is contacted. Run the following checks in Bash after
comparing the exports. They read the checked-in GLBs and write only to the
specified folders. The two action sheets are `witch-standard/motion.png`
and `witch-transitions/motion.png`.

```sh
node "$d/render.mjs" plates "$out/plates"
node "$d/render.mjs" portraits "$out/portraits"
master="$(mktemp -d)/shipped-sage-dress.blend"
blender -b --factory-startup --disable-autoexec art/caelis/shipped-sage-dress.blend \
  --python-exit-code 1 --python art/caelis/fit_hands.py -- "$master"
for suite in standard transitions; do
  for variant in witch sage; do
    file="$scene"
    model=frontend/public/models/caelis-star-witch-v1.glb
    flags=()
    run="$out/$variant-$suite"
    if [ "$suite" = transitions ]; then flags+=(--transitions); fi
    if [ "$variant" = sage ]; then
      file="$master"
      model=frontend/public/models/caelis-garden-outfit-v3.glb
      flags+=(--sage)
    fi
    node "$d/render.mjs" motion "$run" "${flags[@]}"
    blender -b --factory-startup --disable-autoexec "$file" --python-exit-code 1 \
      --python "$d/measure-fit.py" -- "$run/frames.json" "$run/contact.json"
    blender -b --factory-startup --disable-autoexec --python-exit-code 1 \
      --python art/caelis/check-hands.py -- "$model" "$run/frames.json"
    if [ "$variant" = sage ]; then flags+=(--cuff-control); fi
    node "$d/render.mjs" sleeves "$run" "${flags[@]}"
  done
done
for engine in chrome webkit; do
  for caseName in clock settings cycles rest quiet masks masks-quiet stale failure corrupt cold; do
    node script/night-rest-browser.mjs "$caseName" "$out/$engine-$caseName" "$engine"
  done
done
node script/night-rest-browser.mjs travel "$out/chrome-travel" chrome
# Optional wall-time samples, about 207 seconds each.
for mode in realtime realtime-quiet; do
  node script/night-rest-browser.mjs "$mode" "$out/chrome-$mode" chrome
  node script/night-rest-browser.mjs "$mode" "$out/webkit-$mode" webkit
done
```

For revised assets, review the new GLB and portraits together, then refresh the
[official manifest](../../../resources/character-pack.json) and hashes as a unit.
Atlas encoding and type on review sheets can vary by browser and platform.

## Interpreting the probes

- The motion run drives the app's actor and desktop projection at 30 Hz
  through 32 staged episodes (3,735 frames). A further 12 [transition
  sequences](transitions.js) cover 3,720 frames of interruptions, including
  a drag mid-stretch and a request during a nap. The transition runs keep
  the same actor and spring state throughout each sequence.
  The probe measures deformed mesh bounds
  against the original foot anchor and records all joint transforms. The
  skinning probe applies these matrices to Blender vertices and checks
  mesh pairs, including the lower hair, cuffs and sock frills. Both outfits
  need clearance in the downturned glance, the relaxed hand and the trailing
  leg. These corrections live in the shared pose code. The Sage and
  Star Witch GLBs share the [hand fit](../fit_hands.py). During animation,
  the original blouse
  receives up to 0.012 units of normal offset at the underarm seams. The
  motion run records the actual adjusted vertices for the fit check.
  Keep `wrists.json` alongside each take's `frames.json`. This sidecar
  contains sparse bind offsets and two weights per frame. The Blender
  checks apply the offsets before skinning, matching the visible arm.
- Move the pointer just outside the face and then onto it. At 180 × 240
  points, the amber iris and star should shift together by at most about
  1.6 points horizontally and 1 point vertically before the head follows.
  Check the upper edge during focus, the return to centre, both profiles
  and a slow blink. Looking away, closing the eyes and reducing motion
  should leave no residual gaze. The tests in `script/night-rest.test.mjs`
  use the real meshes and the existing desktop context stream.
- A bent elbow can touch the inside of the sleeve. The separate visibility
  check marks arm skin in bind coordinates, verifies a positive control
  with clothing hidden, then checks six views at 315 × 420 every sixth frame
  (every second frame in transitions) plus selected poses and endpoints.
  With multisampling, centroid interpolation keeps the bind position inside
  the covered triangle. At a fingertip the pixel center can fall outside a
  narrow triangle and extrapolate back into the arm. Across all 15,408
  sampled projections per outfit the test requires zero exposed arm pixels
  for Star Witch. On the original dress, `--sage` alone will report visible
  wrist skin through the open cuffs. The optional `--cuff-control` test
  temporarily covers exactly those openings with the rim coordinates
  exported by the Blender fit check. It uses the same skin marker and
  requires zero exposed pixels. Those disks are never added to the product.
  Sampling cannot prove clearance under every possible combination of poses.
- Eight 128 px portrait atlases cover 960 frames. Each frame checks every
  posed accessory vertex against the circular chat mask. The tightest v1
  margin is about 1.85 px on the waiting clip.
- The browser cases isolate local wall time, visible time, network responses
  and native events. They keep the actual renderer, WebGL, textures, CSS,
  settings selector and hit masks. The travel case changes only the Chrome
  page's time zone at a fixed instant. The 12-cycle test counts live texture
  and buffer handles. The mask tests check visible pixels against the last
  published mask so a still or intervening breath frame stays interactive.
- Real-time cases set a late-night time zone on a fresh browser page and
  leave system preferences, time and native browser scheduling alone.
  They observe the 180-second wait, 15-second onset and 12 seconds asleep.
  Callback duration includes WebGL waits. These measurements do not give
  power consumption, memory in bytes or native application performance.
