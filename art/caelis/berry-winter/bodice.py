"""Fit a jumper over the continuous shoulder block and grow the ribbed cuffs."""
from math import atan2, cos, exp, pi, sin, tau

from mathutils import Vector as V
from mathutils.bvhtree import BVHTree

from atelier import bead, brass, cord, cream, grid, knit, plaid, purl, recut, rig, scene, suede, unwrap, velvet, wine, wool
from ribbon import bow


def taper(vertices, wrist, axis, setback, radius, ribs=0.):
    center = sum((v.co for v in vertices), V())/len(vertices)
    for i, v in enumerate(vertices):
        radial = v.co - center
        radial -= axis*radial.dot(axis)
        v.co = wrist - axis*setback + radial.normalized()*(radius + ribs*cos(i*pi))


def wrist_section(wrist, axis, up, front):
    """Return the center and half widths where the folded hem surrounds the skin."""
    body = scene.objects["Caelis / continuous fitted body"].data
    # The wrist turns off center as the fingers roll towards the palm.
    depth = .017
    section = []
    for edge in body.edges:
        a, b = (body.vertices[j].co - wrist for j in edge.vertices)
        if a.length_squared > .09**2 or b.length_squared > .09**2:
            continue
        da, db = a.dot(axis) + depth, b.dot(axis) + depth
        if (da < 0) != (db < 0):
            p = a.lerp(b, da/(da-db))
            section.append(V((p.dot(up), p.dot(front))))
    assert len(section) >= 16
    low = V([min(p[i] for p in section) for i in (0, 1)])
    high = V([max(p[i] for p in section) for i in (0, 1)])
    width = (high-low)*.5
    assert all(.018 < r < .032 for r in width), "Unexpected wrist section"
    return (low+high)*.5, width


