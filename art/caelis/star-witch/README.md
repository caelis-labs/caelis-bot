# Caelis · Star Witch

[Editable Blender scene](star-witch.blend) · [Finished model](../../../frontend/public/models/caelis-star-witch-v1.glb) · [Portraits](../../../frontend/public/portraits/caelis-star-witch-v1) · [Source and license](../../../frontend/public/models/caelis-SOURCES.md)

Compare the [concept sheets](design/README.md) with these **renders of the shipped-format GLB**.
The obliques include one construction view with the lower locks temporarily hidden.
The production hair stays intact.

![Front, back and both sides](review/turnaround.png)

[Obliques and back construction](review/quarters.png) · [Details](review/details.png) · [Desktop sizes](review/desktop.png) · [Action poses](review/motion.png)

![Idle, drowsy, sleeping, waking and working](review/night.png)

## Construction

The [sage dress scene](../shipped-sage-dress.blend) supplies the fitted body,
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
blender -b --factory-startup --disable-autoexec art/caelis/shipped-sage-dress.blend \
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
No bridge or model service is contacted. Run the following after the export
comparison. They read the checked-in GLBs and write to the specified folders.

```sh
node "$d/render.mjs" plates "$out/plates"
node "$d/render.mjs" portraits "$out/portraits"
node "$d/render.mjs" motion "$out/witch"
node "$d/render.mjs" sleeves "$out/witch"
node "$d/render.mjs" motion "$out/sage" --sage
for variant in witch sage; do
  file="$scene"
  if [ "$variant" = sage ]; then file=art/caelis/shipped-sage-dress.blend; fi
  blender -b --factory-startup --disable-autoexec "$file" --python-exit-code 1 \
    --python "$d/measure-fit.py" -- "$out/$variant/frames.json" "$out/$variant/contact.json"
done
for engine in chrome webkit; do
  for caseName in clock settings cycles rest quiet stale failure corrupt cold; do
    node script/night-rest-browser.mjs "$caseName" "$out/$engine-$caseName" "$engine"
  done
done
```

For revised assets, review the new GLB and portraits together, then refresh the
[official manifest](../../../resources/character-pack.json) and hashes as a unit.
Atlas encoding and type on review sheets can vary by browser and platform.

## Interpreting the probes

- The motion run drives the app's actor and desktop projection at 30 Hz
  through 32 staged episodes (3,735 frames). It measures deformed mesh bounds
  against the original foot anchor and records all joint transforms. The
  skinning probe applies these matrices to Blender vertices and checks
  mesh pairs, including the lower hair, cuffs and sock frills. Both outfits
  need clearance in the downturned glance, the relaxed hand and the trailing
  leg. These corrections live in the shared pose code. The sage GLB is unchanged.
- A bent elbow can touch the inside of the sleeve. The separate visibility
  check marks arm skin in bind coordinates, verifies a positive control
  with clothing hidden, then checks six views at 315 × 420 every sixth frame
  plus the selected poses and endpoints. It requires zero exposed arm pixels
  for Star Witch. The same strict test will flag visible wrists through the
  original open sage cuffs. Use its optional `--sage` output for comparison.
  Sampling does not prove clearance under every possible combination of poses.
- Eight 128 px portrait atlases cover 960 frames. Each frame checks every
  posed accessory vertex against the circular chat mask. The tightest v1
  margin is about 1.85 px on the waiting clip.
- The browser cases isolate local wall time, visible time, network responses
  and native events. They keep the actual renderer, WebGL, textures, CSS,
  settings selector and hit masks. The 12-cycle test counts live texture and
  buffer handles. These counts and synthetic frame rates do not measure
  power, memory in bytes or native runtime performance.
