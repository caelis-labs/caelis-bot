# Character distribution notes

Caelis wears the sage dress by default. Project-owned Caelis models, their
portraits, the brand icons, the stick fallback and the generic paper-plane mesh
are licensed under the repository's [MITNC-1.0 license](../../../LICENSE)
(`LicenseRef-MITNC-1.0`) starting with the next release after `v0.38.3`;
releases through `v0.38.3` remain under their original Apache-2.0 /
`LicenseRef-Caelis-Character-2.0` terms. See [ASSET-LICENSE.md](../../../ASSET-LICENSE.md)
for third-party notices and exceptions.

The Caelis costume was made for this project from a user-provided character sheet.
The refined face, pink hair, body and rig retain earlier Xiaoai-derived design work;
the avatar also retains that design lineage. Changing the outfit does not erase
these origins or establish independent clearance of underlying reference art.
The current sage-dress source fits the project-authored neutral body study to
the Caelis shoulder, waist and hip proportions. It joins the torso to the original
neck, arms and legs and retains the Caelis skeleton and finger rig. The editable
model and shared skeleton are maintained under art/ in this repository.

No downloaded third-party finished model, texture or font is embedded in these GLBs.
Only finished runtime meshes, materials, rigs, morphs, animation and required pose
metadata are distributed. Application bundles use the finished assets listed in the character pack.
The project license grants only rights controlled by the project contributors.

Sage v4 and the three v2 outfits share a rounder palm and finger fit.
The third sage revision refines the skirt, collar and cuffs, reshapes the hair
locks and repaints the amber eyes and cheeks on the original rig.

The `portraits/caelis-sage-v4` finished bust atlas set is rendered from the fitted
sage-dress GLB identified by `portrait.sourceSHA256` in the official pack manifest.
The offline Sage recipe in `art/caelis/star-witch/portraits.js` reconstructs the
v3 acting from the archived atlases and calibration at 238c3127. Rebuild with
`node art/caelis/star-witch/render.mjs portraits OUT --sage` using the same
Chrome setup as Star Witch. Eight local expression/pose recipes produce 120 frames at 20fps per clip; all use
the same neutral loop boundary. Static alpha WebP atlases and the neutral PNG
retain the model's design lineage and the project license (`LICENSE`, `LicenseRef-MITNC-1.0`).

Star Witch v2 is a complete costume variant of the same Caelis model. Its
silhouette and palette follow the first outfit in a user-provided design.
The reverse, fastening, fitted sleeves and repeating star chart were developed
for this variant. The editable source, original vector prints, generated concept
studies and authoring scripts are in `art/caelis/star-witch`. The concept studies
are separate from the runtime meshes and textures. The `caelis-star-witch-v2`
portraits use the eight-clip format above and were rendered directly from the
corresponding GLB. The same lineage and license limitations apply.

Berry Winter v2 follows the fourth outfit in the supplied design. Its tartan,
cable knit and embroidery prints, holly clip, rear closure and shearling boots
were made for this variant. See `art/caelis/berry-winter` for the editable
scene, vector artwork, authoring scripts and separate concept studies.
The `caelis-berry-winter-v2` poster and eight portrait atlases come from the
finished GLB. The Caelis lineage and license limitations above apply.

Sakura Tea v2 follows the second outfit in the same user-provided sheet.
The left-side barrette and sash, lace, fruit print, shoes and back fastenings
were built on the shipped Caelis body. The Blender source, original vector
prints, scripts and generated design studies are in `art/caelis/sakura-tea`.
The studies serve as references only. The `caelis-sakura-tea-v2` portrait
atlases and poster are rendered from its GLB. The same lineage and license
limitations apply.
