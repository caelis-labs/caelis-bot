"""Double puff sleeves with a fitted gusset, a lace bib and a round yoke."""
from math import cos, exp, pi, sin, tau

from mathutils import Vector as V
from mathutils.bvhtree import BVHTree

from ribbons import blossom, frame
from sewing import (bead, blush, cream, eyelet, gem, gold, grid, lace, pearl, piping,
                    recut, rose, satin, sections, unwrap, weights, wine)


def sleeves(blouse):
    mesh = blouse.data
    assert len(mesh.vertices) == 1762 + 2*17*40
    # Use the clearance of the Star Witch armscye and turned cuff on the
    # same body. Recut the upper and lower gather on either side of the elbow.
    for v in mesh.vertices:
        p = v.co
        ease = exp(-((abs(p.x)-.162)/.037)**2 - ((p.z-.905)/.048)**2 - ((p.y-.016)/.046)**2)
        p.x += (.019 if p.x > 0 else -.019)*ease
        p.y += .68*(p.y-.016)*ease
    for side, sign, start in (("L", 1, 1762), ("R", -1, 2442)):
        upper, forearm = "upper_arm." + side, "forearm." + side
        gusset = []
        for i in range(9):
            a = (i/8-.5)*(pi-.08)
            gusset.append([(.169*sign+.03*cos(a)*cos(b), .01+.042*cos(a)*sin(b), .902+.039*sin(a))
                           for b in (tau*j/20 for j in range(20))])
        grid("Blouse", "Underarm " + side, cream, gusset, [{"chest": .43, upper: .57}]*180, cap=True)
        lift = V((.006*sign, .002, .006))
        fullness = (0, .056, .24, .288, .225, .026, -.026, -.012, 0, .046,
                    .193, .28, .346, .338, .186, .025, 0)
        for row, amount in enumerate(fullness):
            offset = start + row*40
            verts = mesh.vertices[offset:offset+40]
            center = sum((v.co for v in verts), V())/40
            for j, v in enumerate(verts):
                delta = v.co-center
                back = min(1, max(0, delta.y/.046))
                v.co += delta*amount*(1-back)*(1+.18*cos(8*tau*j/40))
                if row >= 12:
                    v.co += (lift + (v.co-center)*.285)*((row-11)/5)**1.5

        # Gather the puff into a narrow ring. Follow the elbow weights at
        # the seam, so the lace turns with the actual cuff and upper sleeve.
        trim, skin = [], []
        for i, factor in enumerate((1.037, 1.046, 1.19, 1.24)):
            offset = start + (5 if i == 0 else 6)*40
            vs = mesh.vertices[offset:offset+40]
            center = sum((v.co for v in vs), V())/40
            ring = []
            for j, v in enumerate(vs):
                lobe = (.5-.5*cos(8*tau*j/40))**.5
                shift = (0, -.003, .002, .008+.012*lobe)[i]
                ring.append(center + (v.co-center)*(factor+.026*lobe) + V((sign, -.13, -1))*shift)
                skin.append(weights(blouse, v))
            trim.append(ring)
        obj = grid("Blouse", "Sleeve lace " + side, eyelet, trim, skin, flip=sign < 0)
        unwrap(obj, 40, repeat=8)
        piping("Blouse", "Puff binding", blush, trim[1], .003, skin[40:80], True)

        cuff = recut("wrist binding " + side, "Cuffs", "Gather " + side, blush)
        for row in range(6):
            vs = cuff.data.vertices[32*row:32*(row+1)]
            center = sum((v.co for v in vs), V())/32
            for v in vs:
                v.co += lift + V((.006*sign, -.0015, -.005))*row/5 + (v.co-center)*.259
        # Close the underside of the gather around the wrist, then flare
        # the lace over it. Leave fingers visible when presenting the plane.
        rim = [v.co.copy() for v in cuff.data.vertices[160:192]]
        axis = sum(rim, V())/32
        facing, frill = [rim], [rim]
        for width, advance in ((.82, .004), (.67, .003), (.50, .001), (.21, -.004), (.014, -.006)):
            offset = V((sign, -.23, -.73))*advance
            offset.y += (1-width)*.018
            facing.append([axis + offset + (p-axis)*width for p in rim])
        grid("Cuffs", "Facing " + side, cream, facing, forearm, flip=sign > 0)
        for k, (radius, length) in enumerate(((1.12, .003), (1.265, .011), (1.31, .019))):
            row = []
            for j, p in enumerate(rim):
                lobe = (.5-.5*cos(tau*j/4))**.55
                # The fingertips come back over the dorsal edge in a wave.
                dorsal = max(0., min(1., (p.y-axis.y)/.036))
                # The other hand folds across the upper scallops while
                # putting down the paper plane. Shorten just those lobes.
                upper = max(0., min(1., (p.z-axis.z)/.03))
                free = 1 - max(.72*dorsal, .91*upper)
                shift = V((sign, -.23, -.73))*(length + .004*k*lobe)*free
                flare = 1 + (radius+.034*k*lobe-1)*(1-.53*upper)
                row.append(axis + (p-axis)*flare + shift)
            frill.append(row)
        obj = grid("Cuffs", "Wrist lace " + side, eyelet, frill, forearm, flip=sign > 0)
        unwrap(obj, 32, repeat=8)
        piping("Cuffs", "Wrist piping", rose, frill[1], .0022, forearm, True)

    # The working pose folds the right hand under the cheek. Cut the outer
    # corner of both cuffs on the bias. Apply the same ease to the sleeve,
    # lining, wrist lace and piping so their shared edges stay together.
    for piece in (blouse, *sections["Cuffs"].objects):
        for v in piece.data.vertices:
            p = v.co
            excess = abs(p.x) - .415 - .23*(p.y+.05) - .21*(p.z-.755)
            if excess > 0:
                p += V((-1 if p.x > 0 else 1, .23, .65)) * (.56*excess)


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
