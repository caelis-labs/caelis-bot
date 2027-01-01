"""Export the selected collections and the four performances from ne10.blend."""

import argparse
from collections import defaultdict
from pathlib import Path
import sys

import bpy
import numpy as np

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
from glb import Model
from surfaces import AXES, pieces

CLIPS = {"idle": (1, 373), "greet": (374, 458), "touch": (459, 531), "run": (544, 574)}


def skeleton(model, arm):
    bones = sorted(arm.data.bones, key=lambda b: b["order"])
    joint = {b.name: i for i, b in enumerate(bones)}
    if len(bones) != 95 or bones[0].name != "Root":
        raise ValueError("Expected the Ne10 skeleton")

    # Bind axes in glTF are world-aligned. Retain the precise joint offsets
    # across Blender's float32 edit-bone storage and verify each actual pivot.
    def pivot(b):
        return np.array(b["bind"]) + (pivot(b.parent) if b.parent else 0)

    inverse = np.tile(np.eye(4), (len(bones), 1, 1))
    for i, bone in enumerate(bones):
        rest = pivot(bone)
        if np.max(np.abs(AXES @ bone.head_local - rest)) > .000001:
            raise ValueError(f"Rebind the stock before moving {bone.name}")
        node = dict(name=bone.name, translation=list(bone["bind"]))
        if bone.children:
            node["children"] = sorted(joint[c.name] for c in bone.children)
        model.add("nodes", node)
        inverse[i, 3, :3] = -rest
    model.add("skins", dict(skeleton=0, joints=list(range(len(bones))),
                            inverseBindMatrices=model.array(inverse.reshape(-1, 16))))
    return joint


def sculpt(model, arm, joints, selected):
    scene = bpy.context.scene
    arm.data.pose_position = "REST"
    scene.frame_set(1)
    bpy.context.view_layer.update()
    graph = bpy.context.evaluated_depsgraph_get()
    batches = defaultdict(list)
    faces = defaultdict(list)
    seen = set()
    for slot, name in selected.items():
        group = scene.collection.children.get(name)
        if not group or group.get("ne10Slot") != slot:
            raise ValueError(f"Missing {slot} collection {name}")
        for obj in sorted(group.all_objects, key=lambda o: o.name):
            if obj.type != "MESH":
                continue
            if obj in seen or obj.hide_render:
                raise ValueError(f"Ambiguous ownership or visibility of {obj.name}")
            seen.add(obj)
            rigs = [m.object for m in obj.modifiers if m.type == "ARMATURE"]
            if rigs != [arm] or (slot != "base" and obj.data.shape_keys):
                raise ValueError(f"Incompatible part {obj.name}")
            for target, part in pieces(model, obj, graph, joints):
                if slot != "base":
                    target = "Ne10_" + slot
                batches[target].append(part)
                if part[3]:
                    faces[target].append(obj)
    driven = {}
    for name, parts in batches.items():
        keys = []
        if name in faces:
            keys = list(faces[name][0].data.shape_keys.key_blocks.keys())[1:]
            for obj in faces[name]:
                if keys != list(obj.data.shape_keys.key_blocks.keys())[1:]:
                    raise ValueError(f"Shape order differs on {obj.name}")
        index = model.mesh(name, parts, keys)
        if keys:
            driven[index] = faces[name]
    print(f"Evaluated {len(seen)} objects in {len(batches)} layers")
    arm.data.pose_position = "POSE"
    bpy.context.view_layer.update()
    return driven


def rotations(matrices):
    # Orthonormalize the Blender basis. Pick the largest component of the
    # quaternion so that the division stays stable across a half turn.
    u, _, v = np.linalg.svd(matrices)
    m = u @ v
    r = np.diagonal(m, axis1=-2, axis2=-1)
    trace = r.sum(axis=-1, keepdims=True)
    q = np.concatenate((1 + 2 * r - trace, 1 + trace), axis=-1)
    largest = q.argmax(axis=-1)
    for i in range(4):
        mask = largest == i
        a = m[mask]
        s = .5 * np.sqrt(q[mask, i])
        q[mask, i] = s
        for j in range(3):
            k, l = (j + 1) % 3, (j + 2) % 3
            if i == 3:
                q[mask, j] = (a[:, l, k] - a[:, k, l]) / (4 * s)
            elif i == j:
                q[mask, 3] = (a[:, l, k] - a[:, k, l]) / (4 * s)
            else:
                q[mask, j] = (a[:, i, j] + a[:, j, i]) / (4 * s)
    q /= np.linalg.norm(q, axis=-1, keepdims=True)
    for frame in range(1, len(q)):
        q[frame, (q[frame] * q[frame - 1]).sum(1) < 0] *= -1
    return q


