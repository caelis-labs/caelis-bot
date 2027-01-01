# Ne10 · shared actor

[ne10.blend](ne10.blend) contains the editable rig, meshes, drivers, actions
and seven packed PNGs. Use Blender 5.2.1 with its bundled Python and NumPy.
[Provenance and licensing](../../frontend/public/models/ne10-SOURCES.md)
follow the character. The app builds from the finished GLB without Blender.

## Edit a look

| Top collection | `ne10Slot` | Contents |
| --- | --- | --- |
| Ne10 | base | Body and face, hair, ears and tail, rig, expression controls |
| Prism | clothing | Top, jacket, skirt, socks and flat trainers |
| Sailor | clothing | Blouse, sailor collar, cardigan, pleated skirt, socks and loafers |
| Star | headwear | Mount, enamel and linework |
| Jewelry | accessories | Collar and badge, supplied with Prism |
| Ribbon | accessories | Collar, bow with diamond clasp and star insignia, supplied with Sailor |

The file opens on Prism. In the Outliner hide **Prism** and **Jewelry**
and show **Sailor** and **Ribbon** together. Match the camera toggles
when rendering in Blender. Leave **Ne10** and **Star** visible for both.
**Collar** is the single linked choker collection inside both accessory
sets. Editing it changes both looks. The blue and white sailor collar is
part of **Sailor → Sailor yoke**.

Edit the garments in place or duplicate the garment collections, including
their meshes, for a new look. Keep one armature. Retain the collection slot
and keep each mesh in one selected collection. Hide unused collections in
the viewport when fitting. The exporter follows the selection below and
rejects render-hidden meshes in those collections. Use `--accessories -`
for clothing with no jewelry. Select a different headwear collection with
`--headwear`. The app offers clothing and headwear independently.

Keep the stock ankle inside the sock and trainer. The body ends inside the
sock. For another skirt or uniform, reuse the shoe fit, flat sole height and
foot pivots. Bare feet would require additional geometry. Check the hem at
the run contacts and the sleeve through the raised left hand.

* Give garments one Armature modifier and up to four normalized bone weights
  per evaluated point. Leave the actor's bone names, order and bind properties
  intact. Moving a pivot requires a new bind and a matching player.
* Use point colors `Pigment` or the product of `Albedo` and `Veil`. For
  printed pieces use the active UV map and pack the saved PNG. Stock skin
  and tail use Core, hair uses Flow and the eyes use Iris. Prism uses Fabric
  and Tag. Sailor uses Knit and Tartan.
* Preserve `runtime_slot` on copied pieces. The first material uses 2 for
  print, 3 for facing, 4 for ink, 8 for pigment, 9 for lining, 12 for
  translucent acrylic or 13 for jersey. Additional slots use the ink tint.
  [surfaces.py](surfaces.py) handles strand, face and ornament tags and
  evaluated garment modifiers.
* Use **Expression • Controls** for the face. Leave the motion control
  `demo` enabled for export. The eye geometry and drivers are in the file.
  At 30 fps the inclusive ranges are idle 1–373, greet 374–458, touch
  459–531 and run 544–574. The run ends on its loop key. The
  [player](../../frontend/src/character/ne10-response.ts) supplies the
  pressure, turn and landing response on top of those clips.
  At the stock yaw on a 180 pt panel the planted sole travels about 131 pt
  per cycle. If you change the stride or yaw, remeasure the sole during
  ground contact and divide its travel by the fraction of a cycle sampled.
  The player limits the resulting cadence to each look's `run.strideHz`.

## Edit Eyes 03

In **Ne10**, edit each socket, lash and lid shadow together. Keep their
closed shapes in contact and the outer socket rim on the face. Check the
partial closure and smirk keys too. The eyes have separate curved surfaces
for the whites, irises, pupils and reflections. Edit the packed Iris PNG in
its existing UV islands. Check both gaze extremes and the stowed keys
before exporting both looks. The source already includes these edits.

## Tailor Prism

* In **Top**, shape T01 with the locked selection groups `Fit / Front`,
  `Fit / Darts`, `Fit / Bias` and `Fit / Binding`. Keep the two T02 rolls
  around the neckline and hem. Seat the ends of the front T04 tapes under
  the neckline. Check their ink shells during the wave and both run turns.
  The front, bindings and front tapes use `Pigment` and the lit Jersey
  material. Keep the fold relief in the mesh. If you change roughness,
  match the Blender material and [GLB export](glb.py). The jacket still
  uses the Fabric atlas.

* In **Skirt**, edit S01 / Sky (short overskirt) and S02 / Opal (long
  underskirt). Keep S03 as the waistband. The locked `Fit / …` groups
  select folds, waist, return and tail opening. They do not deform the mesh.
  Carry the lining and binding along with an edit. Matching seam vertices
  must coincide with identical weights. Use the same triangulation on both
  sides of a curl. Keep the tail opening clear of the plume.
