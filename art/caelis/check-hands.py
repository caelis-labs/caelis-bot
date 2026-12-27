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
        width = {"SCALAR": 1, "VEC3": 3, "VEC4": 4, "MAT4": 16}[a["type"]]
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
    inverse = read(doc["skins"][0]["inverseBindMatrices"]).reshape(-1, 4, 4)
    rest = np.linalg.inv(inverse.astype(float))[:, 3, :3]
    return (points.astype(float), weights, read(part["indices"]).reshape(-1, 3)), rest


def section_areas(mesh, origin, axis, poses, delta, amounts):
    # Follow a closed material loop through the actual triangle splits. Cutting
    # a fresh plane through a bent arm would mix in skin from adjacent rings.
    points, weights, faces = mesh
    distance = (points-origin) @ axis
    negative = distance[faces] < 0
    cut = faces[negative.any(axis=1) & ~negative.all(axis=1)]
    cut = cut[np.linalg.norm(points[cut].mean(axis=1)-origin, axis=1) < .09]
    below = distance[cut] < 0
    prev = np.roll(cut, 1, axis=1)
    start = below & (distance[prev] >= 0)
    end = ~below & (distance[prev] < 0)
    # Orient both cut edges from negative to positive for identical
    # interpolation at shared edges, including split UV seams.
    i = np.r_[cut[start], prev[end]]
    j = np.r_[prev[start], cut[end]]
    t = distance[i]/(distance[i]-distance[j])
    assert len(cut) > 8 and len(t) == 2*len(cut)
    joints = np.flatnonzero(weights[cut].sum(axis=(0, 1)))

    def weighted(indices):
        v = np.column_stack((points[indices], np.ones(len(indices))))
        # A runtime shape deforms the bind points before skinning. The
        # delta is a vector, with homogeneous coordinate zero.
        dv = np.column_stack((delta[indices], np.zeros(len(indices))))
        w = weights[indices][:, joints, None]
        return np.hstack([(w*p[:, None, :]).reshape(len(v), -1) for p in (v, dv)])

    # Skin the two edge endpoints before interpolating. The cross product
    # sum gives twice the projected area regardless of the arm's rotation.
    q = weighted(i)*(1-t[:, None]) + weighted(j)*t[:, None]
    u, v = np.split(q, 2)
    assert np.allclose((u-v).sum(axis=0), 0, atol=1e-6), "open forearm section"
    m = poses[:, joints].reshape(len(poses), -1, 4)[:, :, :3]
    m = np.concatenate((m, m*amounts[:, None, None]), axis=1)
    # Factor out the constant shape of the loop across all animation frames.
    product = u.T @ v
    area = m.transpose(0, 2, 1) @ (product-product.T) @ m
    return np.linalg.norm(area[:, [1, 2, 0], [2, 0, 1]], axis=1)


def check_sections(mesh, rest, bones, recordings, deltas, gains):
    samples = [(name, tick, values) for name, rows in recordings.items() for tick, values, *_ in rows]
    poses = np.empty((len(samples)+1, len(bones), 4, 4))
    poses[0] = np.eye(4)
    poses[1:] = np.asarray([values for _, _, values in samples]).reshape(poses[1:].shape)
    for index, side in enumerate(("L", "R")):
        amounts = np.array([0.] + [gains[name][str(tick)][index] for name, tick, _ in samples])
        wrist = rest[bones.index("hand"+side)]
        axis = wrist-rest[bones.index("forearm"+side)]
        axis /= np.linalg.norm(axis)
        minimum = (float("inf"),)
        for mm in range(0, 181, 5):
            areas = section_areas(mesh, wrist-axis*mm/1000, axis, poses, deltas[index], amounts)
            assert np.isfinite(areas).all() and areas[0] > 0
            ratios = areas[1:]/areas[0]
            frame = np.argmin(ratios)
            minimum = min(minimum, (float(ratios[frame]), mm, *samples[frame][:2]))
        ratio, mm, name, tick = minimum
        print(f"{side} smallest forearm section {ratio:.1%} at {mm} mm behind wrist, {name} {tick}", flush=True)
        assert ratio > .87, (side, "forearm collapsed", minimum)


class Hand:
    def __init__(self, side, delta, points, weights, faces):
        # Include the covered wrist, beginning on the lower forearm.
        selected = faces[(side*points[faces, 0] > .347).all(axis=1)]
        vertices, indices = np.unique(selected.ravel(), return_inverse=True)
        self.triangles = indices.reshape(-1, 3).tolist()
        self.connected = list(map(set, self.triangles))
        self.bind = np.column_stack((points[vertices], np.ones(len(vertices))))
        self.delta = delta[vertices]
        self.joints = np.flatnonzero(weights[vertices].sum(axis=0))
        self.weights = weights[vertices][:, self.joints]
        assert self.triangles

    def check(self, pose, amount, label):
        matrices = (self.weights @ pose[self.joints]).reshape(-1, 4, 4)
        bind = self.bind.copy()
        bind[:, :3] += amount*self.delta
        xyz = np.einsum("ni,nij->nj", bind, matrices)[:, :3]
        tree = BVHTree.FromPolygons(xyz.tolist(), self.triangles, all_triangles=True)
        for i, j in tree.overlap(tree):
            if i < j and self.connected[i].isdisjoint(self.connected[j]):
                raise AssertionError((label, "intersecting hand triangles", i, j))


def check(glb, frames):
    recordings = json.loads(frames.read_bytes())
    bones = recordings.pop("bones")
    recordings.pop("views", None)
    recordings.pop("seams", None)
    mesh, rest = hand_mesh(glb, bones)
    wrists = json.loads(frames.with_name("wrists.json").read_bytes())
    gains = wrists["weights"]
    deltas = np.zeros((2, *mesh[0].shape))
    for delta, rows in zip(deltas, wrists["targets"], strict=True):
        data = np.asarray(rows)
        indices = data[:, 0].astype(int)
        assert np.array_equal(mesh[0][indices], data[:, 1:4]), "wrist recording is from a different GLB"
        delta[indices] = data[:, 4:]
    hands = [Hand(1, deltas[0], *mesh), Hand(-1, deltas[1], *mesh)]
    assert recordings and all(recordings.values())
    check_sections(mesh, rest, bones, recordings, deltas, gains)
    for name, rows in recordings.items():
        for frame, values, *_ in rows:
            pose = np.asarray(values).reshape(len(bones), 16)
            for side, hand, amount in zip("LR", hands, gains[name][str(frame)], strict=True):
                hand.check(pose, amount, (name, frame, side))
        print(name, len(rows), "frames, both hands clear", flush=True)


if __name__ == "__main__":
    check(*map(Path, sys.argv[sys.argv.index("--")+1:]))
