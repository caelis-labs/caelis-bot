"""Small, editable mesh pieces for the Star Witch costume. Blender is Z-up, front -Y."""
from math import cos, sin, pi, tau
from pathlib import Path

import bpy
from mathutils import Vector as V

scene = bpy.context.scene
rig, = [o for o in scene.objects if o.type == "ARMATURE"]
outfit = bpy.data.collections.new("Caelis · Star Witch")
scene.collection.children.link(outfit)
outfit["caelisOutfit"] = "star-witch"
collections = {}


def group(name):
    if name not in collections:
        collection = bpy.data.collections.new(name)
        outfit.children.link(collection)
        collections[name] = collection
    return collections[name]


def material(name, color, roughness=.69, metal=0, image=None, glow=0):
    m = bpy.data.materials.new("Star Witch / " + name)
    rgb = [((int(color[i:i + 2], 16) / 255 + .055) / 1.055) ** 2.4 for i in (0, 2, 4)]
    m.diffuse_color = (*rgb, 1)
    m.use_nodes = True
    bsdf = m.node_tree.nodes.get("Principled BSDF")
    bsdf.inputs["Base Color"].default_value = m.diffuse_color
    bsdf.inputs["Roughness"].default_value = roughness
    bsdf.inputs["Metallic"].default_value = metal
    if glow:
        bsdf.inputs["Emission Color"].default_value = (*rgb, 1)
        bsdf.inputs["Emission Strength"].default_value = glow
    if image:
        image_node = m.node_tree.nodes.new("ShaderNodeTexImage")
        image_node.location = (-400, 220)
        image_node.image = bpy.data.images.load(bpy.path.relpath(str(Path(__file__).with_name(image))))
        image_node.image.pack()
        # Blender otherwise embeds the absolute authoring path in the
        # packed file metadata even when the image itself is relative.
        image_node.image.packed_files[0].filepath = "//" + image
        m.node_tree.links.new(image_node.outputs["Color"], bsdf.inputs["Base Color"])
    return m


ink = material("Ink binding", "2c243f")
velvet = material("Midnight velvet", "48365d")
satin = material("Violet ribbon", "78577e", .53)
leather = material("Plum leather", "513962", .52)
gold = material("Gilt edges", "ffcf76", .45, .23, glow=.105)
light_gold = material("Starlight", "ffe092", .43, .18, glow=.2)
lining = material("Champagne lining", "ffcf8b", .63)
linen = material("Ivory rib knit", "fff0d6")
sleeve = material("Twilight sleeves", "ffffff", image="sleeve.png")
sky = material("Moonlit skirt", "ffffff", image="night-sky.png")


def place(obj, section, name):
    for old in list(obj.users_collection):
        old.objects.unlink(obj)
    group(section).objects.link(obj)
    obj.name = "Star Witch / " + name
    obj.data.name = obj.name
    obj["caelisLayer"] = "accessories" if section == "Millinery" else "clothing"
    obj["deform_group"] = "head" if section == "Millinery" else "body"
    return obj


def piece(section, name, mat, coords, faces, weights, smooth=True):
    data = bpy.data.meshes.new(name)
    data.from_pydata(coords, [], faces, shade_flat=not smooth)
    assert not data.validate(), name
    data.materials.append(mat)
    obj = place(bpy.data.objects.new(name, data), section, name)
    if isinstance(weights, str):
        obj.vertex_groups.new(name=weights).add(list(range(len(coords))), 1., "REPLACE")
    else:
        assert len(weights) == len(coords)
        for index, influences in enumerate(weights):
            for bone, weight in influences.items():
                if weight > 0:
                    vertex_group = obj.vertex_groups.get(bone) or obj.vertex_groups.new(name=bone)
                    vertex_group.add([index], weight, "REPLACE")
    obj.parent = rig
    obj.modifiers.new("Caelis FK", "ARMATURE").object = rig
    return obj


def loft(section, name, mat, rings, weights, *, wrap=True, flip=False, ends=False):
    """Rings are listed bottom to top and counterclockwise seen from the top."""
    n = len(rings[0])
    assert all(len(r) == n for r in rings)
    faces = []
    for row in range(len(rings) - 1):
        for j in range(n if wrap else n - 1):
            a, b = row * n + j, row * n + (j + 1) % n
            faces.append((a, b, b + n, a + n))
    if ends:
        faces += [tuple(reversed(range(n))), tuple(range((len(rings) - 1) * n, len(rings) * n))]
    if flip:
        faces = [tuple(reversed(f)) for f in faces]
    return piece(section, name, mat, [p for r in rings for p in r], faces, weights)


def bead(section, name, mat, center, size, bone):
    x, y, z = size
    rings = []
    for i in range(9):
        a = (i / 8 - .5) * (pi - .08)
        rings.append([V(center) + V((x * cos(a) * cos(tau * j / 16),
                                      y * cos(a) * sin(tau * j / 16), z * sin(a))) for j in range(16)])
    return loft(section, name, mat, rings, bone, ends=True)


