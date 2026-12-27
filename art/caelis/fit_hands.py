"""Apply the Caelis hand fit once to a copy of a stock Sage v3 scene.

Blender 5.2.1. Run this on the stock scene before cutting a new garment,
or on an existing v3 garment before export. Never apply a second time.
"""
from math import cos, exp, sin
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


def pose(scene):
    # Model-space rotations (xyzw) relative to the original hand bind.
    # The actor adds the wave's side-to-side motion after this turn.
    gestures = scene["desktopPetHandGestures"]
    gestures["wave"]["L"] = [-.747280, -.644509, -.045567, .155253]
    gestures["ask"] = {"L": [-.872260, -.163968, -.173688, .426742]}
    gestures["celebrate"] = {"L": [-.224, -.040, -.061, .97185],
                              "R": [-.224, .040, .061, .97185]}
    poses = scene["desktopPetFingerRig"]["poses"]
    for side, sign in (("L", 1), ("R", -1)):
        scene["desktopPetForearmTwist"][side] = -1.02*sign
        # Local bends in radians, from the first joint toward the tip.
        # Relax the little finger and leave room for the thumb in a soft grip.
        for finger, reach, grip in (("pinky", .145, .98), ("ring", .107, 1.),
                                    ("middle", .074, 1.035), ("index", .08, .97)):
            bends = {"open": (reach, reach*.92, .048),
                     "softGrip": (grip, .59 if finger == "pinky" else .86, .54)}
            for key, angles in bends.items():
                for joint, angle in enumerate(angles, start=1):
                    poses[key][f"{finger}.0{joint}.{side}"] = [sin(angle/2), 0., 0., cos(angle/2)]
        for joint, angle in enumerate((.185, .094, .34)):
            flex = .124 if joint == 2 else .022
            poses["softGrip"][f"thumb.0{joint}.{side}"] = [flex, 0., sign*sin(angle/2), cos(angle/2)]
        for key, angle in (("open", -.20), ("relaxed", .012), ("hold", -.145)):
            poses[key]["thumb.00."+side] = [.01, 0., sign*sin(angle/2), cos(angle/2)]

    # Store unit rotations without sub-microradian noise in the shared GLB metadata.
    for row in poses.values():
        for key in list(row.keys()):
            x, y, z, w = row[key]
            q = Quaternion((w, x, y, z)).normalized()
            row[key] = [round(v, 6) if abs(v) > .0000005 else 0. for v in (q.x, q.y, q.z, q.w)]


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
    pose(scene)
    body["caelisHandFit"] = 1


if __name__ == "__main__":
    dest = Path(sys.argv[sys.argv.index("--")+1]).resolve()
    assert dest.suffix == ".blend" and not dest.exists(), dest
    fit(bpy.context.scene)
    bpy.context.view_layer.update()
    bpy.context.preferences.filepaths.save_version = 0
    bpy.ops.wm.save_as_mainfile(filepath=str(dest), compress=True)
