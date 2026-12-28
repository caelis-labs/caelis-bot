"""Blender 5.2.1. Compose a fitted preview or detach editable garment objects."""
import json
import sys
from pathlib import Path

import bpy

here = Path(__file__).resolve().parent
sys.path.insert(0, str(here))
from fit_hands import fit

layers = {"clothing", "accessories"}
settings = {"desktopPetWristRest", "desktopPetArmPole", "desktopPetCostume",
            "desktopPetSoftOutfit", "desktopPetGardenOutfit"}


def detach(scene):
    """Keep garment weights, modifiers and attachments, never a private rig."""
    garments = [o for o in scene.objects if o.get("caelisLayer") in layers]
    assert garments
    for obj in garments:
        if obj.parent:
            assert obj.parent.type == "ARMATURE"
            obj["_binding"] = json.dumps([
                obj.parent.name, obj.parent_type, obj.parent_bone,
                [list(row) for row in obj.matrix_parent_inverse],
            ])
    for obj in list(scene.objects):
        if obj not in garments:
            bpy.data.objects.remove(obj, do_unlink=True)
    for key in list(scene.keys()):
        if key not in settings:
            del scene[key]
    meshes = {obj.data for obj in garments}
    for mesh in list(bpy.data.meshes):
        if mesh not in meshes:
            bpy.data.meshes.remove(mesh)
    used = {slot.material for obj in garments for slot in obj.material_slots}
    for material in list(bpy.data.materials):
        if material not in used:
            bpy.data.materials.remove(material)
    for action in list(bpy.data.actions):
        bpy.data.actions.remove(action)
    for rig in list(bpy.data.armatures):
        bpy.data.armatures.remove(rig)


def compose(outfit):
    assert not bpy.data.armatures
    with bpy.data.libraries.load(str(here / "shipped-sage-dress.blend")) as (src, dst):
        dst.scenes = src.scenes
        dst.actions = src.actions
    scene, = dst.scenes
    for action in dst.actions:
        action.use_fake_user = True
    rig, = [o for o in scene.objects if o.type == "ARMATURE"]
    assert len(rig.data.bones) == 61
    assert not any(o.get("caelisLayer") in layers for o in scene.objects)
    fit(scene)
    for key in settings:
        if key in outfit:
            scene[key] = outfit[key]
        elif key in scene:
            del scene[key]
    for obj in list(outfit.objects):
        assert obj.get("caelisLayer") in layers
        scene.collection.objects.link(obj)
        if "_binding" in obj:
            parent, kind, bone, inverse = json.loads(obj["_binding"])
            assert parent == rig.name
            obj.parent = rig
            obj.parent_type = kind
            obj.parent_bone = bone
            obj.matrix_parent_inverse = inverse
            del obj["_binding"]
        for modifier in obj.modifiers:
            if modifier.type == "ARMATURE":
                modifier.object = rig
        groups = {weight.group for vertex in obj.data.vertices for weight in vertex.groups}
        assert all(obj.vertex_groups[i].name in rig.data.bones for i in groups), obj.name
    bpy.context.window.scene = scene
    bpy.data.scenes.remove(outfit)
    scene.name = "Scene"


if __name__ == "__main__":
    operation, output = sys.argv[sys.argv.index("--")+1:]
    if Path(output).resolve() in {Path(bpy.data.filepath).resolve(), here / "shipped-sage-dress.blend"}:
        raise ValueError("Choose a separate preview path")
    {"compose": compose, "detach": detach}[operation](bpy.context.scene)
    bpy.context.view_layer.update()
    bpy.context.preferences.filepaths.save_version = 0
    bpy.ops.wm.save_as_mainfile(filepath=str(Path(output).resolve()), compress=True)
