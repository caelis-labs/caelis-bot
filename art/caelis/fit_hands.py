"""Apply the Caelis hand fit once to a copy of a stock Sage v3 scene.

Blender 5.2.1. Wardrobe composition fits the shared stock once before
attaching the garment. Never run the fit on a composed preview.
"""
from math import cos, exp, radians, sin, tan
from pathlib import Path
import sys

import bpy
from mathutils import Quaternion, Vector


def ramp(x, a, b):
    p = max(0., min(1., (x-a)/(b-a)))
    return p*p*(3-2*p)


def bell(value, center, radius):
    return exp(-((value-center)/radius)**2)


def sculpt(body):
    # Work in millimetres of model space. Each side retains its own topology,
    # phalanx lengths and bind matrices. X runs from elbow to fingertip.
    count = 0
    for v in body.data.vertices:
        x, y, z = (value*1000 for value in v.co)
        if abs(x) <= 350 or not (610 < z < 870):
            continue
        x = abs(x)
        count += 1
        # Start the wrist turn inside the sleeve. The settled skin should sit
        # on the rotating forearm shaft before broadening into the palm.
        fore = ramp(x, 350, 403)
        root = bell(x, 417, 27)
        pad = bell(x, 494, 26)
        knuckles = ramp(x, 454, 501)
        depth = -15.5 - 10.5*bell(x, 399, 25) - 28*ramp(x, 508, 549)
        line = 715 + 64*(1-ramp(x, 352, 419))
        spread = .192*ramp(x, 405, 447) + .072*knuckles + .074*pad
        girth = .184*ramp(x, 411, 454) + .081*pad + .024*knuckles
        # Keep a round heel and a small pad between thumb and index. Taper
        # thickness at the tip without extending the existing fingertips.
        dz = (z-line)*spread + fore*(16*root - 2.8*pad)
        dy = (y-depth)*girth - fore*(13*bell(x, 431, 35))
        thenar = pad*bell(z, 698, 14)*ramp(y, -23, -1)
        dy += 4.2*thenar
        dz -= 2.6*thenar
        thumb = ramp(y, -14, -3)*ramp(x, 485, 504)*ramp(711-z, 0, 23)
        dy -= 3.2*thumb
        cap = ramp(x, 522, 545)
        # Keep a round pad on the thumb and taper the four finger pads.
        dy -= .20*cap*(y-depth)
        dy += .16*thumb*(y-2.)
        dz -= 1.5*cap*bell(z, 737, 9)
        dz -= 2.5*thumb
        v.co.y = (y+dy)*.001
        v.co.z = (z+dz)*.001
    assert count > 4000


def soften_surface(mesh):
    # The source has short, irregular edges around the heel. Fair just the
    # heel and finger pads, keeping the palm arch and finger webs intact.
    points = [v.co.copy() for v in mesh.vertices]
    neighbors = {}
    for edge in mesh.edges:
        a, b = edge.vertices
        for i, j in ((a, b), (b, a)):
            if .356 < abs(points[i].x) < .567 and .61 < points[i].z < .87:
                neighbors.setdefault(i, []).append(j)
    for _ in range(6):
        updated = points.copy()
        for i, row in neighbors.items():
            pivot = points[i]
            x = abs(pivot.x)
            amount = .64*ramp(x, .356, .39)*ramp(.467-x, 0, .024)
            amount += .24*ramp(x, .516, .539)*ramp(pivot.z, .728, .739)
            amount += .10*ramp(x, .536, .552)
            if amount:
                mean = sum((points[j] for j in row), Vector())/len(row)
                updated[i] = pivot.lerp(mean, amount)
        points = updated
    for i in neighbors:
        mesh.vertices[i].co = points[i]
    return {i: row for i, row in neighbors.items() if abs(points[i].x) > .506}


