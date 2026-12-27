# Caelis · 樱粉茶会 / Sakura Tea

[Design studies](design/README.md) · [Editable scene](sakura-tea.blend) · [Finished GLB](../../../frontend/public/models/caelis-sakura-tea-v1.glb) · [Portraits](../../../frontend/public/portraits/caelis-sakura-tea-v1) · [Source and license](../../../frontend/public/models/caelis-SOURCES.md)

Choose **樱粉茶会** or **Sakura Tea** in Settings → Appearance → Character and outfit.
The selection persists. Caelis starts in the sage dress on a new profile.

![Four independent views of the finished GLB](review/turnaround.png)

[Poster](review/poster.png) · [Obliques and back construction](review/quarters.png) · [Details](review/details.png) · [Desktop sizes](review/desktop.png) · [Circular portraits](review/portraits.png) · [32 action samples](review/standard.png) · [12 transitions](review/transitions.png) · [Night rest](review/night.png)

## Construction

The source for every cut is [shipped-sage-dress.blend](../shipped-sage-dress.blend).
[The shared hand fit](../fit_hands.py) runs once on a temporary copy before
cutting. The result uses the same body and hand poses as the [bundled sage
dress](../../../frontend/public/models/caelis-garden-outfit-v3.glb), Star
Witch and Berry Winter. The four outfits share the 61-joint armature, face,
amber eyes, curl, hair, five clips and view corrections.

- [Blouse](blouse.py) fits the back neckline around the nape and lifts the
  collar with each upper arm.
- [Sleeves](sleeves.py) blends the two puffs through the elbow. The elbow
  lace follows the neighboring cloth loops. Eight gathers taper into a
  narrow rosewood binding. The wrist lace folds back into a recessed
  lining, leaving an opening for the hand. Shorter scallops on the back
  of the wrist give the jaw and palm room during flexion.
- [Ribbons](ribbons.py) seats the pin on the left forelock and projects the
  two sash tails onto the skirt. The pearl stitches follow the folded ribbon.
  The back study temporarily hides the lower locks to reveal the clasp.
- [Skirt](skirt.py) cuts a deeper front and shallower back for the long hair.
  The underskirt has a rolled edge and its own shaped lace. The fruit print
  and eyelets are drawn in [orchard.svg](orchard.svg) and [eyelet.svg](eyelet.svg).
  The editable scene packs both PNGs.
- [Shoes](shoes.py) fits the straps over the instep. The sock follows the foot
  at the toes and the shin at the lower calf so the leg stays covered on turns.

![Same-frame comparison of ask, wave, celebrate and the paper plane](review/cuffs.png)

The top row fits the sleeves from `84858c64` to the shared actor. The
bottom row shows the recut sleeves on that same actor. Each column holds
the pose, expression and camera fixed. The last column looks up at the
paper plane from a 67° side angle.

[Four outfits during work](review/working.png) shows a manual switch in a
desktop browser fixture. Each row keeps the same live actor and draws the
four outfits before the next animation tick.

## Build from the repository root

Use the pinned Node version, locked npm dependencies and Blender 5.2.1 on
`PATH`. To regenerate the scene, install `rsvg-convert` from librsvg as well.
A product build only consumes the finished assets.

```bash
source script/env.sh
d=art/caelis/sakura-tea
out=.cache/art/sakura
# Re-export the saved scene, which already has the fitted hands.
bash "$d/export.sh"
# To regenerate the two prints and replace the scene from stock, run
# bash "$d/export.sh" --cut
cmp "$out/caelis-sakura-tea-v1.glb" frontend/public/models/caelis-sakura-tea-v1.glb
node script/asset-pack.mjs verify
node --test script/night-rest.test.mjs script/content-pack.test.mjs
go test ./internal/contentpack
```

The cutter requires the shared fit marker and measures the wrist at 25
and 45 mm from each joint. Changing the skin after cutting would leave the
binding centered on the previous wrist. Keep the stock scene intact for
the other generators. Blender saves can differ in their serialized bytes.
Use the finished GLB for the binary comparison.