def animate(model, arm, joints, driven):
    scene = bpy.context.scene
    graph = bpy.context.evaluated_depsgraph_get()
    orient = AXES @ np.array([np.asarray(arm.data.bones[k].matrix_local)[:3, :3] for k in joints])
    inv = np.linalg.inv(orient)
    pelvis = joints["Pelvis"]
    for clip, (first, last) in CLIPS.items():
        poses, faces = [], defaultdict(list)
        for frame in range(first, last + 1):
            scene.frame_set(frame)
            bones = arm.evaluated_get(graph).pose.bones
            poses.append([np.array(bones[k].matrix_basis) for k in joints])
            for node, objects in driven.items():
                states = []
                for obj in objects:
                    keys = obj.evaluated_get(graph).data.shape_keys
                    if not all(c.driver.is_valid for c in keys.animation_data.drivers):
                        raise ValueError(f"Check expression driver on {obj.name}")
                    states.append([k.value for k in list(keys.key_blocks)[1:]])
                if not np.allclose(states, states[0], atol=1e-6):
                    raise ValueError(f"Inconsistent expression on {objects[0].name}")
                faces[node].append(states[0])

        time = model.array(np.arange(len(poses)) / scene.render.fps, bounds=True)
        samplers, channels = [], []

        def track(index, key, values):
            if np.max(np.abs(values[-1] - values[0])) > .00001:
                raise ValueError(f"Check endpoints of {clip} on joint {index}")
            values[-1] = values[0]
            data = values.ravel() if key == "weights" else values
            ref = model.array(data, bounds=key == "translation")
            channels.append(dict(sampler=len(samplers), target=dict(node=index, path=key)))
            samplers.append(dict(input=time, output=ref, interpolation="LINEAR"))

        pose = np.array(poses)
        q = rotations(orient @ pose[:, :, :3, :3] @ inv)
        shifts = np.einsum("nij,fnj->fni", orient, pose[:, :, :3, 3])
        if np.max(np.abs(np.delete(shifts, pelvis, axis=1))) > 1e-6:
            raise ValueError("Only the pelvis can translate")
        for i in joints.values():
            track(i, "rotation", q[:, i])
            if i == pelvis:
                track(i, "translation", shifts[:, i] + model.doc["nodes"][i]["translation"])
        for node, states in faces.items():
            track(node, "weights", np.array(states))
        model.add("animations", dict(name=clip, samplers=samplers, channels=channels))
        print(clip, len(poses), "frames,", len(channels), "channels", flush=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("output", type=Path)
    parser.add_argument("--clothing", default="Prism")
    parser.add_argument("--headwear", default="Star")
    parser.add_argument("--accessories", help="Collection name, or - to omit. Defaults to the matching set.")
    args = parser.parse_args(sys.argv[sys.argv.index("--") + 1:])
    scene = bpy.context.scene
    if bpy.data.libraries or bpy.data.texts or scene.render.fps != 30 or scene.render.fps_base != 1:
        raise ValueError("Expected a self-contained Ne10 studio at 30 fps")
    if not bpy.context.scene.objects["Expression • Controls"]["demo"]:
        raise ValueError("Enable the motion controller for export")
    arm, = [obj for obj in scene.objects if obj.type == "ARMATURE"]
    selected = dict(base="Ne10", clothing=args.clothing, headwear=args.headwear)
    if args.accessories is None:
        args.accessories = "Ribbon" if args.clothing == "Sailor" else "Jewelry"
    if args.accessories != "-":
        selected["accessories"] = args.accessories
    model = Model()
    joints = skeleton(model, arm)
    driven = sculpt(model, arm, joints, selected)
    animate(model, arm, joints, driven)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    model.save(args.output)


if __name__ == "__main__":
    main()
