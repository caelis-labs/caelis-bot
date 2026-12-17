# Character distribution notes

Caelis wears the sage dress by default. Both Caelis models, their portraits and the brand icons use the
Caelis Character Asset License (`ASSET-LICENSE.md`), separately from the app code.
The stick fallback and generic paper-plane mesh are Apache-2.0.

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
The separate asset license grants only rights controlled by the maintainer.

The third sage revision refines the skirt, collar and cuffs, reshapes the hair
locks and repaints the amber eyes and cheeks on the original rig.

The `portraits/caelis-sage-v3` finished bust atlas set is rendered from the fitted
sage-dress GLB identified by `portrait.sourceSHA256` in the official pack manifest.
Eight local expression/pose recipes produce 120 frames at 20fps per clip; all use
the same neutral loop boundary. Static alpha WebP atlases and the neutral PNG
retain the model's design lineage and Caelis Character Asset License.

Star Witch v1 is a complete costume variant of the same Caelis model. Its
silhouette and palette follow the first outfit in a user-provided design.
The reverse, fastening, fitted sleeves and repeating star chart were developed
for this variant. The editable source, original vector prints, generated concept
studies and authoring scripts are in `art/caelis/star-witch`. The concept studies
are separate from the runtime meshes and textures. The `caelis-star-witch-v1`
portraits use the eight-clip format above and were rendered directly from the
corresponding GLB. The same lineage and license limitations apply.
