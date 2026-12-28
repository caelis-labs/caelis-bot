# Caelis · Berry Winter

[Blender scene](berry-winter.blend) · [Runtime GLB](../../../frontend/public/models/caelis-berry-winter-v1.glb) · [Poster](../../../frontend/public/portraits/caelis-berry-winter-v1) · [Concept art](design/README.md) · [Asset notice](../../../frontend/public/models/caelis-SOURCES.md)

Select **莓果冬日** or **Berry Winter** under Appearance. A change of hour or
time zone leaves the selection alone. The camera rotates around the actual
GLB for these views. Only the labeled construction view hides the lower locks.

![Front, back, left and right](review/turnaround.png)

[Three-quarter views and back closure](review/quarters.png) · [Textiles and fastenings](review/details.png) · [Light and dark at 128, 160 and 240 px](review/desktop.png) · [Circular portraits](review/portraits.png) · [Hand and cuff close-ups](review/hands.png) · [32 motions](review/motion.png) · [12 interruptions](review/transitions.png)

![Idle, drowsy, asleep, waking and working](review/night.png)

## Construction

The [Sage Dress scene](../shipped-sage-dress.blend) with the [hand fit](../fit_hands.py) supplies the fitted body,
head, hair, 61-joint skeleton, facial targets and five clips. The sweater and
dress are recut on its weighted panels. Keep the original scalp and temples
when fitting the asymmetric bow. The hidden clip pad anchors it against the hair.

- The check runs through 16 repeats over the measured hem arc. A UV seam
  at the middle of the back keeps the checks continuous around the folds.
  Rows follow the average length of the flared panels. Each embroidered berry
  takes positions, normals and weights from the same four neighboring skirt
  vertices, including over the folds.
- The knit gathers behind a burgundy welt. Slice each fitted wrist 17 mm
  behind the joint to find its offset and half widths. The ribbing tapers
  from the circular gather to this oval, then folds 24 mm into the sleeve.
  The lining meets the wrist below the lip. Only the cuff follows forearm
  twist so that the large cables hold their shape when the palm turns.
  Fine stitches stay quieter than the broad cable pattern at desktop size.
- The rolled shearling and sock blend
  between foot and lower leg near the ankle. The returning edge of each sock
  keeps the open ribbing from exposing the calf during a forward swing.
- The satin bow, holly, collar, belt, back closure, laces and soles are separate
  editable pieces. Three raster maps are packed into the scene. Their vector
  originals live alongside it. The product only reads the finished assets.

## Rebuild

Run from the repository root in Bash with the locked Node dependencies,
Blender 5.2.1 and librsvg 2.60.0. This rebuilds in a fresh folder so an
artist's edits to the checked-in scene stay intact.

```sh
source script/env.sh
d=art/caelis/berry-winter
out=$(mktemp -d)
mkdir "$out/scene"
cp "$d"/*.py "$d"/*.svg "$out/scene/"
for print in tartan knit floss; do
  rsvg-convert "$out/scene/$print.svg" -o "$out/scene/$print.png"
done
master="$out/shipped-sage-dress.blend"
blender -b --factory-startup --disable-autoexec art/caelis/shipped-sage-dress.blend \
  --python-exit-code 1 --python art/caelis/fit_hands.py -- "$master"
blender -b --factory-startup --disable-autoexec "$master" \
  --python-exit-code 1 --python "$out/scene/make-outfit.py"
scene="$out/scene/berry-winter.blend"
```

To export an edited scene directly, set `scene="$d/berry-winter.blend"` and
use a fresh `out` folder. The final comparison expects the unchanged v1 source.

```sh
blender -b --factory-startup --disable-autoexec "$scene" \
  --python-exit-code 1 --python art/caelis/check-body.py
blender -b --factory-startup --disable-autoexec "$scene" \
  --python-exit-code 1 --python art/tools/export_glb.py \
  -- "$out/base.glb" --caelis-base --costume-uv
blender -b --factory-startup --disable-autoexec "$scene" \
  --python-exit-code 1 --python art/tools/export_face.py \
  -- "$out/base.glb" "$out/face.glb"
node art/tools/finish-glb.mjs "$out/face.glb" "$out/finished.glb"
cmp "$out/finished.glb" frontend/public/models/caelis-berry-winter-v1.glb
```

## Review

