"""Cut Berry Winter on a fresh hand-fitted copy of Sage Dress v3 in Blender 5.2.1."""
from pathlib import Path
import sys

import bpy

here = Path(__file__).resolve().parent
sys.path.insert(0, str(here))
assert Path(bpy.data.filepath).name == "shipped-sage-dress.blend"

from atelier import rig, scene
from bodice import bodice
from boots import boot
from ribbon import bow
from skirt import skirt

assert rig.matrix_world.is_identity
assert scene.objects["Caelis / continuous fitted body"].get("caelisHandFit") == 1, (
    "Run fit_hands.py on the original Sage Dress scene before cutting the cuffs"
)
original = [o for o in scene.objects if o.get("caelisLayer") in ("clothing", "accessories")]
bodice()
skirt()
boot("L", 1)
boot("R", -1)
bow(clip=True)
for obj in original:
    if obj.name.startswith("Caelis / "):
        bpy.data.objects.remove(obj, do_unlink=True)
for collection in list(bpy.data.collections):
    if collection.get("caelisOutfit") and not collection.all_objects:
        bpy.data.collections.remove(collection)

del scene["desktopPetGardenOutfit"]
scene["desktopPetCostume"] = "berry-winter-v1"
scene["desktopPetSoftOutfit"] = dict(version=1, longBell=True, sleeve="cable", skirt="tartan")
# Match the extended bell and the live exchange pose, without changing
# any of the original bone transforms, clips or expression targets.
for side, sign in (("left", 1), ("right", -1)):
    scene["desktopPetWristRest"][side] = [.397*sign, .667, .083]
    scene["desktopPetArmPole"][side] = [.42*sign, .767, -.054]
bpy.context.view_layer.update()
bpy.context.preferences.filepaths.save_version = 0
bpy.ops.wm.save_as_mainfile(filepath=str(here / "berry-winter.blend"), compress=True)
