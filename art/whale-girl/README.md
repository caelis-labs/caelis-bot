# Whale Girl 1.39.0

The maid uses her own 64-joint rig and 15 actions. The built-in character pack
ships the GLB, static poster and [attribution](../../frontend/public/models/whale-girl-SOURCES.md).
The editable scene and these review images stay in the studio.

## Motion review

Each strip compares the first 1.39.0 pass (bfd3e7f4, top) with the revised
asset and player (bottom). The desktop cells use the 180 × 240 pet fit at
2× density. These are offline GLB renders with the Bot lighting profile.

- [Sleeve and hand](review/details.png) shows the wrist in idle and greet.
  Fit each cuff ring around the forearm and weight it to the forearm
  bone. The dark binding separates the scalloped edge from the fingers.
  [Meal frame 78](review/meal78.png) checks the clearance between both
  cuffs and the cheek curls when the bowl is highest.
- [Greeting](review/gesture.png) shows the delayed tail dip and recovery
  through a wave. Clip labels use one-based source frames at 30 fps.
- [Interrupted greeting](review/inter.png) and [sleep entry](review/transition.png)
  use CharacterMotion at 60 Hz. Hold the pointer over the pet at (90, 150)
  from step 206, press at 272 and release at 305. Move to (152, 214) at
  352, switch to working at 371, then enter dreaming at 467. The actor
  origin is (0, 0). Compare the first two columns for the event boundary
  and the remaining four for the next 400 ms. See the motion regression
  in `script/content-pack.test.mjs`.

## First pass against 1.38.0

The top row of each comparison is the previous GLB. Frame numbers start at 1
and advance at 30 fps. Both versions use the Bot loader and lighting profile.

- [Eyelids](review/eyelids.png) shows the last two partial frames of an idle
  blink, its hold, a nap and a smile. Blink drives ordinary closure and
  suppresses pointer gaze. Sleep adds the settling arc during the long nap
  and dream holds. Joy retains the raised smiling arc.
- [Wrists](review/wrists.png) pairs the same right arm in neutral clay at 48°
  and fully dressed from the front. The existing twist bone follows axial
  hand rotation without changing the wrist pivot or bowl constraint.
- [Desktop](review/desktop-motion.png) shows seven 180 × 240 views per row,
  including the half blink, wave, question and meal.

Use the [studio instructions](../README.md#re-export) to rebuild the editable
scene and run the body checks. To render the component frames offline, set
`PLAYWRIGHT_MODULE` and `CHROME_CHANNEL` as described there, then run from
the repository root.

```sh
mkdir -p .cache/art
model=frontend/public/models/whale-girl-maid-v1.glb
git show "08e54de5cb7a348ee4935c9720755121596c0fd8:$model" > .cache/art/maid-1.38.glb
node art/whale-girl/render.mjs .cache/art/before .cache/art/maid-1.38.glb
node art/whale-girl/render.mjs .cache/art/after "$model"
```

The facial checks compare eye paint with the triangulated cheek at full
closure. The hand checks cut the skinned wrist perpendicular to the forearm
and compare it with the same section in bind pose. See [license and credits](LICENSE.md).
