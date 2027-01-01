# Character studio

Caelis in the sage dress is the default. Choose a costume, Ne10 or Whale Girl in **Settings → Appearance → Character and outfit**.
The [built-in manifest](../resources/character-pack.json) pins their finished assets.
Application builds use these files directly. Blender 5.2.1 is used for authoring.

Project-owned character assets, rigs, props, authoring scripts and bundled own
content are licensed under [MITNC-1.0](../LICENSE) (`LicenseRef-MITNC-1.0`).
As an exception, Whale Girl retains [CC BY-NC-SA 4.0](whale-girl/LICENSE.md)
and its original concept/adaptation attributions. Third-party references keep
their original terms; see [ASSET-LICENSE.md](../ASSET-LICENSE.md).

| Asset | Editable source and dependencies |
| --- | --- |
| Caelis, sage dress | [Editable garment](caelis/sage/sage.blend), [shared stock body](caelis/shipped-sage-dress.blend), [shared hand fit](caelis/fit_hands.py), [interaction poses](caelis/interaction-poses.json), [source notice](../frontend/public/models/caelis-SOURCES.md). The [shared sculpt](caelis/sage-dress.blend) also supplies the Whale Girl generator. |
| Caelis, Star Witch | [Editable scene](caelis/star-witch/star-witch.blend), [design and finished renders](caelis/star-witch/README.md), [generator](caelis/star-witch/make-outfit.py), [source notice](../frontend/public/models/caelis-SOURCES.md). |
| Caelis, Berry Winter | [Editable scene](caelis/berry-winter/berry-winter.blend), [design and finished renders](caelis/berry-winter/README.md), [generator](caelis/berry-winter/make-outfit.py), [source notice](../frontend/public/models/caelis-SOURCES.md). |
| Caelis, Sakura Tea | [Editable scene](caelis/sakura-tea/sakura-tea.blend), [design and finished renders](caelis/sakura-tea/README.md), [generator](caelis/sakura-tea/make-outfit.py), [source notice](../frontend/public/models/caelis-SOURCES.md). |
| Ne10, Prism and Sailor | [Shared rig, performance and editable parts](ne10/ne10.blend), [authoring and export](ne10/README.md), [source notice](../frontend/public/models/ne10-SOURCES.md). |
| Whale Girl, maid outfit (1.39.0) | [Shipped model](whale-girl/whale-girl.blend), [generator](whale-girl/model.py), [body clay](whale-girl/studies/body-clay-v1.blend), [reusable 1.18 face](whale-girl/reference/face-baseline-1.18.blend), [preview](whale-girl/preview.png), [attribution and license](whale-girl/LICENSE.md). |
| Reusable skeletons | [Caelis 61-bone FK](rigs/caelis-humanoid-fk.blend), [22-bone rest](rigs/humanoid-rest.blend), [25- and 198-bone rest hierarchies](rigs/q-rest.blend). These libraries contain armatures only. The Q hierarchies reflect Blender Rigify Basic Human proportions. An earlier study used Julien Kaspar’s CC0 Body Female – Stylized mesh from Blender Human Base Meshes 1.4.1. |
| Paper plane and branding | [Paper plane source](props/paper-plane.blend), [transparent avatar](brand/avatar-transparent.png) and [icon master](brand/app-icon-1024.png). Run `bash art/tools/prepare-brand-icons.sh` on macOS for the icon set. |

## Re-export

For Ne10, follow the [collection and export guide](ne10/README.md).

### Caelis

Run from the repository root with Blender 5.2.1. The four editable outfit
files contain garment and accessory geometry, weights, binding metadata and
materials. Edit the shared body, rig, hair, face and actions once in
`caelis/shipped-sage-dress.blend`. Keep that stock unfitted for Whale Girl.
For these four outfits, only `compose()` in [wardrobe.py](caelis/wardrobe.py)
calls [hand fitting](caelis/fit_hands.py). Both export and recut go through
it once per fresh stock copy. Never save a fitted preview over the stock or
run the fit a second time. Composition also checks weighted joint names. Keep the
`caelisLayer` tag (clothing or accessories) and armature modifier when
editing a piece. For edits against a live body use the generated preview,
then run the same Blender script with `-- detach /tmp/edited-outfit.blend`
on that preview and review the garment before replacing the source.
Do not commit composed previews. A stock change requires re-exporting all
four finished variants. Recut wrist-dependent parts if the fit changes.
The optional cutters use the composed Sage panels as patterns. Normal
exports use each saved garment directly and preserve hand edits.