The comparison is for an unchanged rebuild. To review intentional changes,
copy the candidate GLB into its versioned path under `frontend/public/models`
in a disposable checkout first. The probes below read that file. Use
Playwright with Chromium. For a separate install, set `PLAYWRIGHT_MODULE`
to the absolute path of Playwright's `index.mjs` and `CHROME_CHANNEL=chrome`
for an installed Chrome.

```bash
review=art/caelis/star-witch/render.mjs
node "$review" plates "$out/plates" --sakura-tea
node "$review" portraits "$out/portraits" --sakura-tea
for suite in standard transitions; do
  flags=(--sakura-tea)
  if [[ "$suite" == transitions ]]; then flags+=(--transitions); fi
  run="$out/$suite"
  node "$review" motion "$run" "${flags[@]}"
  node "$review" sleeves "$run" "${flags[@]}"
  blender -b --factory-startup --disable-autoexec --python-exit-code 1 \
    --python art/caelis/check-hands.py -- "$out/caelis-sakura-tea-v1.glb" "$run/frames.json"
  blender -b --factory-startup --disable-autoexec "$d/sakura-tea.blend" \
    --python-exit-code 1 --python "$d/measure-fit.py" -- "$run/frames.json" "$run/contact.json"
done
node "$d/sheets.mjs" "$out"
```

For an accepted revision, update the GLB and the corresponding eight WebPs
and `poster.png` together. Refresh their entries and the portrait's
`sourceSHA256` in the [manifest](../../../resources/character-pack.json).
Update the source notice hash if that notice changed. Run `sheets.mjs`
again on the registered portraits. It reads the finished WebPs directly.
Check `node script/asset-pack.mjs verify` before packaging. WebP encoding
and the typefaces on contact sheets can vary between browser builds.

## How to read the checks

The fit check joins coincident cuff edges in memory. Each wrist must have
two open rims, one at the gathers and one inside the lining. It rejects
crossed triangles, broken seams and reversed panels. All layers at the
opening move together on the same forearm twist joint.

At 30 Hz the production motion driver records 3,735 frames across 32 episodes
and 3,720 more across 12 interruptions. The body and garment check uses the
recorded joint matrices on each Blender surface. Its 44 pairs include hair
against sleeves, hands against the waist bow, skirt against socks, and pin
against face. To check the cuffs and sleeves against the jaw, the probe
applies all four recorded view morphs before skinning. The wrist facing
touches skin by design. Internal elbow folds can contact skin too. The [visibility check](../star-witch/motion.js)
uses a positive control with the garment hidden and then checks every frame
from six directions at 315 × 420. All 44,730 dressed views in this cut had
zero exposed arm pixels. These bounds apply to the recorded sequences.
They do not cover every continuous pointer path or every fabric seam.

[The jaw comparison](review/jaw.png) shows `wake-work` frame 136 and
`work-turn` frame 86. The top row uses the standalone cut and gestures
from `f5007cc5`. The bottom row uses the recut sleeves and the matching
shared gestures. With the earlier gestures, the recut model alone still
intersected the cheek in both poses. With the matching gestures, the
hands and sleeves cleared the jaw in both sequences. The palm orientation
and jaw separation tests in [night-rest.test.mjs](../../../script/night-rest.test.mjs)
run against every registered Caelis outfit.

The desktop plate measures the nontransparent height at 128, 160 and 240
pixels. The portrait probe projects the barrette and curl into each circular
crop across 960 frames. The narrowest margin was 4.78 px in a 128 px frame.
The [portrait sheet](review/portraits.png) also shows 40 px chat size and
a 26 px stress case.

Run the desktop settings, recovery and rest cases in separate profiles.
The final argument selects the outfit under test. Omit it to check Star Witch.
The fixture drives a local bridge and never writes to an installed Bot.

```bash
for engine in chrome webkit; do
  for mode in settings clock rest quiet stale cold failure corrupt masks masks-quiet cycles realtime realtime-quiet; do
    node script/night-rest-browser.mjs "$mode" "$out/$engine-$mode" "$engine" sakura-tea
  done
done
node script/night-rest-browser.mjs travel "$out/chrome-travel" chrome sakura-tea
```