def cuff(side, sign, wrist, axis):
    obj = recut("wrist binding "+side, "Knitwear", "Turned cuff "+side, cream)
    # Let the band turn with the wrist. The round seam under the wine welt
    # can slide over the end of the sleeve without winding up the cables.
    bone = "forearm_twist."+side
    obj.vertex_groups.clear()
    obj.vertex_groups.new(name=bone).add(range(len(obj.data.vertices)), 1., "REPLACE")
    obj.data.materials.append(wool)
    up = V((0, -sign, 0)).cross(axis).normalized()
    front = axis.cross(up)*sign
    center, width = wrist_section(wrist, axis, up, front)
    center.x += .003  # Room over the heel during a wave.

    def loop(back, ease, fit, ribs=0.):
        row = []
        for j in range(32):
            angle = sign*tau*j/32
            u, v = cos(angle), sin(angle)
            r = ease + ribs*cos(j*pi)
            x = u*r + fit*(center.x + u*width.x)
            y = v*r + fit*(center.y + v*width.y)
            # A soft rise across the opening keeps the turn visible in profile.
            roll = fit*(.0028*u + .0007*cos(4*angle))
            row.append(wrist - axis*(back+roll) + x*up + y*front)
        return row

    # The outside tapers from the circular gather into the oval opening.
    band = [loop(.055, .053, 0), loop(.050, .056, 0),
            loop(.044, .046, .35, .0016), loop(.028, .030, .76, .0017),
            loop(.018, .0185, .96, .0014), loop(.014, .012, 1)]
    for i, row in enumerate(band):
        for v, point in zip(obj.data.vertices[i*32:i*32+32], row, strict=True):
            v.co = point
    for face in obj.data.polygons:
        if min(face.vertices) >= 64 and min(face.vertices) % 2:
            face.material_index = 1

    # Turn the edge into the sleeve. The recessed lining meets the wrist below the lip.
    rows = [band[-1], loop(.012, .009, 1), loop(.014, .0068, 1, .0005),
            loop(.021, .0053, 1, .0012), loop(.029, .004, .95), loop(.036, -.008, .90)]
    facing = grid("Knitwear", "Cuff facing "+side, wool, rows, bone)
    facing.data.materials.append(purl)
    facing.data.materials.append(suede)
    for face in facing.data.polygons:
        face.material_index = min(2, min(face.vertices)//32)
    # The facing remains open under the visible roll and turns back into the sleeve.
    assert len(facing.data.polygons) == 32*(len(rows)-1)
    cord("Knitwear", "Berry welt", wine, band[1], .0062, bone, closed=True)
    cord("Knitwear", "Cuff binding", cream, band[-1], .0025, bone, closed=True)


def sleeve(data, side, sign, start):
    # Retain the original armhole and all weights. This gusset and the
    # clearance around the twist axis use the Star Witch fitting block.
    rows = []
    for i in range(9):
        a = (i/8-.5)*(pi-.08)
        rows.append([(.169*sign+.030*cos(a)*cos(b), .01+.042*cos(a)*sin(b),
                      .902+.039*sin(a)) for b in (tau*j/20 for j in range(20))])
    grid("Knitwear", "Underarm gusset "+side, cream, rows,
         [{"chest": .43, "upper_arm."+side: .57}] * 180, cap=True)

    def cable(face):
        ids = [i-start for i in face.vertices]
        u = [(i-10) % 40 for i in ids]
        return [((40 if j == 0 and 39 in u else j)/8., 1.9-i//40*.128) for j, i in zip(u, ids)]

    unwrap(data, cable, lambda f: all(start <= i < start+680 for i in f.vertices), 1)
    lift = V((.006*sign, .002, .006))
    # Softens toward the axilla and the rear where the curl passes the cuff.
    ease = (0., .012, .023, .033, .027, .018, 0., 0., .028, .068, .11, .17, .24, .26, .12, .025, 0.)
    for i, amount in enumerate(ease):
        vertices = data.vertices[start+40*i:start+40*i+40]
        center = sum((v.co for v in vertices), V())/40
        for j, v in enumerate(vertices):
            delta = v.co-center
            back = max(0., min(1., delta.y/.046))
            v.co += delta*amount*(1-back)*(1+.18*cos(j*tau/5))
        if i > 11:
            center = sum((v.co for v in vertices), V())/40
            for v in vertices:
                v.co += (lift+(v.co-center)*.285)*((i-11)/5)**1.5
    forearm = rig.data.bones["forearm."+side]
    wrist, axis = forearm.tail_local, (forearm.tail_local-forearm.head_local).normalized()
    # Gather the last sleeve pleats behind the welt.
    for i, (back, radius) in enumerate(((.064, .068), (.051, .054), (.043, .048)), start=14):
        taper(data.vertices[start+40*i:start+40*i+40], wrist, axis, back, radius)
    cuff(side, sign, wrist, axis)


def collar(data):
    surface = BVHTree.FromPolygons([v.co for v in data.vertices], [p.vertices[:] for p in data.polygons])
    center = V((0, .025, .9))
    rows = []
    for i in range(11):
        t, row = i/10, []
        for j in range(144):
            a = tau*j/144
            # Rounded lobes in front, shallow back. Each scallop forms a
            # separate highlight below the line of rolled piping.
            scallop = .009*(1-cos(24*a))*t**5
            x = (.088+.092*t+scallop)*cos(a)
            y = .025+(.086+.05*t+scallop)*sin(a)
            front = .135 - .062*exp(-(cos(a)/.24)**2)
            low = (front if sin(a) < 0 else .066)*abs(sin(a))**1.32
            z = 1.018 - (.03+low)*t - scallop*.76
            direction = V((x, y, z))-center
            hit = surface.ray_cast(center, direction)[0]
            assert hit is not None, (i, j)
            row.append(hit+direction.normalized()*(.007+t*.006))
        rows.append(row)
    grid("Bodice", "Scalloped collar", cream, rows, "chest", flip=True)
    cord("Bodice", "Scalloped edge", cream, rows[-1], .0046, "chest", closed=True)
    cord("Bodice", "Collar roll", purl, rows[8], .0019, "chest", closed=True)
    stand = []
    for z, width in ((.988, .090), (1.012, .087), (1.027, .081), (1.030, .073)):
        stand.append([(width*cos(a), .046+width*sin(a), z - .009*exp(-((a-1.5*pi)/.27)**2))
                      for a in (tau*j/64 for j in range(64))])
    grid("Bodice", "Collar stand", cream, stand, "chest")
    bead("Bodice", "Shirt inset", cream, (0, -.091, .95), (.069, .024, .045), "chest", 20)
    bead("Bodice", "Ribbon mount", wine, (0, -.117, .968), (.019, .022, .023), "chest", 16)
    bow()
    for sign in (-1, 1):
        x = sign*.019
        cord("Bodice", "Back placket", velvet, [(x, .143, .812), (x, .146, .86), (x, .145, .937)], .0023, "chest")
    for z in (.882, .84):
        for y in (-.103, .147):
            bead("Bodice", "Button mount", velvet, (0, y, z), (.017, .0065, .017), "chest")
            bead("Bodice", "Brass button", brass, (0, y+(.003 if y > 0 else -.003), z),
                 (.0135, .008, .0135), "chest", 16)


def bodice():
    data = recut("connected blouse and sleeves", "Bodice", "Bishop sleeves and pinafore", plaid).data
    assert len(data.vertices) == 1762+2*17*40
    data.materials.append(knit)
    for vertex in data.vertices:
        p = vertex.co
        amount = exp(-((abs(p.x)-.162)/.037)**2 - ((p.z-.905)/.048)**2 - ((p.y-.016)/.046)**2)
        p.x += (.019 if p.x > 0 else -.019)*amount
        p.y += .68*(p.y-.016)*amount

    def checks(face):
        pts = [data.vertices[j].co for j in face.vertices]
        us = [atan2(p.x, (p.y-.025)*1.32) % tau / tau for p in pts]
        seam = max(us)-min(us) > .5
        return [(.5+(u+int(seam and u < .5))*10, (p.z-.78)/.098) for u, p in zip(us, pts)]

    unwrap(data, checks)
    sleeve(data, "L", 1, 1762)
    sleeve(data, "R", -1, 2442)
    collar(data)
