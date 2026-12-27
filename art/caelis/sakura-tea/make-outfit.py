"""Cut Sakura Tea on the hand-fitted copy of Sage Dress v3 made by export.sh."""
from pathlib import Path
import sys

import bpy

here = Path(__file__).resolve().parent
assert Path(bpy.data.filepath).name == "shipped-sage-dress.blend"
assert bpy.context.scene.objects["Caelis / continuous fitted body"].get("caelisHandFit") == 1, (
    "Use export.sh --cut to fit the shared hands before measuring the wrists"
)
sys.path.insert(0, str(here))

from blouse import blouse
from ribbons import barrette
from sewing import rig, scene
from shoes import shoes
from skirt import skirt

assert rig.matrix_world.is_identity and len(rig.data.bones) == 61
original = [obj for obj in scene.objects if obj.get("caelisLayer") in ("clothing", "accessories")]
blouse()
skirt()
barrette()
for side, sign in (("L", 1), ("R", -1)):
    shoes(side, sign)
    # Match the live wrist and elbow anchors of the other Caelis outfits.
    key = "left" if sign == 1 else "right"
    scene["desktopPetWristRest"][key] = [.397*sign, .667, .083]
    scene["desktopPetArmPole"][key] = [.42*sign, .767, -.054]
for obj in original:
    if obj.name.startswith("Caelis / "):
        bpy.data.objects.remove(obj, do_unlink=True)
for group in list(bpy.data.collections):
    if group.get("caelisOutfit") and not group.all_objects:
        bpy.data.collections.remove(group)
del scene["desktopPetGardenOutfit"]
scene["desktopPetCostume"] = "sakura-tea-v1"
scene["desktopPetSoftOutfit"] = dict(version=1, longBell=True, sleeve="double puff", skirt="orchard")
bpy.context.view_layer.update()
bpy.context.preferences.filepaths.save_version = 0
bpy.ops.wm.save_as_mainfile(filepath=str(here / "sakura-tea.blend"), compress=True)