def blend_wrist(body, side):
    # Distribute the turn along the forearm, then let the hand take over.
    # Project on the actual bind axis so the two sides retain their own fit.
    arm = body.find_armature().data.bones["forearm."+side]
    axis = (arm.tail_local-arm.head_local).normalized()
    groups = [body.vertex_groups[name+"."+side] for name in ("forearm", "forearm_twist", "hand")]
    region = {g.index for g in groups}
    for v in body.data.vertices:
        amount = sum(g.weight for g in v.groups if g.group in region)
        if not amount:
            continue
        along = (v.co-arm.tail_local).dot(axis)
        if along < -.16:
            continue
        turn = ramp(along, -.155, -.065)
        hand = ramp(along, -.080, .027)
        if sum(g.group not in region for g in v.groups) > 2:
            hand = 1.  # Keep the four influences at the base of the fingers.
        for group, weight in zip(groups, (1-turn, turn*(1-hand), turn*hand)):
            if amount*weight < .000001:
                group.remove([v.index])
            else:
                group.add([v.index], amount*weight, "REPLACE")


def blend_pads(body, pads):
    # Avoid a sharp pinch at the second knuckle in the thinking pose.
    vertices = body.data.vertices
    for _ in range(3):
        updated = {}
        for i, neighbors in pads.items():
            t = .58*ramp(abs(vertices[i].co.x), .506, .525)
            weights = {}
            for j in [i]+neighbors:
                fraction = 1-t if j == i else t/len(neighbors)
                for g in vertices[j].groups:
                    weights[g.group] = weights.get(g.group, 0.) + g.weight*fraction
            best = sorted(weights, key=weights.get, reverse=True)[:4]
            total = sum(weights[k] for k in best)
            updated[i] = {k: weights[k]/total for k in best if weights[k] > .000001}
        for i, row in updated.items():
            for k in [g.group for g in vertices[i].groups if g.group not in row]:
                body.vertex_groups[k].remove([i])
            for k, weight in row.items():
                body.vertex_groups[k].add([i], weight, "REPLACE")


def hand_target(bones, side, roll, flex, deviation):
    """Return an xyzw delta from the local bind, with the forearm as the reference."""
    sign = 1 if side == "L" else -1
    hand = bones["hand."+side]
    wrist = hand.head_local
    shaft = (wrist-bones["forearm."+side].head_local).normalized()
    reach = (bones["middle.01."+side].head_local-wrist).normalized()
    radial = bones["index.01."+side].head_local-bones["pinky.01."+side].head_local
    # Positive flexion follows the closing fingers on both sides.
    palm = reach.cross(radial).normalized()*sign
    turn = Quaternion(shaft, radians(sign*roll)) @ reach.rotation_difference(shaft)
    normal = turn @ palm
    axis = shaft + normal*tan(radians(flex)) + shaft.cross(normal)*tan(radians(sign*deviation))
    bind = hand.matrix_local.to_quaternion()
    q = bind.inverted() @ shaft.rotation_difference(axis.normalized()) @ turn @ bind
    return [round(v, 6) for v in (q.x, q.y, q.z, q.w)]


