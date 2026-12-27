"""Berry Winter materials and mesh tools. Z up, front -Y, her left +X."""
from math import cos, pi, sin, tau
from pathlib import Path

import bpy
from mathutils import Vector as V

scene = bpy.context.scene
rig, = (o for o in scene.objects if o.type == "ARMATURE")
outfit = bpy.data.collections.new("Caelis · Berry Winter")
scene.collection.children.link(outfit)
outfit["caelisOutfit"] = "berry-winter"
groups = {}
for section in ("Holly", "Knitwear", "Bodice", "Skirt", "Embroidery", "Boots"):
    group = bpy.data.collections.new(section)
    outfit.children.link(group)
    groups[section] = group


def fabric(name, color="ffffff", rough=.76, metal=0., tile=None):
    material = bpy.data.materials.new("Berry Winter / " + name)
    rgb = [((int(color[i:i+2], 16) / 255 + .055) / 1.055)**2.4 for i in (0, 2, 4)]
    material.diffuse_color = (*rgb, 1)
    material.use_nodes = True
    bsdf = material.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = material.diffuse_color
    bsdf.inputs["Roughness"].default_value = rough
    bsdf.inputs["Metallic"].default_value = metal
    if tile:
        tex = material.node_tree.nodes.new("ShaderNodeTexImage")
        tex.location = (-400, 220)
        tex.image = bpy.data.images.load(bpy.path.relpath(str(Path(__file__).with_name(tile))))
        tex.image.pack()
        tex.image.packed_files[0].filepath = "//" + tile
        material.node_tree.links.new(tex.outputs["Color"], bsdf.inputs["Base Color"])
    return material


plaid = fabric("Merlot tartan", tile="tartan.png")
knit = fabric("Oatmeal cable", tile="knit.png")
cream = fabric("Clotted cream", "fff0d3", .92)
wool = fabric("Shearling", "f8dcbf", .96)
purl = fabric("Sand piping", "deb692")
wine = fabric("Mulled wine", "801f35", .64)
velvet = fabric("Claret velvet", "58162a", .93)
silk = fabric("Crimson satin", "ad2334", .39)
brass = fabric("Antique brass", "ffc164", .39, .32)
red = fabric("Rowan berry", "e32032", .24)
pine = fabric("Holly", "245338", .56)
leaf = fabric("Fresh stem", "709943")
floss = fabric("Strawberry floss", rough=.78, tile="floss.png")
suede = fabric("Chestnut leather", "854632", .53)
sole = fabric("Cocoa leather", "46272b", .52)
lace = fabric("Cinnamon lace", "d99561", .69)


def dress(obj, section, name, mat):
    for collection in list(obj.users_collection):
        collection.objects.unlink(obj)
    groups[section].objects.link(obj)
    obj.name = "Berry Winter / " + name
    obj.data.name = obj.name
    obj["caelisLayer"] = "accessories" if section == "Holly" else "clothing"
    obj["deform_group"] = "head" if section == "Holly" else "body"
    obj.data.materials.clear()
    obj.data.materials.append(mat)
    for attr in list(obj.data.color_attributes):
        obj.data.color_attributes.remove(attr)
    # The export joins each layer onto its first mesh, which may be an
    # unprinted gusset. Keep one active set and leave unprinted loops at
    # zero, avoiding a glTF vertex split at every unprinted polygon.
    uv = obj.data.uv_layers.active or obj.data.uv_layers.new(name="Weave", do_init=False)
    uv.name = "Weave"
    uv.active_render = True
    return obj


def recut(source, *args):
    return dress(scene.objects["Caelis / " + source], *args)


def mesh(section, name, mat, points, faces, weights):
    data = bpy.data.meshes.new(name)
    data.from_pydata(points, [], faces, shade_flat=False)
    assert not data.validate(), name
    obj = dress(bpy.data.objects.new(name, data), section, name, mat)
    if isinstance(weights, str):
        obj.vertex_groups.new(name=weights).add(range(len(points)), 1., "REPLACE")
    else:
        assert len(points) == len(weights)
        for i, row in enumerate(weights):
            assert len(row) <= 4 and abs(sum(row.values())-1) < .0001
            for bone, strength in row.items():
                if strength > 0:
                    group = obj.vertex_groups.get(bone) or obj.vertex_groups.new(name=bone)
                    group.add([i], strength, "REPLACE")
    obj.parent = rig
    obj.modifiers.new("Caelis FK", "ARMATURE").object = rig
    return obj


def grid(section, name, mat, rows, weights, *, open_edge=False, flip=False, cap=False):
    """Loft rings or an open ribbon, keeping rows editable as edge loops."""
    n = len(rows[0])
    assert all(len(row) == n for row in rows)
    faces = []
    for i in range(len(rows)-1):
        for j in range(n - int(open_edge)):
            a, b = i*n + j, i*n + (j+1) % n
            faces.append((a, b, b+n, a+n))
    if cap:
        faces.extend((tuple(reversed(range(n))), tuple(range(n*(len(rows)-1), n*len(rows)))))
    if flip:
        faces = [tuple(reversed(f)) for f in faces]
    return mesh(section, name, mat, [v for row in rows for v in row], faces, weights)


def bead(section, name, mat, center, size, bone, steps=12):
    center = V(center)
    x, y, z = size
    rows = []
    for i in range(steps//2+1):
        lat = (i/(steps//2) - .5)*(pi-.08)
        rows.append([center + V((x*cos(a)*cos(lat), y*sin(a)*cos(lat), z*sin(lat)))
                     for a in (j*tau/steps for j in range(steps))])
    return grid(section, name, mat, rows, bone, cap=True)


def cord(section, name, mat, path, radius, bone, closed=False):
    """Round piping with a parallel-transport frame."""
    path = [V(p) for p in path]
    rows, axis = [], None
    for i, p in enumerate(path):
        before = path[i-1] if i or closed else p
        after = path[(i+1) % len(path)] if i < len(path)-1 or closed else p
        tangent = (after-before).normalized()
        axis = (tangent.orthogonal() if axis is None else axis - tangent*axis.dot(tangent)).normalized()
        up = tangent.cross(axis)
        rows.append([p + radius*(axis*cos(a)+up*sin(a)) for a in (j*tau/6 for j in range(6))])
    if closed:
        rows.append(rows[0])
    return grid(section, name, mat, rows, bone, cap=not closed)


def unwrap(data, coordinates, select=lambda f: True, slot=0):
    """coordinates(face) returns a UV for each loop, including split seams."""
    uv = data.uv_layers.active
    for face in data.polygons:
        if select(face):
            face.material_index = slot
            for loop, pair in zip(face.loop_indices, coordinates(face), strict=True):
                uv.data[loop].uv = pair