* The **Weave** UVs follow the folds. Sky and Opal use the top 936 rows of
  the 2048 px Fabric atlas. Leave the rest of the print in place. The local
  shading in Pigment multiplies the print. Paint the light strip along the
  Opal hem and check the breaks at the fold returns at 180 × 240.
* In **Jewelry → Badge**, Clasp anchors the seat and bail to the jacket.
  Link carries the moving rings and Pass pivots the card at the eyelet.
  Keep the translucent Tag on a single two-sided face layer (M11), with
  its hole open. The rim and socket are opaque. Avoid stacking alpha faces.
* Test a press during the wave, a quick drag reversal, a release and a
  re-grip in the player. Sky, Opal, Link and Pass have different spring
  responses there. The rear panels use the authored Train tracks.

## Tailor Sailor

The front illustration guides the cut and colors. The square sailor flap,
knit back, rear pleat layout and bound tail opening are inferred. The rest
pose, actor, performance and facial controls are shared with Prism.

* B01–03 form the tucked shirt, placket and pearls. Edit the two white rows
  of B11 with `Fit / Double braid`. Use `Fit / Back flap` to select the back.
* The **Cardigan** collection includes the outer knit, turned edges,
  inner facing and two pocket welts. Keep C05's five buttons on the blue
  opening band. C01 uses the 1024 × 512 Knit print and Sky drape weights
  below the waist. Allow room for the wrist at the side dart.
* Each C11 gathered sleeve ends on the second 64-point ring of C12.
  Keep positions and Twist weights identical at that seam. Edit the ribbed
  cuff and luminous stripe with `Fit / Neon` and check the raised wrist.
* **Plaid** has 16 pressed pleats beneath H01. H02 and its violet facing
  share a cut and Opal motion. Carry the binding, top tuck and tail port
  (H02b–e) with them. The lining runs from Train weights to the base
  of the plume. Keep the 2048 × 512 Tartan UVs continuous across fold
  returns and the pink and white stripe just above the turned hem.
* D01 covers the ankle inside the loafer. Keep D10's ground rings and foot
  pivot fixed when editing D11–13 (upper, apron seam and cut-out strap).
* **Ribbon → Bow** holds the satin loops, folded ends, centre and clasp.
  The loose ends use Drop. **Insignia** holds the star, cord and leaves.
  The badge, chain and acrylic stay in Jewelry. Check the side of the
  bow at full elbow flexion and both cuffs through a run and release.

## Re-export

From the repository root with the locked app dependencies installed, set
`BLENDER` to the executable. Start a fresh process for each look.

```sh
mkdir -p .cache/art/ne10
"$BLENDER" --background --factory-startup --offline-mode --disable-autoexec \
  --python-exit-code 1 art/ne10/ne10.blend --python art/ne10/export.py -- \
  .cache/art/ne10/prism.glb --clothing Prism --headwear Star --accessories Jewelry
cmp .cache/art/ne10/prism.glb frontend/public/models/ne10-prism-v1.glb
"$BLENDER" --background --factory-startup --offline-mode --disable-autoexec \
  --python-exit-code 1 art/ne10/ne10.blend --python art/ne10/export.py -- \
  .cache/art/ne10/sailor.glb --clothing Sailor --headwear Star --accessories Ribbon
cmp .cache/art/ne10/sailor.glb frontend/public/models/ne10-sailor-v1.glb
```

To regenerate the four 128 px PNGs for the look, use a local Playwright
installation and Chromium. Set `PLAYWRIGHT_MODULE` to its entry module and
`HEADLESS_SHELL` to its browser executable if they are outside the project.

```sh
node art/ne10/posters.mjs .cache/art/ne10/prism.glb .cache/art/ne10/prism
node art/ne10/posters.mjs .cache/art/ne10/sailor.glb .cache/art/ne10/sailor
cmp .cache/art/ne10/{prism,sailor}/headwear.png
```

Keep poster, set and clothing in each variant's portrait directory. The
star clip and its identical headwear tile are shared under Prism's path.
Review changes before replacing any finished files. Register new looks under
`ne10` in [the manifest](../../resources/character-pack.json) using Prism's
presentation, the new wardrobe label and frame, a versioned GLB and portrait
directory, the PNG avatar and notice. Pin every file hash and license.
Update both locales for the label. Increment released versions when changing
assets. A stock change requires exporting all looks together.

```sh
node script/asset-pack.mjs catalog
node script/asset-pack.mjs verify
npm run build
node script/asset-pack.mjs verify-dist
node --test --test-name-pattern=Ne10 script/asset-pack.test.mjs script/content-pack.test.mjs
```

Include the generated [wardrobe](../../resources/wardrobe.json). The
[splitter](../../script/split-wardrobe.mjs) compares the complete actor
across looks. It emits one animated `ne10-v1.glb` and the separately bound
clothing, headwear and optional accessories. The pet keeps its live skeleton
and animation time through same-actor changes. Community imports still use
the [public wearable contract](../../docs/content-packs.md).