def pose(scene, bones):
    # Keep the tested cheek endpoint, independent of the new idle wrist.
    local = scene["desktopPetHandLocal"]
    # Supersede the stock constant offset with the distributed turn.
    del scene["desktopPetForearmTwist"]
    scene["desktopPetHandGestures"] = {
        "space": "forearm",
        "think": {"R": [round(v, 6) for v in local["R"]]},
        "wave": {"L": hand_target(bones, "L", -98, -10, 5)},
        "ask": {"L": hand_target(bones, "L", -231, -7, -4)},
        "celebrate": {s: hand_target(bones, s, -167, -8, -5) for s in ("L", "R")},
    }
    rig = scene["desktopPetFingerRig"]
    # The paper hovers in character space. Aim the palm just forward of
    # vertical so it can follow both the cradle and the release.
    rig["gripBones"]["R"]["presentation"]["handRotation"] = [.125222, .023722, .734075, .667001]
    poses = rig["poses"]
    for side, sign in (("L", 1), ("R", -1)):
        local[side] = hand_target(bones, side, -118, 4, 3)
        # The sculpt is extended at the knuckles in bind. Opening the palm
        # takes a different amount of local X flexion on each finger (radians).
        for finger, reach, curl, relax, grip in (("index", .745, .22, .085, .97),
                                                 ("middle", .65, .10, .095, 1.035),
                                                 ("ring", .71, .11, .12, 1.),
                                                 ("pinky", .87, .20, .135, .98)):
            bends = {"open": (reach, curl, .05),
                     "relaxed": (reach+relax, curl+.19, .14),
                     "hold": (reach+.047, curl+.07, .084),
                     "softGrip": (grip, .59 if finger == "pinky" else .86, .54)}
            for key, angles in bends.items():
                for joint, angle in enumerate(angles, start=1):
                    poses[key][f"{finger}.0{joint}.{side}"] = [sin(angle/2), 0., 0., cos(angle/2)]
        # Leave space between ring and little finger throughout the close.
        for key, angle in (("relaxed", .022), ("hold", .026)):
            poses[key]["pinky.00."+side] = [0., 0., -sign*sin(angle/2), cos(angle/2)]
        for joint, angle in enumerate((.185, .094, .34)):
            flex = .124 if joint == 2 else .022
            poses["softGrip"][f"thumb.0{joint}.{side}"] = [flex, 0., sign*sin(angle/2), cos(angle/2)]
        for key, angle in (("open", -.24), ("relaxed", -.14), ("hold", -.155)):
            poses[key]["thumb.00."+side] = [.01, 0., sign*sin(angle/2), cos(angle/2)]

    # Store unit rotations without sub-microradian noise in the shared GLB metadata.
    for row in poses.values():
        for key in list(row.keys()):
            x, y, z, w = row[key]
            q = Quaternion((w, x, y, z)).normalized()
            row[key] = [round(v, 6) if abs(v) > .0000005 else 0. for v in (q.x, q.y, q.z, q.w)]


def round_offset(x, y, z):
    """Return depth and width displacements in mm. X is unsigned reach."""
    if not (445 < x < 575 and 620 < z < 800):
        return 0., 0.
    heel = ramp(x, 445, 484)
    fingers = ramp(x, 502, 535)
    thumb = ramp(y, -19, -3) * ramp(z, 711, 684)
    # Follow the curved centre through the knuckles. Cancel part of the
    # stock distal taper without scaling finger length or changing the pose.
    centre = -26 + 10*ramp(x, 445, 486) - 28*ramp(x, 503, 553)
    depth = (y-centre) * (.20 - .045*fingers)
    thenar = exp(-((x-494)/20)**2)
    depth += thumb * (.18*(y-1) + 2.4*thenar - depth)
    width = .044*(z-714)*(1-.47*fingers) - 1.25*thumb*thenar
    return heel*depth, heel*width


def round_hands(body, strength=1.0):
    if body.get("caelisHandFit") != 1 or body.get("caelisHandStudy") or body.get("caelisRoundHands"):
        raise ValueError("Expected once-fitted, unrounded Caelis body")
    if len(body.data.vertices) != 15522 or body.data.shape_keys or not 0 < strength <= 1:
        raise ValueError("Expected v3 author mesh before shape keys and strength in (0,1]")
    for vertex in body.data.vertices:
        x, y, z = vertex.co
        dy, dz = round_offset(abs(x)*1000, y*1000, z*1000)
        if dy or dz:
            vertex.co.y += strength*dy*.001
            vertex.co.z += strength*dz*.001
    body.data.update()
    body["caelisRoundHands"] = strength


def fit(scene):
    body = scene.objects["Caelis / continuous fitted body"]
    assert len(body.data.vertices) == 15522 and not body.data.shape_keys
    assert len(body.find_armature().data.bones) == 61
    assert not body.get("caelisHandFit") and not body.get("caelisHandStudy"), "Use an unfitted v3 body"
    sculpt(body)
    pads = soften_surface(body.data)
    for side in ("L", "R"):
        blend_wrist(body, side)
    blend_pads(body, pads)
    body.data.update()
    pose(scene, body.find_armature().data.bones)
    body["caelisHandFit"] = 1
    round_hands(body)


if __name__ == "__main__":
    dest = Path(sys.argv[sys.argv.index("--")+1]).resolve()
    assert dest.suffix == ".blend" and not dest.exists(), dest
    fit(bpy.context.scene)
    bpy.context.view_layer.update()
    bpy.context.preferences.filepaths.save_version = 0
    bpy.ops.wm.save_as_mainfile(filepath=str(dest), compress=True)