The [shared renderer](../star-witch/render.mjs) reads the GLB under
`frontend/public/models`. Use the same scene revision for the Blender audit.
Point `PLAYWRIGHT_MODULE` at a local Playwright module if needed. The original
review used Playwright 1.57.0 and the installed Chrome channel on macOS.
Image encoding, text and antialiasing can differ across browsers.

```sh
export CHROME_CHANNEL=chrome
probe=art/caelis/star-witch
node "$probe/render.mjs" plates "$out/plates" --berry
node "$probe/render.mjs" portraits "$out/portraits" --berry
for suite in standard transitions; do
  run="$out/$suite"
  flags=(--berry)
  if [ "$suite" = transitions ]; then flags+=(--transitions); fi
  node "$probe/render.mjs" motion "$run" "${flags[@]}"
  blender -b --factory-startup --disable-autoexec "$scene" --python-exit-code 1 \
    --python "$probe/measure-fit.py" -- "$run/frames.json" "$run/contact.json"
  blender -b --factory-startup --disable-autoexec --python-exit-code 1 \
    --python art/caelis/check-hands.py -- "frontend/public/models/caelis-berry-winter-v1.glb" "$run/frames.json"
  node "$probe/render.mjs" sleeves "$run" "${flags[@]}"
  node "$probe/render.mjs" boots "$run" "${flags[@]}"
done
node "$d/review.mjs" "$out" "$out/boards"
node --test --test-name-pattern='working near a moving pointer|standing feedback|greeting, invitation|interrupting the paper|Caelis glances|Caelis eye layers' script/night-rest.test.mjs
node script/asset-pack.mjs verify
```

- The production actor runs at 30 Hz for 3,735 action frames and 3,720
  transition frames. Check bounds against the desktop camera, then use
  the exported bone transforms to test mesh contacts. A bent elbow can
  touch the sleeve interior. Cuff facings and the folded socks join the
  skin deliberately.
- [Check both hands](../check-hands.py) with the finished GLB and the
  recorded matrices. Keep the matching `wrists.json` next to `frames.json`
  for both Blender checks. On each frame, the test skins the actual indexed
  triangles from the covered wrist to the fingertips and checks for
  intersections between triangles that share no vertex. It also follows
  37 closed cross sections per arm in 5 mm steps from the wrist to 180 mm
  towards the elbow. Each loop must retain over 87% of its bind area
  after skinning. In the open left hand at ask frame 44, the loop 25 mm
  behind the wrist retains about 96%. Check the two blends separately.
  The correction depends on the actual twist and vanishes at zero turn.
- Read the palm direction from wrist to middle knuckle crossed with
  little to index knuckle, reversing the sign on the right. Verify that
  the four fingers curl towards that normal in `softGrip`. The open palm
  faces the viewer at wave frame 31 and turns up at ask frame 44.
  Check that both thumbs rise at celebration frame 25 and that the palm
  turns continuously when a drag interrupts the plane or the wave.
  Look up into the raised cuff at 67° in `ask` frame 44 and `plane_play`
  frame 60. Check for an open rolled lip and a narrow recessed shadow.
  The [close-up renderer](hands.js) replays the same inputs, verifies the
  joint transforms against the two motion logs, then holds the pose while
  moving a second camera. The small front views use the desktop camera.
- In `wake-work` and `work-turn`, inspect the right fingertips and the
  top of the cuff under the moving jaw. The shared test samples skinned
  vertices with view morphs for each installed Caelis outfit. The relaxed
  thinking hand follows the nod after wrist smoothing. No skeleton or
  clip conversion is needed for another outfit on this rig.
- Two separate visibility runs mark arm skin and skin below the sock
  binding (bind height 0.29). Each has a garment-hidden positive control
  per episode. Each tests six views on every frame, 44,730 projections
  per run. An exposed pixel fails the run. These samples cannot cover
  arbitrary user input or every camera angle.
- The eight expressions contain 960 poses. Only poster.png ships. The tightest measured clearance
  from the circular portrait edge to the holly accessory is 6.75 px at
  128 px, in `scan`. The contact sheet also decodes actual tiles at 40 and
  32 px against both backgrounds.
- For selection, interrupted loads, mask coverage, resource counts and
  sleep transitions, run the [browser cases](../star-witch/README.md)
  in Chrome and WebKit. Use `script/web-appearance-browser.cjs` only with
  the synthetic paired Web fixture. Refresh the model digest, portrait
  source digest, poster and all eight clip hashes together when publishing
  a revised pack.
