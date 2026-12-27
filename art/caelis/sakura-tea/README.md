# Caelis · 樱粉茶会 / Sakura Tea

[Design studies](design/README.md) · [Editable scene](sakura-tea.blend) · [Finished GLB](../../../frontend/public/models/caelis-sakura-tea-v1.glb) · [Portraits](../../../frontend/public/portraits/caelis-sakura-tea-v1) · [Source and license](../../../frontend/public/models/caelis-SOURCES.md)

Choose **樱粉茶会** or **Sakura Tea** in Settings → Appearance → Character and outfit.
The selection persists. Caelis starts in the sage dress on a new profile.

![Four independent views of the finished GLB](review/turnaround.png)

[Poster](review/poster.png) · [Obliques and back construction](review/quarters.png) · [Details](review/details.png) · [Desktop sizes](review/desktop.png) · [Circular portraits](review/portraits.png) · [32 action samples](review/standard.png) · [12 transitions](review/transitions.png) · [Night rest](review/night.png)

## Construction

The source for every cut is [shipped-sage-dress.blend](../shipped-sage-dress.blend).
The GLB reference is [the released sage model](../../../frontend/public/models/caelis-garden-outfit-v3.glb).
Both matched release `v0.39.3` at the time of fitting. The working scene contains
one 61-joint armature. The face, amber eyes, curl, hair, body, all five clips
and view corrections come from the common Caelis model.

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

The top row shows the previous cut at `84858c64`. The bottom row uses the
same actor, expression and camera with the new garment. The paper plane
column looks up at the hand from a 67° side angle.

## Build from the repository root

Use the pinned Node version, locked npm dependencies and Blender 5.2.1 on
`PATH`. To regenerate the scene, install `rsvg-convert` from librsvg as well.
A product build only consumes the finished assets.

```bash
source script/env.sh
d=art/caelis/sakura-tea
out=.cache/art/sakura
# Re-export a saved scene. To regenerate both PNGs and replace the editable
# scene from the common base instead, use bash "$d/export.sh" --cut
bash "$d/export.sh"
cmp "$out/caelis-sakura-tea-v1.glb" frontend/public/models/caelis-sakura-tea-v1.glb
node script/asset-pack.mjs verify
node --test script/night-rest.test.mjs
go test ./internal/contentpack
```

The cutter measures each wrist on the input body at 25 and 45 mm from the
joint. When integrating a new common hand fit, apply it **once to the
input body before cutting** in a scratch checkout. Run `export.sh --cut`
there and regenerate the portraits. Changing the skin after the cut
leaves the binding centered on the previous wrist. The committed scene
and model here use the released body.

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

A separate comparison found a shared hand pose issue. During the thinking
gesture the right fingertips pass inside the cheek. In all three outfits
the hand intersects the jaw on frames 123–206 of `wake-work` and on 80
frames of `work-turn`. Compare frames 122, 136 and 203 in the first sequence
and frame 86 in the second. The sleeves and cuffs on this outfit clear the
jaw throughout. In the two requested poses (`wake-work` 136 and
`work-turn` 86), the nearest outer cuff vertices were 3.58 mm and 6.61 mm
from the posed jaw. The shared hand and gesture work belongs to #675.
This cut leaves the shared gesture, rig and body intact.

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
