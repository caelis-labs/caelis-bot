"""Check both wrists and fingers in the finished Caelis GLB using render.mjs frames."""
import json
from pathlib import Path
import sys

import numpy as np
from mathutils.bvhtree import BVHTree


def hand_mesh(path, bones):
    # Read the triangles actually delivered, including the exporter's diagonal
    # choices, joint order and four-weight limit. Caelis uses packed accessors.
    raw = path.read_bytes()
    assert raw[:4] == b"glTF"
    end = 20 + int.from_bytes(raw[12:16], "little")
    doc = json.loads(raw[20:end])
    assert raw[end+4:end+8] == b"BIN\0"
    assert [doc["nodes"][i]["name"].replace(".", "") for i in doc["skins"][0]["joints"]] == bones

    def read(index):
        a = doc["accessors"][index]
        view = doc["bufferViews"][a["bufferView"]]
        assert "byteStride" not in view and "sparse" not in a
        width = {"SCALAR": 1, "VEC3": 3, "VEC4": 4}[a["type"]]
        dtype = {5126: "<f4", 5121: "u1", 5123: "<u2", 5125: "<u4"}[a["componentType"]]
        start = end + 8 + view.get("byteOffset", 0) + a.get("byteOffset", 0)
        return np.frombuffer(raw, dtype, a["count"]*width, start).reshape(-1, width)

    part, = [p for mesh in doc["meshes"] for p in mesh["primitives"]
             if doc["materials"][p["material"]]["name"] == "Caelis / soft hand skin"]
    a = part["attributes"]
    points = read(a["POSITION"])
    weights = np.zeros((len(points), len(bones)))
    np.add.at(weights, (np.arange(len(points))[:, None], read(a["JOINTS_0"])), read(a["WEIGHTS_0"]))
    assert np.allclose(weights.sum(axis=1), 1., atol=1e-4)
    return points, weights, read(part["indices"]).reshape(-1, 3)


class Hand:
    def __init__(self, side, points, weights, faces):
        # Include the covered wrist, beginning on the lower forearm.
        selected = faces[(side*points[faces, 0] > .347).all(axis=1)]
        vertices, indices = np.unique(selected.ravel(), return_inverse=True)
        self.triangles = indices.reshape(-1, 3).tolist()
        self.connected = list(map(set, self.triangles))
        self.bind = np.column_stack((points[vertices], np.ones(len(vertices))))
        self.joints = np.flatnonzero(weights[vertices].sum(axis=0))
        self.weights = weights[vertices][:, self.joints]
        assert self.triangles

    def check(self, pose, label):
        matrices = (self.weights @ pose[self.joints]).reshape(-1, 4, 4)
        xyz = np.einsum("ni,nij->nj", self.bind, matrices)[:, :3]
        tree = BVHTree.FromPolygons(xyz.tolist(), self.triangles, all_triangles=True)
        for i, j in tree.overlap(tree):
            if i < j and self.connected[i].isdisjoint(self.connected[j]):
                raise AssertionError((label, "intersecting hand triangles", i, j))


def check(glb, frames):
    recordings = json.loads(frames.read_bytes())
    bones = recordings.pop("bones")
    recordings.pop("views", None)
    recordings.pop("seams", None)
    mesh = hand_mesh(glb, bones)
    hands = {"L": Hand(1, *mesh), "R": Hand(-1, *mesh)}
    assert recordings and all(recordings.values())
    for name, rows in recordings.items():
        for frame, values, *_ in rows:
            pose = np.asarray(values).reshape(len(bones), 16)
            for side, hand in hands.items():
                hand.check(pose, (name, frame, side))
        print(name, len(rows), "frames, both hands clear", flush=True)


if __name__ == "__main__":
    check(*map(Path, sys.argv[sys.argv.index("--")+1:]))
