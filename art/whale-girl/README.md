# Whale Girl 1.39.0

The maid uses her own 64-joint rig and 15 actions. The built-in character pack
ships the GLB, static poster and [attribution](../../frontend/public/models/whale-girl-SOURCES.md).
The editable scene and these review images stay in the studio.

## Review against 1.38.0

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