Ship the fitted GLBs together with the [pose solver](../frontend/src/character/near-gesture.ts).
The fitted `desktopPetHandGestures.space` is `forearm`. Targets are rotations
relative to the local hand bind. The solver distributes the turn after the
standing and running poses are composed, before reading the plane anchor.
Existing assets without that marker keep their original gesture space.
When editing the bind mesh or authored hand poses, rebuild each fitted
outfit from its unfitted source. The [runtime corrections](../frontend/src/character/skin-correctives.ts)
derive wrist offsets from the existing twist weights. The iris gradient and
star reflections share a small displacement along the face. Keep these layer
names and relative morphs intact. Neither adjustment needs new joints or
changes the distributed GLBs. Check the result with
[check-hands.py](caelis/check-hands.py) and the [eye and pose tests](../script/night-rest.test.mjs).

Use the loop below for unchanged-source round trips. For an intentional
revision, review all affected exports before replacing finished assets.
Give changed GLBs new versioned filenames and bump the pack version in
[character-pack.json](../resources/character-pack.json). Update each
variant’s `model`, the corresponding `files[].path` and full-file SHA-256.
Regenerate affected portraits from that GLB and update their entries and
`portrait.sourceSHA256`. Verify with `node script/asset-pack.mjs verify`
and `make build`. The build regenerates the shared data and deltas.

Running the Whale Girl generator replaces its editable scene.

```sh
mkdir -p .cache/art
for name in sage star-witch berry-winter sakura-tea; do
  bash art/caelis/export.sh "$name" || exit 1
  file=$(echo .cache/art/"$name"/caelis-*.glb)
  cmp "$file" "frontend/public/models/$(basename "$file")" || exit 1
done

# Regenerate the editable Whale Girl scene from the shared inputs and scripts.
blender -b --factory-startup --disable-autoexec --python-exit-code 1 --python art/whale-girl/model.py
blender -b --disable-autoexec art/whale-girl/whale-girl.blend --python-exit-code 1 --python art/whale-girl/check-body.py
blender -b --disable-autoexec art/whale-girl/whale-girl.blend --python-exit-code 1 --python art/tools/export_glb.py -- .cache/art/whale-girl.glb
node art/whale-girl/viewer/build.mjs .cache/art/whale-girl.html

# With Playwright and Chromium available, render the exported GLB offline.
node art/whale-girl/render.mjs .cache/art/proof .cache/art/whale-girl.glb
```

The [turnaround](whale-girl/review/turnaround.png) and [desktop comparison](whale-girl/review/desktop.png)
show the 1.37.0 and 1.38.0 GLBs under the same lighting at idle time zero.
For an external Playwright installation set `PLAYWRIGHT_MODULE` to its module
entry point and optionally `CHROME_CHANNEL=chrome` to use installed Chrome.
The proof script uses the Bot lighting profile and the first idle frame.
Compare the fixed-scale front, back and sides, then check `pet.png` at
180 × 240 with the host's bounds fit. After review, copy `preview.png` into
`art/whale-girl/` and `poster.png` into the corresponding portrait directory,
and update the model, poster and notice hashes in the built-in manifest.

[Motion authoring](whale-girl/motion.py) fits the figure and stocking weights to the
final knee pivots. The host selects occasional idle clips using the variant's
quiet intervals. [Meal](whale-girl/meal.py) binds the bowl to the fitted hand.
Its neutral shape stays inside the palm. Only the rice clip unfolds it and
removes a bite. Dragging plays a suspended loop.

The 9.6 s base contains two breaths with holds. Each extra idle action plays
once after its own randomized amount of quiet time in the manifest. The
turn toward the flukes takes 4.3 s, the meal takes 6.7 s and the nap takes
13.5 s. The nap is local animation only. The separate closed-eye loop still
belongs to the host's dreaming state. Timed idle actions temporarily suppress
pointer gaze so the face stays aligned with the hands. Hover, press, drag,
typing and menus interrupt them. They return to rest without replaying
the interrupted action. A new activity resets the quiet timers.

The offline viewer embeds the shipped Whale Girl GLB. To change the costume,
fit clothing to the same armature in its own collection with a `caelisOutfit`
property. Follow the maid pieces’ `deform_group` and `caelisLayer` conventions,
enable the desired costume and export the whole figure as a variant.
See the [content-pack contract](../docs/content-packs.md) for distribution and verification.
