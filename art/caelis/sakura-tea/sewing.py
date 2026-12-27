"""Cut pieces in the shipped Caelis bind pose, Z up, front towards -Y."""
from math import cos, pi, sin, tau
from pathlib import Path

import bpy
from mathutils import Vector as V


scene = bpy.context.scene
rig, = [obj for obj in scene.objects if obj.type == "ARMATURE"]
outfit = bpy.data.collections.new("Caelis · Sakura Tea")
outfit["caelisOutfit"] = "sakura-tea"
scene.collection.children.link(outfit)
sections = {}


def fabric(name, tint, roughness=.65, metal=0, print_name=None):
    mat = bpy.data.materials.new("Sakura Tea / " + name)
    rgb = [((int(tint[i:i+2], 16)/255 + .055)/1.055)**2.4 for i in (0, 2, 4)]
    mat.diffuse_color = (*rgb, 1)
    mat.use_nodes = True
    shader = mat.node_tree.nodes["Principled BSDF"]
    shader.inputs["Base Color"].default_value = mat.diffuse_color
    shader.inputs["Roughness"].default_value = roughness
    shader.inputs["Metallic"].default_value = metal
    if print_name:
        sample = mat.node_tree.nodes.new("ShaderNodeTexImage")
        sample.location = (-405, 240)
        path = Path(__file__).resolve().with_name(print_name)
        sample.image = bpy.data.images.load(bpy.path.relpath(str(path)))
        sample.image.pack()
        sample.image.packed_files[0].filepath = "//" + print_name
        mat.node_tree.links.new(sample.outputs["Color"], shader.inputs["Base Color"])
    return mat


cream = fabric("Milk voile", "FFEEE3")
lace = fabric("Clotted cream", "FFFAF3")
blush = fabric("Petal lining", "FFC4B6")
rose = fabric("Rose taffeta", "ED8D95", .49)
satin = fabric("Rosewood ribbon", "BA5064", .43)
wine = fabric("Mulberry binding", "822D45", .58)
gold = fabric("Rolled gold", "F6B958", .31, .46)
pearl = fabric("Pearl", "FFEDD1", .28, .12)
gem = fabric("Rose garnet", "E46079", .24, .16)
leather = fabric("Pink glaze", "E98190", .30)
sole = fabric("Chestnut sole", "793F44", .62)
fruit = fabric("Strawberry lawn", "FFFFFF", print_name="orchard.png")
eyelet = fabric("Broderie anglaise", "FFFFFF", print_name="eyelet.png")


def arrange(obj, section, title, material):
    if section not in sections:
        sections[section] = bpy.data.collections.new(section)
        outfit.children.link(sections[section])
    for old in list(obj.users_collection):
        old.objects.unlink(obj)
    sections[section].objects.link(obj)
    obj.name = "Sakura Tea / " + title
    obj.data.name = obj.name
    obj["caelisLayer"] = "accessories" if section == "Barrette" else "clothing"
    obj["deform_group"] = "head" if section == "Barrette" else "body"
    obj.data.materials.clear()
    obj.data.materials.append(material)
    return obj


def recut(source, section, title, material):
    obj = scene.objects["Caelis / " + source]
    for color in list(obj.data.color_attributes):
        obj.data.color_attributes.remove(color)
    return arrange(obj, section, title, material)


def weights(obj, vertex):
    return {obj.vertex_groups[g.group].name: g.weight for g in vertex.groups if g.weight > 0}


def grid(section, title, mat, rows, skin, *, wrap=True, flip=False, cap=False):
    """Sweep ordered sections. Skin is a joint name or a row-major list of weights."""
    n = len(rows[0])
    assert all(len(row) == n for row in rows)
    faces = []
    for k in range(0, (len(rows)-1)*n, n):
        for i in range(n if wrap else n-1):
            a, b = k+i, k+(i+1) % n
            faces.append((a, b, b+n, a+n))
    if cap:
        faces += [tuple(reversed(range(n))), tuple(range(n*(len(rows)-1), n*len(rows)))]
    if flip:
        faces = [tuple(reversed(f)) for f in faces]
    mesh = bpy.data.meshes.new(title)
    mesh.from_pydata([p for row in rows for p in row], [], faces, shade_flat=False)
    assert not mesh.validate(), title
    # Supply one empty UV channel on unprinted pieces. Otherwise joining
    # them to the printed panels creates a separate UV island per quad.
    mesh.uv_layers.new(name="Lawn", do_init=False)
    obj = arrange(bpy.data.objects.new(title, mesh), section, title, mat)
    if isinstance(skin, str):
        assert skin in rig.data.bones, skin
        obj.vertex_groups.new(name=skin).add(list(range(len(mesh.vertices))), 1., "REPLACE")
    else:
        assert len(skin) == len(mesh.vertices)
        for i, influences in enumerate(skin):
            assert len(influences) <= 4 and abs(sum(influences.values()) - 1) < .0001
            for bone, amount in influences.items():
                assert bone in rig.data.bones
                group = obj.vertex_groups.get(bone) or obj.vertex_groups.new(name=bone)
                group.add([i], amount, "REPLACE")
    obj.parent = rig
    obj.modifiers.new("Caelis FK", "ARMATURE").object = rig
    return obj


def unwrap(obj, columns, seam=0, repeat=1):
    """Sew a continuous print around a surface, splitting the UVs at one column."""
    mesh = obj.data
    rows, remainder = divmod(len(mesh.vertices), columns)
    assert not remainder
    uv = mesh.uv_layers.active or mesh.uv_layers.new(name="Lawn")
    for face in mesh.polygons:
        indices = face.vertices[:]
        longitude = [(i-seam) % columns / columns for i in indices]
        split = max(longitude) - min(longitude) > .5
        for loop, i, u in zip(face.loop_indices, indices, longitude):
            uv.data[loop].uv = ((u + int(split and u < .5))*repeat, 1 - (i//columns)/(rows-1))


def bead(section, title, mat, center, size, joint, axes=None, steps=12):
    x, y, z = axes or (V((1, 0, 0)), V((0, 1, 0)), V((0, 0, 1)))
    rings = []
    for i in range(7):
        t = (i/6-.5)*(pi-.13)
        rings.append([V(center) + x*(size[0]*cos(a)*cos(t)) +
                      y*(size[1]*sin(a)*cos(t)) + z*(size[2]*sin(t))
                      for a in (j*tau/steps for j in range(steps))])
    return grid(section, title, mat, rings, joint, cap=True)


def piping(section, title, mat, path, radius, skin, closed=False):
    """Transport a six-sided welt along a hand-cut edge."""
    path = [V(p) for p in path]
    rings, side = [], None
    for i, p in enumerate(path):
        prev = path[i-1] if i or closed else p
        nxt = path[(i+1) % len(path)] if closed or i+1 < len(path) else p
        tangent = (nxt-prev).normalized()
        side = tangent.orthogonal().normalized() if side is None else (side - tangent*side.dot(tangent)).normalized()
        up = tangent.cross(side)
        rings.append([p + radius*(side*cos(a) + up*sin(a)) for a in (tau*j/6 for j in range(6))])
    if closed:
        rings.append(rings[0])
    if not isinstance(skin, str):
        assert len(skin) == len(path)
        skin = [skin[i % len(path)] for i in range(len(rings)) for _ in range(6)]
    return grid(section, title, mat, rings, skin, cap=not closed)
