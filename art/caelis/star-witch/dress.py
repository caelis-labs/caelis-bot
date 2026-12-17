"""Tailoring from the stock shoulder and hem blocks. Only apparel is edited."""
from math import atan2, cos, exp, sin, tau, pi

import bpy
from mathutils import Vector as V
from mathutils.bvhtree import BVHTree

from atelier import (bead, bow, cord, gold, ink, leather, light_gold, linen,
                     lining, loft, place, satin, scene, sky, sleeve, star, velvet)


def recut(source, section, name, mat):
    obj = scene.objects["Caelis / " + source]
    place(obj, section, name)
    obj.data.materials.clear()
    obj.data.materials.append(mat)
    for attr in list(obj.data.color_attributes):
        obj.data.color_attributes.remove(attr)
    return obj


def print_fabric(mesh, start, columns, rows, seam, slot=0):
    """Map a block of circular rings. Split UVs only at the sewn edge."""
    uv = mesh.uv_layers.active or mesh.uv_layers.new(name="Weave")
    for face in mesh.polygons:
        if not all(start <= i < start + columns * rows for i in face.vertices):
            continue
        face.material_index = slot
        indices = [(i - start) for i in face.vertices]
        u = [((i - seam) % columns) / columns for i in indices]
        cross = max(u) - min(u) > .5
        for loop, i, x in zip(face.loop_indices, indices, u):
            uv.data[loop].uv = (x + int(cross and x < .5), 1 - (i // columns) / (rows - 1))


def skirt():
    # Keep the stock skinning envelope, change the bell and length. Share
    # the transformation across the folded edge and the flounce beneath it.
    for source, name, material in (
        ("sage flared skirt", "Star chart, pleated", sky),
        ("cream gathered petticoat", "Luminous frill", lining),
        ("garden hem turn", "Bias hem", ink),
    ):
        obj = recut(source, "Skirt", name, material)
        for vertex in obj.data.vertices:
            x, y, z = vertex.co
            t = min(1., max(0., (.782 - z) / .275))
            a = atan2((y - .025) * 1.32, x)
            flute = t**2 * .014 * cos(16 * a)
            vertex.co.x *= 1 + .115*t**1.4 + flute
            vertex.co.y += (y - .025) * ((.096 if y < .025 else -.02) * t**1.5 + flute)
            vertex.co.z -= .049*t
            if material == lining:
                vertex.co.z -= max(0., (.495 - z) * .38)
        if material == sky:
            assert len(obj.data.vertices) == 24*144
            print_fabric(obj.data, 0, 144, 24, 36)
    belt = recut("gathered waist", "Skirt", "Plum sash", leather)
    for vertex in belt.data.vertices:
        vertex.co.z = .798 + (vertex.co.z - .798) * 1.19
    bead("Skirt", "Sash button", gold, (0, .16, .80), (.019, .009, .019), "pelvis")


def sleeves(blouse):
    mesh = blouse.data
    assert len(mesh.vertices) == 1762 + 2 * 17 * 40
    mesh.materials.append(sleeve)
    # Give the armscye a little ease on both sides of the underarm seam.
    for vertex in mesh.vertices:
        p = vertex.co
        ease = exp(-((abs(p.x)-.162)/.037)**2 - ((p.z-.905)/.048)**2 - ((p.y-.016)/.046)**2)
        p.x += (.019 if p.x > 0 else -.019)*ease
        p.y += .68*(p.y-.016)*ease
    for side, sign, offset in (("L", 1, 1762), ("R", -1, 2442)):
        # Bias-cut underarm insert. Share the shoulder fold's two influences
        # so the seam remains closed while the arm rises during a drag.
        gusset = []
        for i in range(9):
            a = (i/8 - .5) * (pi - .08)
            gusset.append([(.169*sign + .03*cos(a)*cos(b), .01 + .042*cos(a)*sin(b),
                             .902 + .039*sin(a)) for b in (tau*j/20 for j in range(20))])
        loft("Bodice", "Underarm gusset " + side, velvet, gusset,
             [{"chest": .43, "upper_arm." + side: .57}] * (9*20), ends=True)
        print_fabric(mesh, offset, 40, 17, 10, 1)
        for row in range(8, 16):
            start = offset + row * 40
            vertices = mesh.vertices[start:start+40]
            center = sum((v.co for v in vertices), V()) / 40
            puff = (.015, .06, .105, .16, .245, .265, .12, .025)[row-8]
            for j, vertex in enumerate(vertices):
                # Keep the back panel fitted where the raised forearm passes
                # the long curls during attention and celebration.
                delta = vertex.co - center
                back = max(0., min(1., delta.y/.046))
                vertex.co += delta * puff * (1 - back) * (1 + .17*cos(j*tau*8/40))
        # Center the cuff and final sleeve rings around the forearm twist
        # axis. The palm turns well past 90 degrees to present the plane.
        lift = V((.006*sign, .002, .006))
        for row in range(12, 17):
            start = offset + row*40
            vertices = mesh.vertices[start:start+40]
            center = sum((v.co for v in vertices), V()) / 40
            for vertex in vertices:
                vertex.co += (lift + (vertex.co - center) * .285)*((row-11)/5)**1.5
        cuff = recut("wrist binding " + side, "Bodice", "Turned cuff " + side, velvet)
        for row in range(6):
            vertices = cuff.data.vertices[32*row:32*(row+1)]
            center = sum((v.co for v in vertices), V()) / 32
            for vertex in vertices:
                vertex.co += lift + V((.006*sign, -.0015, -.005))*row/5 + (vertex.co - center) * .259
        bone = "forearm." + side
        # A rolled facing closes the deep sightline through the end of the
        # billowing sleeve while the hand turns palm-up.
        rim = [v.co.copy() for v in cuff.data.vertices[160:192]]
        axis = sum(rim, V()) / len(rim)
        rings = [rim]
        for width, advance in ((.82, .004), (.67, .003), (.50, .001), (.21, -.004), (.014, -.006)):
            offset = V((sign, -.23, -.73))*advance
            offset.y += (1-width) * .018
            rings.append([axis + offset + (p-axis)*width for p in rim])
        loft("Bodice", "Inside cuff " + side, ink, rings, bone, flip=sign > 0)
        edge = [v.co.copy() for v in cuff.data.vertices[128:160]]
        cord("Bodice", "Cuff piping", gold, edge, .0023, bone, closed=True)
        bead("Bodice", "Cuff stud", light_gold, (.411*sign, -.095, .737), (.010, .006, .010), bone)


def collar(blouse):
    # Fit the cape to the actual curved yoke instead of assuming a cylinder.
    vertices = [v.co for v in blouse.data.vertices]
    surface = BVHTree.FromPolygons(vertices, [p.vertices[:] for p in blouse.data.polygons])
    cape = []
    for i in range(9):
        t, ring = i/8, []
        for j in range(96):
            a = tau * j / 96
            x = (.09 + t*.099)*cos(a)
            point = abs(abs(cos(a)) - .56)
            drop = (.16 - .105*point) if sin(a) > 0 else (.119 - .096*point)
            z = 1.01 - (drop*sin(a)**1.25 if sin(a) > 0 else drop*abs(sin(a))**1.25)*t - .023*t
            c = V((0, .025, .9))
            direction = V((x, .025 + (.09 + t*.046)*sin(a), z)) - c
            hit = surface.ray_cast(c, direction)[0]
            if hit is None:
                raise RuntimeError(("open yoke", i, j))
            ring.append(hit + direction.normalized() * (.008 + t*.004))
        cape.append(ring)
    loft("Bodice", "Sailor collar", velvet, cape, "chest", flip=True)
    cord("Bodice", "Cape piping", gold, cape[7], .004, "chest", closed=True)
    cord("Bodice", "Cape binding", ink, cape[-1], .005, "chest", closed=True)
    stand = []
    for z, width in ((.986, .084), (1.008, .084), (1.045, .077), (1.05, .076), (1.05, .063)):
        stand.append([(width*cos(a), .028 + (width-.004)*sin(a), z - .018*exp(-((a - 1.5*pi)/.22)**2))
                      for a in (tau*j/64 for j in range(64))])
    loft("Bodice", "Stand collar", ink, stand, "chest")
    bead("Bodice", "Ribbon mount", satin, (0, -.082, .969), (.042, .034, .032), "chest")
    clasp = bow("Bodice", "Front bow", (0, -.095, .973), 1.01, "chest")
    star("Bodice", "North star clasp", clasp, .049, "chest")
    for sign in (-1, 1):
        x = sign*.016
        cord("Bodice", "Back placket", ink, [(x, .143, .82), (x, .146, .86), (x, .145, .924)], .0024, "chest")
    for i in range(3):
        z = .907 - i * .032
        bead("Bodice", "Brass button", gold, (0, -.097, z), (.011, .008, .011), "chest")
        bead("Bodice", "Back button", gold, (0, .148, z-.003), (.009, .007, .009), "chest")


def boots(side, sign):
    foot, knee = "foot." + side, "knee." + side
    # Make the shoe in continuous horizontal sections. The shaft has a small
    # V cut at the instep, an inward turn and a rolled upper edge.
    def cross(rx, ry, y, z, notch=0., flute=0.):
        vertices = []
        for j in range(64):
            a = tau*j/64
            r = 1 + flute * cos(12*a)
            vertices.append(V((.119*sign + rx*r*cos(a), y + ry*r*sin(a),
                               z - notch*max(0, 1 - abs(a - 1.5*pi)/.19) + flute*.053*sin(12*a))))
        return vertices

    for name, mat, shape in (
        ("Outsole", ink, ((.075, .111, -.021, .001), (.08, .118, -.021, .005), (.081, .119, -.021, .013))),
        ("Gold welt", gold, ((.081, .119, -.021, .011), (.083, .12, -.021, .015),
                             (.083, .12, -.021, .03), (.081, .119, -.021, .034))),
        ("Notched boot", leather, ((.081, .119, -.021, .032), (.084, .12, -.021, .044),
                                   (.084, .119, -.021, .069), (.082, .115, -.019, .082),
                                   (.079, .105, -.013, .096), (.074, .087, .007, .108),
                                   (.072, .072, .022, .126), (.071, .069, .025, .14),
                                   (.073, .071, .025, .151), (.072, .070, .025, .168),
                                   (.075, .074, .025, .184), (.083, .080, .025, .226, .031),
                                   (.084, .081, .025, .232, .032), (.079, .076, .025, .234, .032),
                                   (.067, .063, .025, .231, .033))),
    ):
        rings = [cross(*row) for row in shape]
        loft("Boots", name + " " + side, mat, rings, foot, ends=(mat != leather))
        if mat == leather:
            cord("Boots", "V top edge", satin, rings[-3], .0035, foot, closed=True)
    for x, y, z, r in ((.171, -.039, .18, .029), (.16, -.037, .138, .021)):
        star("Boots", "Twin star " + side, (sign*x, y, z), r, foot, yaw=sign*.59, tilt=-.22*sign)

    rows = ((.163, .060, 0), (.201, .064, 0), (.229, .069, .025),
            (.25, .073, .048), (.277, .078, .056), (.288, .070, .063),
            (.298, .082, .088), (.308, .086, .081), (.313, .081, .057), (.31, .064, .025))
    socks, weights = [], []
    for z, r, flute in rows:
        ring = cross(r, r-.002, .025, z, flute=flute)
        socks.append(ring)
        fraction = min(1., max(0., (z-.21)/.055))
        weights.extend([{foot: 1-fraction, knee: fraction}]*len(ring))
    loft("Boots", "Frilled sock " + side, linen, socks, weights)


def tailor():
    original = [o for o in scene.objects if o.get("caelisLayer") in ("clothing", "accessories")]
    blouse = recut("connected blouse and sleeves", "Bodice", "Bishop sleeves and blouse", velvet)
    sleeves(blouse)
    collar(blouse)
    skirt()
    boots("L", 1)
    boots("R", -1)
    for obj in original:
        if obj.name.startswith("Caelis / "):
            bpy.data.objects.remove(obj, do_unlink=True)
