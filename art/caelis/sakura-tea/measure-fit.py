"""Sweep the actual actor's recorded skin matrices through the tailored pieces."""
import json
from collections import defaultdict
from functools import cache
from pathlib import Path
import sys

import bpy
from mathutils.bvhtree import BVHTree
import numpy as np


args = sys.argv[sys.argv.index("--")+1:]
source, output = map(Path, args[:2])
stride = int(args[2]) if len(args) == 3 else 1
motion = json.loads(source.read_text())
bones = motion.pop("bones")
views = motion.pop("views")
sc = bpy.context.scene
assert sc["desktopPetCostume"] == "sakura-tea-v1" and len(bones) == 61


class Surface:
    def __init__(self, objects):
        points, weights, faces, self.labels = [], [], [], []
        for obj in objects:
            start = len(points)
            for v in obj.data.vertices:
                x, y, z = obj.matrix_world @ v.co
                points.append((x, z, -y, 1))
                weights.append({bones.index(obj.vertex_groups[g.group].name.replace(".", "")): g.weight
                                for g in v.groups})
            for face in obj.data.polygons:
                faces.append(tuple(i+start for i in face.vertices))
                self.labels.append(obj.name)
        self.points = np.asarray(points)
        self.faces = faces
        active = sorted({b for w in weights for b in w})
        self.joints = np.asarray(active)
        self.weights = np.array([[w.get(b, 0.) for b in active] for w in weights])
        assert faces and np.allclose(self.weights.sum(axis=1), 1.)

    @cache
    def position(self, i):
        x, z, y, _ = self.points[list(self.faces[i])].mean(axis=0)
        return [round(float(v), 4) for v in (x, -y, z)]

    def pose(self, matrices, points=None):
        transform = (self.weights @ matrices[self.joints]).reshape(-1, 4, 4)
        xyz = np.einsum("ni,nij->nj", self.points if points is None else points, transform)[:, :3]
        self.tree = BVHTree.FromPolygons(xyz.tolist(), self.faces)


def section(name):
    return [o for o in bpy.data.collections[name].objects if o.type == "MESH"]


def sleeve(o):
    return any(token in o.name for token in ("Tea blouse", "Underarm", "Sleeve lace", "Puff binding"))


# Only four view keys move the skin of the jaw. Apply the same values
# as the renderer before skinning, including on the wake-to-work turn.
cheek = sc.objects["Face / shallow cheeks and rounded jaw"]
jaw = Surface([cheek])
deltas = []
for key in views:
    shape = cheek.data.shape_keys.key_blocks[key]
    offsets = []
    for v in cheek.data.vertices:
        x, y, z = cheek.matrix_world.to_3x3() @ (shape.data[v.index].co - v.co)
        offsets.append((x, z, -y, 0.))
    deltas.append(offsets)
deltas = np.asarray(deltas)

parts = {
    "jaw": jaw,
    "body": Surface([sc.objects["Caelis / continuous fitted body"]]),
    "hair": Surface(o for o in sc.objects if o.type == "MESH" and o.get("caelisLayer") == "hair"
                    and min(v.co.z for v in o.data.vertices) < 1.16),
    "sleeves": Surface(o for o in section("Blouse") if sleeve(o)),
    "chest": Surface(o for o in section("Blouse") if not sleeve(o)),
    "barrette": Surface(section("Barrette")),
    "face": Surface(o for o in sc.objects if o.type == "MESH" and o.get("caelisLayer") == "face"),
    "cuffs": Surface(o for o in section("Cuffs") if "Facing" not in o.name),
    "lining": Surface(o for o in section("Cuffs") if "Facing" in o.name),
    "skirt": Surface(section("Skirt")),
    "bow": Surface(o for o in section("Sash") if "Rosewood" in o.name and "waistband" not in o.name),
    "shoes": Surface(section("Shoes")),
    "socks": Surface(section("Stockings")),
}
pairs = [("body", "skirt"), ("body", "cuffs"), ("body", "shoes"), ("body", "bow"),
         ("body", "sleeves"), ("sleeves", "skirt"), ("sleeves", "bow"),
         ("cuffs", "skirt"), ("cuffs", "bow"), ("hair", "skirt"), ("hair", "cuffs"),
         ("hair", "sleeves"), ("hair", "shoes"), ("skirt", "shoes"), ("skirt", "socks"),
         ("bow", "skirt"), ("body", "lining"), ("hair", "lining"), ("lining", "skirt"),
         ("barrette", "face"), ("barrette", "cuffs"), ("face", "chest"),
         ("body", "socks"), ("cuffs", "chest"), ("hair", "chest"), ("bow", "chest"),
         ("hair", "bow"), ("hair", "socks"), ("sleeves", "socks"), ("sleeves", "shoes"),
         ("cuffs", "socks"), ("socks", "bow"), ("chest", "skirt"), ("cuffs", "shoes"),
         ("lining", "bow"), ("jaw", "cuffs"), ("jaw", "sleeves"), ("jaw", "lining"),
         ("face", "bow"), ("barrette", "sleeves"), ("barrette", "chest"),
         ("barrette", "bow"), ("body", "barrette"), ("body", "chest")]

report = {}
for name, frames in motion.items():
    hits = defaultdict(list)
    for number, values, influence in frames[::stride]:
        matrices = np.asarray(values).reshape(len(bones), 16)
        face = jaw.points + np.einsum("k,kij->ij", influence, deltas)
        for piece in parts.values():
            piece.pose(matrices, face if piece is jaw else None)
        for a, b in pairs:
            left, right = parts[a], parts[b]
            contacts = left.tree.overlap(right.tree)
            if (a, b) == ("body", "sleeves"):
                # Same internal waist/torso joins as the other two outfits.
                contacts = [(i, j) for i, j in contacts if abs(left.position(i)[0]) > .21]
            if (a, b) == ("body", "socks"):
                # Only the last ring turns into the calf to close the stocking.
                contacts = [(i, j) for i, j in contacts if right.position(j)[2] < .29]
            if not contacts:
                continue
            samples = [[left.labels[i], right.labels[j], left.position(i), right.position(j)]
                       for i, j in contacts[::max(1, len(contacts)//5)]]
            hits[a+"/"+b].append([number, len(contacts), samples])
    print(name, len(frames[::stride]), {k: len(v) for k, v in hits.items()}, flush=True)
    report[name] = hits
output.write_text(json.dumps(report))
print(sum(len(frames[::stride]) for frames in motion.values()), "frames", flush=True)
# Only the internal wrist facing and elbow folds allow contact. The
# positive-controlled visibility test must still find zero exposed arm pixels.
assert all(set(hits) <= {"body/sleeves", "body/lining"} for hits in report.values()), "Review unexpected contacts"
