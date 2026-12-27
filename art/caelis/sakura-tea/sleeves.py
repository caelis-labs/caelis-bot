"""Fit the tea sleeves around the existing Caelis elbow and rotating wrist."""
from math import cos, exp, pi, sin, tau

from mathutils import Vector as V

from sewing import blush, cream, eyelet, fabric, grid, piping, rig, satin, scene, unwrap, weights


def sleeves(blouse):
    mesh = blouse.data
    assert len(mesh.vertices) == 1762 + 2*17*40
    lining = fabric("Folded lining", "CF938B", .82)
    # Keep the existing armscye and the underarm allowance for raised arms.
    for v in mesh.vertices:
        p = v.co
        ease = exp(-((abs(p.x)-.162)/.037)**2 - ((p.z-.905)/.048)**2 - ((p.y-.016)/.046)**2)
        p.x += (.019 if p.x > 0 else -.019)*ease
        p.y += .68*(p.y-.016)*ease
    for side, sign, start in (("L", 1, 1762), ("R", -1, 2442)):
        upper = "upper_arm." + side
        gusset = []
        for i in range(9):
            a = (i/8-.5)*(pi-.08)
            gusset.append([(.169*sign+.03*cos(a)*cos(b), .01+.042*cos(a)*sin(b), .902+.039*sin(a))
                           for b in (tau*j/20 for j in range(20))])
        grid("Blouse", "Underarm " + side, cream, gusset, [{"chest": .43, upper: .57}]*180, cap=True)
        arm = [mesh.vertices[i:i+40] for i in range(start, start+17*40, 40)]
        for row, amount in enumerate((0, .056, .24, .278, .204, -.012, -.128, -.124, -.103, -.08)):
            verts = arm[row]
            center = sum((v.co for v in verts), V())/40
            for j, v in enumerate(verts):
                delta = v.co-center
                back = min(1, max(0, delta.y/.046))
                v.co += delta*amount*(1-back*(1 if row < 5 else .45))*(1+.18*cos(8*tau*j/40))
        wrist(arm, side, sign, lining)
        elbow(blouse, arm, side, sign)


def elbow(blouse, arm, side, sign):
    # Follow the two adjacent cloth loops across the bend. A trim attached
    # only to the upper arm disappears into the puff on flexion.
    trim, skin = [], []
    centers = [sum((v.co for v in row), V())/len(row) for row in arm[:9]]
    for i, (index, lift) in enumerate(((5.52, 1.5), (5.85, 3.5), (6.25, 5.5), (6.59, 7), (6.82, 7.8))):
        row = []
        for j in range(40):
            scallop = abs(sin(4*tau*j/40))
            position = index + (i/4)**2*.46*scallop
            k = int(position)
            t = position-k
            a, b = arm[k][j], arm[k+1][j]
            point = a.co.lerp(b.co, t)
            radius = (point-centers[k].lerp(centers[k+1], t)).normalized()
            row.append(point + radius*((lift+.75*scallop)*.001))
            wa, wb = weights(blouse, a), weights(blouse, b)
            skin.append({joint: (1-t)*wa.get(joint, 0) + t*wb.get(joint, 0)
                         for joint in sorted(wa.keys() | wb.keys())})
        trim.append(row)
    obj = grid("Blouse", "Sleeve lace " + side, eyelet, trim, skin, flip=sign < 0)
    unwrap(obj, 40, repeat=8)
    piping("Blouse", "Puff binding", blush, trim[0], .0028, skin[:40], True)


def section_center(origin, axis, up, front, depth):
    """Cut a plane across the actual bind wrist, in millimetres."""
    mesh = scene.objects["Caelis / continuous fitted body"].data
    local = {}
    for v in mesh.vertices:
        delta = (v.co-origin)*1000
        if delta.length < 110:
            local[v.index] = V((delta.dot(up), delta.dot(front), delta.dot(axis)+depth))
    cut = []
    for edge in mesh.edges:
        i, j = edge.vertices
        if i not in local or j not in local:
            continue
        a, b = local[i], local[j]
        if (a.z < 0) != (b.z < 0):
            cut.append(a.lerp(b, a.z/(a.z-b.z)))
    assert len(cut) >= 16, "Missing cuff section"
    return V([(min(v[i] for v in cut)+max(v[i] for v in cut))*.5 for i in (0, 1)])


