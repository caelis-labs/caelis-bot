"""Open shipped-sage-dress.blend and run this script in a new Blender process."""
from pathlib import Path
import sys

import bpy

here = Path(__file__).resolve().parent
sys.path.insert(0, str(here))

from atelier import rig, scene
from dress import tailor
from millinery import hat, pins


assert Path(bpy.data.filepath).name == "shipped-sage-dress.blend"
assert rig.matrix_world.is_identity
tailor()
hat()
pins()
del scene["desktopPetGardenOutfit"]
scene["desktopPetCostume"] = "star-witch-v1"
scene["desktopPetSoftOutfit"] = dict(version=1, longBell=True, sleeve="bishop", skirt="star chart")
# The longer skirt needs extra space outside the flounce. Targets are in
# renderer coordinates. Retain a little elbow flexion at rest.
for side, sign in (("left", 1), ("right", -1)):
    scene["desktopPetWristRest"][side] = [.397*sign, .667, .083]
    scene["desktopPetArmPole"][side] = [.42*sign, .767, -.054]
for group in list(bpy.data.collections):
    if group.get("caelisOutfit") and not group.all_objects:
        bpy.data.collections.remove(group)
bpy.context.view_layer.update()
bpy.context.preferences.filepaths.save_version = 0
bpy.ops.wm.save_as_mainfile(filepath=str(here / "star-witch.blend"), compress=True)