def cord(section, name, mat, path, radius, bone, closed=False):
    """Transport a round cross section along piping and chain links."""
    path = [V(p) for p in path]
    rings, side = [], None
    for i, p in enumerate(path):
        prev = path[i - 1] if i or closed else p
        after = path[(i + 1) % len(path)] if i + 1 < len(path) or closed else p
        tangent = (after - prev).normalized()
        side = tangent.orthogonal().normalized() if side is None else (side - tangent * tangent.dot(side)).normalized()
        up = tangent.cross(side)
        rings.append([p + radius * (side * cos(j * tau / 8) + up * sin(j * tau / 8)) for j in range(8)])
    if closed:
        rings.append(rings[0])
    return loft(section, name, mat, rings, bone, ends=not closed)


def star(section, name, center, radius, bone, points=5, yaw=0, tilt=0):
    """Double-sided, beveled and faceted, with the apex towards the viewer."""
    c, x, z = V(center), V((cos(yaw), sin(yaw), 0)), V((0, 0, 1))
    normal = x.cross(z)
    outline = []
    for i in range(2 * points):
        a = i * pi / points + tilt
        r = radius if i % 2 == 0 else radius * (.54 if points == 5 else .39)
        outline.append(r * (x * -sin(a) + z * cos(a)))
    n = len(outline)
    vertices = [c + normal * (.43 * radius), c - normal * (.27 * radius)]
    for depth, scale in ((.17, .82), (.035, 1), (-.12, .92)):
        vertices.extend(c + v * scale + normal * (radius * depth) for v in outline)
    faces = []
    for i in range(n):
        a, b = 2 + i, 2 + (i + 1) % n
        faces.extend([(0, a, b), (a, a+n, b+n, b), (a+n, a+2*n, b+2*n, b+n), (1, b+2*n, a+2*n)])
    return piece(section, name, light_gold, vertices, faces, bone, smooth=False)


def crescent(center, radius, yaw):
    """A chased crescent with two curved horns. Its opening points up and in."""
    c, h, up = V(center), V((cos(yaw), sin(yaw), 0)), V((0, 0, 1))
    normal = h.cross(up)
    x, z = h * cos(.51) + up * sin(.51), up * cos(.51) - h * sin(.51)
    rings = []
    for i in range(29):
        angle = (.195 + 1.61 * i / 28) * pi
        radial = x * -sin(angle) + z * cos(angle)
        half = .022 + .238 * sin(pi * i / 28) ** 1.2
        rings.append([c + radius * (radial * (1 - half + half * cos(tau*j/10)) +
                                     normal * (half * .68 * sin(tau*j/10))) for j in range(10)])
    loft("Millinery", "Waxing moon", light_gold, rings, "head", ends=True, flip=True)


def bow(section, name, origin, scale, bone, yaw=0, tilt=0):
    """Folded loops and notched tails, each with raised gold selvedges."""
    x, up = V((cos(yaw), sin(yaw), 0)), V((0, 0, 1))
    front = x.cross(up)
    h, z = x * cos(tilt) + up * sin(tilt), up * cos(tilt) - x * sin(tilt)

    def pos(u, v, d):
        return V(origin) + scale * (h * u + z * v + front * d)

    for sign in (-1, 1):
        rings = []
        for i in range(17):
            t = i / 16
            width = .011 + .031 * sin(2.02*t) - .004 * t**5
            rings.append([pos(sign*(.009 + .091*t + .004*cos(a)*sin(pi*t)),
                              .006*sin(pi*t) + .004*t + width*cos(a),
                              .016 + .022*sin(pi*t) + (.007 + .014*t)*sin(a))
                          for a in (tau*j/24 for j in range(24))])
        loft(section, name + " folded loop", satin, rings, bone, flip=sign < 0)
        for j in (3, 9):
            cord(section, name + " loop braid", gold, [r[j] for r in rings], .0027*scale, bone)
        tail = []
        for i in range(17):
            t = i/16
            row = []
            for j in range(9):
                u = j/4 - 1
                row.append(pos(sign*(.008 + .047*sin(t*1.4) + u*(.016 + .012*t)),
                               -.014 - .135*t + .021*t**7*(1 - abs(u)) + .006*u,
                               .002 + .020*sin(t*2) + .006*cos(u*pi/2)))
            tail.append(row)
        loft(section, name + " swallowtail", satin, tail, bone, wrap=False, flip=sign > 0)
        for j in (1, 7):
            cord(section, name + " tail braid", gold, [r[j] for r in tail], .0022*scale, bone)
    bead(section, name + " knot", velvet, pos(0, 0, .022), (.032*scale, .019*scale, .032*scale), bone)
    return pos(0, 0, .043)
