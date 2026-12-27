"""Double puff sleeves with a fitted gusset, a lace bib and a round yoke."""
from math import cos, pi, sin, tau

from mathutils import Vector as V
from mathutils.bvhtree import BVHTree

from ribbons import blossom, frame
from sewing import (bead, blush, cream, eyelet, gem, gold, grid, lace, pearl, piping,
                    recut, rose, satin, unwrap, wine)
from sleeves import sleeves


def yoke(mesh):
    tree = BVHTree.FromPolygons([v.co for v in mesh.vertices], [f.vertices[:] for f in mesh.polygons])
    origin = V((0, .025, .9))
    collar = []
    for i in range(12):
        ring = []
        for j in range(168):
            a = tau*j/168
            # A pair of softly rounded lobes at front and back. Beyond the
            # piping the same surface continues into a scalloped lace facing.
            t = min(i/8, 1)
            if i > 8:
                t += .063*(i-8) + .126*(.5-.5*cos(a*28))**.5*((i-8)/3)**2
            dip = sin(pi*min(1, abs(cos(a))*1.04))**.64
            z = 1.013 - .023*t - (.022 + .073*dip)*t*abs(sin(a))**1.1
            d = V(((.084+.103*t)*cos(a), .025+(.084+.054*t)*sin(a), z)) - origin
            hit = tree.ray_cast(origin, d)[0]
            assert hit is not None, (i, j)
            p = hit + d.normalized()*(.008+.011*min(t, 1))
            # The nape extends past the stock blouse's back edge. Leave
            # enough room for a continuous welt when the head bows.
            p.y += .018*max(0, sin(a))**3 * max(0, 1-t)**1.8
            ring.append(p)
        collar.append(ring)
    def shoulder(p):
        # Let the outside of the lace rise with the puff when waving.
        t = min(1, max(0, (abs(p.x)-.124)/.095))
        arm = .50*t*t*(3-2*t)
        if not arm:
            return {"chest": 1.}
        return {"chest": 1-arm, "upper_arm.L" if p.x > 0 else "upper_arm.R": arm}

    panels = [shoulder(p) for row in collar for p in row]
    grid("Blouse", "Peter Pan collar", lace, collar[:9], panels[:9*168], flip=True)
    edge = grid("Blouse", "Collar lace", eyelet, collar[8:], panels[8*168:], flip=True)
    unwrap(edge, 168, repeat=28)
    piping("Blouse", "Petal binding", rose, collar[8], .0024, panels[8*168:9*168], True)
    piping("Blouse", "Rolled neck", blush, collar[0], .0032, "chest", True)

    def front(x, z, offset):
        p = tree.ray_cast(V((x, -.5, z)), V((0, 1, 0)))[0]
        assert p is not None
        p.y -= offset
        return p

    for sign in (-1, 1):
        rows = []
        for i in range(31):
            z = .809 + .123*i/30
            lobe = (.5-.5*cos(tau*i/6))**.5
            rows.append([front(x*sign, z, d) for x, d in
                         ((.033, .003), (.045, .008), (.057+.009*lobe, .006))])
        grid("Blouse", "Bib ruffle", lace, rows, "chest", wrap=False, flip=sign < 0)
        piping("Blouse", "Tuck", blush, [row[0] for row in rows], .0025, "chest")
        piping("Blouse", "Bib embroidery", blush, [row[-1] for row in rows], .002, "chest")
        piping("Blouse", "Rear placket", blush, [(.016*sign, .143, .817), (.016*sign, .149, .88),
                                                (.016*sign, .145, .93)], .0024, "chest")
        end = []
        for i in range(8):
            t = i/7
            end.append([front(sign*(.011 + .038*t + w*(.009+.007*t)), .966-.073*t+.006*w,
                              .025+.003*cos(w*pi/2)) for w in (-1, -.5, 0, .5, 1)])
        grid("Blouse", "Garnet ribbon", satin, end, "chest", wrap=False, flip=sign > 0)
    for i in range(3):
        z = .908-.033*i
        bead("Blouse", "Pearl setting", gold, front(0, z, .004), (.011, .007, .011), "chest")
        bead("Blouse", "Pearl", pearl, front(0, z, .009), (.007,)*3, "chest", steps=8)
        bead("Blouse", "Back button", gold, (0, .149, z-.002), (.008, .006, .008), "chest")

    # The clasp and the little embroidered blossom sit on the sloped yoke.
    at = frame((0, -.099, .962), pitch=.539)
    axes = (V((1, 0, 0)), at(0, 0)-at(0, 0, 1), at(0, 1)-at(0, 0))
    bead("Blouse", "Clasp seat", wine, at(0, 0, -.014), (.032, .022, .037), "chest", axes)
    stitch = frame(front(-.088, .954, .019), yaw=-.375, pitch=.535)
    blossom(stitch, (0, 0, .003), .016, .11, blush, section="Blouse", joint="chest")
    rim = [at(.032*cos(a), .039*sin(a), .006) for a in (tau*j/32 for j in range(32))]
    piping("Blouse", "Gold locket", gold, rim, .0051, "chest", True)
    for p in rim[::2]:
        bead("Blouse", "Milled edge", gold, p, (.0063,)*3, "chest", steps=8)
    bead("Blouse", "Cabochon", gem, at(0, 0, .009), (.028, .014, .034), "chest", axes, steps=24)
    bead("Blouse", "Glint", pearl, at(-.009, .013, .022), (.006, .002, .008), "chest", axes, steps=8)


def blouse():
    bodice = recut("connected blouse and sleeves", "Blouse", "Tea blouse", cream)
    # This is the active mesh during the layered export. Give the joined
    # garment its active UV channel before the printed trims are attached.
    bodice.data.uv_layers.new(name="Lawn", do_init=False)
    for uv in bodice.data.uv_layers.active.uv:
        uv.vector = (0, 0)
    sleeves(bodice)
    yoke(bodice.data)