def wrist(arm, side, sign, lining):
    bone = rig.data.bones["forearm." + side]
    axis = (bone.tail_local - bone.head_local).normalized()
    up = V((0, -sign, 0)).cross(axis).normalized()
    front = axis.cross(up)*sign

    # Depth runs from the wrist back toward the elbow. The transverse axes
    # point to the top and front of the sleeve on either side.
    def at(depth, u, v):
        return bone.tail_local + (-axis*depth + up*u + front*v)*.001

    # Each crease starts softly near the elbow and gathers at the seam.
    # The turned edge overlaps a second loop which rotates with the wrist.
    # Depth, vertical and forward offsets, radius and draw-in, all in mm.
    profiles = [
        (185, -6, 10, 62, 3.4), (164, -6, 9, 63, 2.8),
        (142, -6, 8, 65, 2), (121, -7, 7, 68.5, 3),
        (100, -7, 6, 70, 6), (82, -6, 4, 68, 11),
        (68, -4, 2, 62, 12.5), (59, -2, 1, 54, 8), (53, 0, 0, 44.5, 0),
    ]
    for i, (depth, u, v, radius, pleat) in enumerate(profiles):
        for j, vertex in enumerate(arm[i+8]):
            a = tau*(j/40-.25)
            groove = (.5+.5*cos(8*a+.18*i+.38*cos(3*a)))**2
            r = radius + pleat*(.38-groove)
            vertex.co = vertex.co.lerp(at(depth, u+r*cos(a), v+r*sin(a)), min(1., .4+.42*i))

    # Follow the offset of the wrist inside the sleeve. The opening clears
    # the heel of the hand, which can turn independently of the forearm.
    seat = section_center(bone.tail_local, axis, up, front, 25)
    shaft = section_center(bone.tail_local, axis, up, front, 45)
    lip = V((seat.x + 2.5, seat.y*.5))
    turn = V((seat.x + max(0, 1.5*(seat.x-shaft.x)), seat.y*.5-3))
    joint = "forearm_twist." + side

    def ring(depth, u, v, radius, bias=0, fold=0, slant=0):
        row = []
        for j in range(64):
            a = tau*j/64
            r = radius + fold*cos(8*a+.52)
            drop = bias*max(0, -cos(a-.27))**1.45
            row.append(at(depth-drop+slant*cos(a+.31), u+r*cos(a), v+r*sin(a)))
        return row

    def sew(name, material, rows):
        return grid("Cuffs", name+" "+side, material, rows, joint, flip=sign < 0)

    # Turn the band over the gathered end without carrying its twist up
    # the sleeve. The binding follows the same curve on the bias.
    band = [
        ring(59, 0, 0, 45), ring(54, 0, 0, 47.75),
        ring(49, *(lip*.25), 46, 1, 1.2), ring(44, *(lip*.62), 42, 1, 1.25),
        ring(42, *(lip*.76), 40, 1.5, .6),
    ]
    sew("Gather", cream, band)
    border = [
        band[-1], ring(42, *(lip*.76), 41.25, 1.5, .6), ring(41, *(lip*.8), 41.7, 2, .6),
        ring(37, *(lip*.96), 39.5, 2.5, .35), ring(36.2, *lip, 38.25, 3), ring(36, *lip, 36.5, 3),
    ]
    sew("Wrist binding", satin, border)
    # Recess the lining on the open side. Its inner return meets the skin
    # below the rim while leaving the middle clear for the wrist.
    facing = [
        ring(29, *lip.lerp(turn, .3), 34.8, 5, .65), ring(26, *lip.lerp(turn, .65), 30.5, 7, 1.7, 5),
        ring(26, *turn, 27.5, 7, 1.95, 9), ring(28, *turn, 24.5, 6, 1.6, 11),
        ring(32, *lip.lerp(turn, .65), 16, 5, 0, 11),
    ]
    sew("Facing", lining, facing)

    # Keep the scallops continuous on both sides. Turn a narrow hem under
    # the outer row so the lace has thickness even when seen edge-on.
    def fan(t, underside=0.):
        row = []
        for j in range(64):
            a = tau*j/64
            petal = abs(sin(4*a))**.82
            dorsal = max(0., cos(a+.47))**.82
            depth = 36 - 3*max(0, -cos(a-.27))**1.45 - (20+11*petal-14*dorsal)*t
            r = 36.5 + t*(4+t*(4+4*petal)) + 2.2*t*sin(8*a+.5) - underside
            center = lip.lerp(turn, t)
            row.append(at(depth, center.x+r*cos(a), center.y+r*sin(a)))
        return row

    frill = [border[-1]] + [fan(t) for t in (.2, .4, .6, .8, 1.)]
    obj = sew("Wrist lace", eyelet, frill)
    unwrap(obj, 64, repeat=8)
    hem = ((1, 1.3), (.88, 2), (.67, 2.5), (.43, 3))
    inside = [frill[-1], *(fan(t, thickness) for t, thickness in hem), facing[0]]
    seam = sew("Lace fold", eyelet, inside)
    unwrap(seam, 64, repeat=8)
    # Keep each eyelet in register through the reverse of the fold.
    levels = [0, *(1-t for t, _ in hem), 1]
    for loop in seam.data.loops:
        seam.data.uv_layers.active.uv[loop.index].vector.y = levels[loop.vertex_index//64]
