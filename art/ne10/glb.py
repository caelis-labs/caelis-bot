"""Ne10's Blender export uses one skin and one atlas per painted material."""

import json
import struct

import numpy as np


def packed_weights(weights):
    """Keep the four normalized components summing to exactly 65535."""
    units = np.rint(weights * 65535).astype(int)
    units[:, 0] += 65535 - units.sum(axis=1)
    if units.min() < 0 or units.max() > 65535:
        raise ValueError("Invalid skin weights")
    return units.astype("<u2")


class Model:
    def __init__(self):
        self.data = bytearray()
        self.textures = {}
        self.materials = {}
        self.doc = dict(
            asset=dict(version="2.0", generator="Caelis Bot / Ne10"),
            extensionsUsed=["KHR_materials_unlit"],
            scene=0, scenes=[dict(nodes=[0])],
            nodes=[], skins=[], meshes=[], animations=[],
            accessors=[], bufferViews=[], materials=[], textures=[], images=[],
            samplers=[dict(magFilter=9729, minFilter=9987, wrapS=33071, wrapT=33071)],
        )

    def add(self, table, value):
        entries = self.doc[table]
        entries.append(value)
        return len(entries) - 1

    def view(self, raw, target=None):
        view = dict(buffer=0, byteOffset=len(self.data), byteLength=len(raw))
        if target:
            view["target"] = target
        self.data.extend(raw)
        self.data.extend(bytes(-len(raw) % 4))
        return self.add("bufferViews", view)

    def array(self, values, *, target=None, bounds=False, normalized=False):
        values = np.asarray(values)
        if values.dtype.kind == "f":
            values = values.astype("<f4")
            if not np.isfinite(values).all():
                raise ValueError("Nonfinite sample")
        kind = {"|u1": 5121, "<u2": 5123, "<u4": 5125, "<f4": 5126}[values.dtype.str]
        columns = values.shape[-1] if values.ndim > 1 else 1
        shape = {1: "SCALAR", 2: "VEC2", 3: "VEC3", 4: "VEC4", 16: "MAT4"}[columns]
        values = values.reshape(-1, columns)
        record = dict(bufferView=self.view(values.tobytes(), target),
                      componentType=kind, type=shape, count=len(values))
        if bounds:
            record.update(min=values.min(0).tolist(), max=values.max(0).tolist())
        if normalized:
            record["normalized"] = True
        return self.add("accessors", record)

    def texture(self, image):
        if image.name not in self.textures:
            if image.is_dirty or not image.packed_file:
                raise ValueError(f"Pack the current PNG for {image.name}")
            data = image.packed_file.data
            if not data.startswith(b"\x89PNG\r\n\x1a\n"):
                raise ValueError("Expected a packed PNG")
            source = self.add("images", dict(name=image.name, mimeType="image/png",
                                             bufferView=self.view(data)))
            self.textures[image.name] = self.add("textures", dict(source=source, sampler=0))
        return self.textures[image.name]

    def material(self, name, image=None):
        key = (name, image.name if image else "")
        if key in self.materials:
            return self.materials[key]
        pbr = dict(metallicFactor=0, roughnessFactor=.94)
        material = dict(name=name, pbrMetallicRoughness=pbr)
        if name == "Alloy":
            pbr.update(metallicFactor=.48, roughnessFactor=.33)
        elif name == "Jersey":
            pbr["roughnessFactor"] = .67
        else:
            material["extensions"] = {"KHR_materials_unlit": {}}
        if name in ("Shadow", "Acrylic"):
            material["alphaMode"] = "BLEND"
        if name in ("Ink", "Silk", "Silk lining", "Enamel"):
            pbr["roughnessFactor"] = .8
        if name in ("Linework", "Silk lining", "Lining", "Facing", "Acrylic"):
            material["doubleSided"] = True
        if image:
            pbr["baseColorTexture"] = {"index": self.texture(image)}
        self.materials[key] = self.add("materials", material)
        return self.materials[key]

    def mesh(self, name, pieces, shapes):
        # Coalesce the panels for each material *within* a layer. Keep the
        # lid, brow, ear and gaze targets on their own animation nodes.
        batches = {}
        for material, attrs, faces, targets in pieces:
            batches.setdefault(material, []).append((attrs, faces, targets))
        primitives = []
        for material, batch in batches.items():
            count = 0
            triangles = []
            for attrs, faces, targets in batch:
                if len(targets) != len(shapes):
                    raise ValueError(f"Inconsistent shape keys in {name}")
                triangles.append(faces + count)
                count += len(attrs["POSITION"])
            ix = np.concatenate(triangles).astype("<u2" if count < 65535 else "<u4")
            arrays = {key: np.concatenate([a[key] for a, _, _ in batch]) for key in batch[0][0]}
            if name != "Ne10_hair":
                arrays["WEIGHTS_0"] = packed_weights(arrays["WEIGHTS_0"])
                arrays["JOINTS_0"][arrays["WEIGHTS_0"] == 0] = 0
            attributes = {}
            for key, values in arrays.items():
                attributes[key] = self.array(values, target=34962, bounds=key == "POSITION",
                                             normalized=key == "WEIGHTS_0" and values.dtype.kind == "u")
            primitive = dict(indices=self.array(ix.ravel(), target=34963),
                             attributes=attributes, material=material)
            if shapes:
                primitive["targets"] = [dict(POSITION=self.array(
                    np.concatenate([m[i] for _, _, m in batch]), target=34962, bounds=True
                )) for i in range(len(shapes))]
            primitives.append(primitive)
        mesh = dict(name=name, primitives=primitives)
        if shapes:
            mesh.update(weights=[0.] * len(shapes), extras=dict(targetNames=shapes))
        index = self.add("nodes", dict(name=name, skin=0, mesh=self.add("meshes", mesh)))
        self.doc["scenes"][0]["nodes"].append(index)
        return index

    def save(self, path):
        self.doc["buffers"] = [dict(byteLength=len(self.data))]
        meta = json.dumps(self.doc, ensure_ascii=False, allow_nan=False, separators=(",", ":")).encode()
        meta += b" " * (-len(meta) % 4)
        length = 28 + len(meta) + len(self.data)
        if length > 16 * 1024**2:
            raise ValueError("Ne10 exceeds the single-model budget")
        with path.open("wb") as f:
            f.write(struct.pack("<4sIII4s", b"glTF", 2, length, len(meta), b"JSON"))
            f.write(meta)
            f.write(struct.pack("<I4s", len(self.data), b"BIN\0"))
            f.write(self.data)
