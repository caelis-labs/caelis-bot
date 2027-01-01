"""Evaluate garment cages in rest pose, preserving UV seams and inverted hulls."""

import numpy as np

# Blender Z up to glTF Y up. All dimensions are metres.
AXES = np.array([[1, 0, 0], [0, 0, 1], [0, -1, 0]])
HEAD = {0: "Alloy", 1: "Complexion", 4: "Ink", 5: "Ink",
        10: "Enamel", 18: "Silk", 19: "Silk lining"}
FACE = {"Eyes": "Iris", "Socket": "Complexion", "Lash": "Linework",
        "Shade": "Shadow", "Expression": "Linework"}
CLOTH = {2: "Print", 3: "Facing", 4: "Ink", 8: "Pigment", 9: "Lining",
         12: "Acrylic", 13: "Jersey"}


def column(seq, key, n=3, kind="f"):
    data = np.empty((len(seq), n), kind)
    seq.foreach_get(key, data.ravel())
    return data


def color(mesh, name):
    attr = mesh.color_attributes[name]
    if attr.domain != "POINT":
        raise ValueError(f"Expected point colors in {mesh.name}")
    return column(attr.data, "color", 4)


def tint(mat):
    rgb, = [n for n in mat.node_tree.nodes if n.type == "RGB"]
    return np.asarray(rgb.outputs[0].default_value[:3])


def texture(mat):
    images = [n.image for n in mat.node_tree.nodes if n.type == "TEX_IMAGE"]
    if not images:
        return None
    image, = images
    return image


def weights(obj, mesh, joints):
    group = {g.index: joints[g.name] for g in obj.vertex_groups if g.name in joints}
    values = np.zeros((len(mesh.vertices), len(joints)), dtype="f")
    for vertex in mesh.vertices:
        for g in vertex.groups:
            if g.group in group:
                values[vertex.index, group[g.group]] = g.weight
    if np.max(np.abs(values.sum(1) - 1)) > .00003 or (values > 1e-7).sum(1).max() > 4:
        raise ValueError(f"Check bone names and normalize up to four influences on {obj.name}")
    ids = np.argsort(-values, axis=1, kind="stable")[:, :4]
    w = np.take_along_axis(values, ids, axis=1)
    return np.where(w > 0, ids, 0).astype("u1"), w / w.sum(1, keepdims=True)


