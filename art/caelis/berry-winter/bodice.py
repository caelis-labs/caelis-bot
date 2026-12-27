"""Fit a jumper over the continuous shoulder block and grow the ribbed cuffs."""
from math import atan2, cos, exp, pi, sin, tau

from mathutils import Vector as V
from mathutils.bvhtree import BVHTree

from atelier import bead, brass, cord, cream, grid, knit, plaid, purl, recut, unwrap, velvet, wine, wool
from ribbon import bow


def cuff(side, sign, lift):
    obj = recut("wrist binding "+side, "Knitwear", "Turned cuff "+side, cream)
    bone = "forearm."+side
    obj.data.materials.append(wool)
    for i in range(6):
        vertices = obj.data.vertices[i*32:i*32+32]
        center = sum((v.co for v in vertices), V())/32
        for j, v in enumerate(vertices):
            rib = .032*cos(j*pi) if i in (2, 3, 4) else 0.
            v.co += lift + V((.003*sign, -.001, -.003))*i/5 + (v.co-center)*(.273+rib)
    for face in obj.data.polygons:
        if min(face.vertices) >= 64 and min(face.vertices) % 2:
            face.material_index = 1

    def ring(index):
        return [v.co.copy() for v in obj.data.vertices[index*32:index*32+32]]

    # Ribbed tube with a red welt where the sleeve gathers. Close the facing
    # around the base of the palm through the full pronation of the plane pose.
    edge = ring(5)
    center = sum(edge, V())/len(edge)
    rows = [edge]
    for r, d in ((.86, .004), (.68, .003), (.51, .001), (.23, -.004), (.014, -.006)):
        offset = V((sign*d, -.23*d+(1-r)*.018, -.73*d))
        rows.append([center+offset+(p-center)*r for p in edge])
    grid("Knitwear", "Cuff facing "+side, purl, rows, bone, flip=sign > 0)
    cord("Knitwear", "Berry welt", wine, ring(1), .0062, bone, closed=True)
    cord("Knitwear", "Cuff binding", cream, ring(5), .0026, bone, closed=True)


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
    cuff(side, sign, lift)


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