def parts(model, obj, mesh, joints):
    mesh.calc_loop_triangles()
    matrix = AXES @ np.asarray(obj.matrix_world)[:3]
    axes = matrix[:, :3]
    if np.linalg.det(axes) <= 0:
        raise ValueError(f"Apply mirror transforms and check normals on {obj.name}")
    p = column(mesh.vertices, "co") @ axes.T + matrix[:, 3]
    normals = column(mesh.vertices, "normal") @ np.linalg.inv(axes)
    normals /= np.linalg.norm(normals, axis=1, keepdims=True).clip(1.e-12)
    t = column(mesh.loop_triangles, "vertices", 3, "i")
    mi = column(mesh.loop_triangles, "material_index", 1, "i")[:, 0]
    bones, w = weights(obj, mesh, joints)
    uv = None
    if mesh.uv_layers.active:
        coords = column(mesh.uv_layers.active.data, "uv", 2)
        coords[:, 1] = 1. - coords[:, 1]
        loops = column(mesh.loop_triangles, "loops", 3, "i")
        uv = coords[loops]
    deltas = []
    if mesh.shape_keys:
        keys = list(mesh.shape_keys.key_blocks)
        basis = column(keys[0].data, "co").astype(float)
        deltas = [(column(k.data, "co") - basis) @ axes.T for k in keys[1:]]

    def surface(name, v, tri, rgb, image=None, texcoords=None, morph=False):
        attr = dict(POSITION=p[v], NORMAL=normals[v], COLOR_0=rgb.clip(0, 1),
                    JOINTS_0=bones[v], WEIGHTS_0=w[v])
        if image:
            if texcoords is None or not np.isfinite(texcoords).all():
                raise ValueError(f"Missing UVs on {obj.name}")
            attr["TEXCOORD_0"] = texcoords
        return model.material(name, image), attr, tri, [d[v] for d in deltas] if morph else []

    if obj.get("strand"):
        # A strand's front and reverse can share points with different tints.
        count = len(mesh.materials)
        combined = t * count + mi[:, None]
        ids, first, inv = np.unique(combined.ravel(), return_index=True, return_inverse=True)
        v = ids // count
        rgb = color(mesh, "Return")[v, :3] * np.array([tint(m) for m in mesh.materials])[ids % count]
        image, = {texture(m) for m in mesh.materials}
        yield "Ne10_hair", surface("Hair", v, inv.reshape(-1, 3), rgb, image, uv.reshape(-1, 2)[first])
        return

    if "Albedo" in mesh.color_attributes:
        rgb = color(mesh, "Albedo")[:, :3] * color(mesh, "Veil")[:, :3]
    else:
        rgb = color(mesh, "Pigment")[:, :3]
    if "head_keep" in obj or "face_part" in obj:
        # Ear ink and the stationary cheek line share one sculpt. Only the
        # moving islands receive the fold animation.
        if "head_keep" in obj:
            key = obj["head_keep"]
            name = HEAD[key]
            if key == 5:
                moving = np.any(np.abs(deltas) > 1e-8, axis=(0, 2))
                # Find the full connected components including the fixed ear roots.
                selected = moving[t].any(1)
                while not moving[t[selected]].all():
                    moving[t[selected]] = True
                    selected = moving[t].any(1)
                for mask, group in [(selected, "EarPair"), (~selected, "Ne10_body")]:
                    v, inv = np.unique(t[mask].ravel(), return_inverse=True)
                    yield group, surface(name, v, inv.reshape(-1, 3), rgb[v], morph=group == "EarPair")
                return
            group = "EarPair" if key in (18, 19) else "Ne10_body"
        else:
            name = FACE[obj["face_part"].split(".")[0]]
            group = obj["morph_group"]
            if name == "Shadow":
                rgb = color(mesh, "Pigment")
        v = np.arange(len(p))
        coords = None
        if uv is not None:
            coords = np.empty((len(p), 2))
            coords[t] = uv
        yield group, surface(name, v, t, rgb, texture(mesh.materials[0]), coords, bool(deltas))
        return

    for slot in np.unique(mi):
        mask = mi == slot
        material = mesh.materials[slot]
        image = texture(material)
        if image:
            # One Blender vertex can straddle two atlas islands.
            seam = np.column_stack((t[mask].ravel(), uv[mask].reshape(-1, 2)))
            rows, inv = np.unique(seam, axis=0, return_inverse=True)
            v, texcoords = rows[:, 0].astype(int), rows[:, 1:]
        else:
            v, inv = np.unique(t[mask].ravel(), return_inverse=True)
            texcoords = None
        if slot == 0:
            name = CLOTH[obj["runtime_slot"]]
            pigment = rgb[v]
        else:
            name = "Ink"
            pigment = np.broadcast_to(tint(material), (len(v), 3))
        yield "Ne10_body", surface(name, v, inv.reshape(-1, 3), pigment, image, texcoords)


def pieces(model, obj, graph, joints):
    # Shape key coordinates and drivers live on the native mesh. Garments
    # and strands use the evaluated Subdivision and Solidify modifiers.
    if "head_keep" in obj or "face_part" in obj:
        yield from parts(model, obj, obj.data, joints)
        return
    evaluated = obj.evaluated_get(graph)
    mesh = evaluated.to_mesh(preserve_all_data_layers=True, depsgraph=graph)
    try:
        yield from parts(model, evaluated, mesh, joints)
    finally:
        evaluated.to_mesh_clear()
