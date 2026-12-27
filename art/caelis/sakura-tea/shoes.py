"""Pink patent Mary Janes with inset opening, instep strap and outside buckle."""
from math import cos, pi, sin, tau

from mathutils import Vector as V

from ribbons import bow, frame
from sewing import (blush, eyelet, gold, grid, lace, leather, piping, rose,
                    satin, sole, unwrap, wine)


def shoes(side, sign):
    foot, knee = "foot." + side, "knee." + side
    x = sign*.119

    def ring(rx, ry, y, z, slope=0, ruffle=0, lobes=0):
        row = []
        for i in range(48):
            a = tau*i/48
            r = 1 + ruffle*cos(8*a)
            row.append(V((x + rx*cos(a)*r, y + ry*sin(a)*r, z + slope*sin(a)
                          - lobes*(.5-.5*cos(8*a))**.5)))
        return row

    def shoe(title, mat, profile, cap=False):
        rows = [ring(*dims) for dims in profile]
        grid("Shoes", title + " " + side, mat, rows, foot, cap=cap)
        return rows

    base = shoe("Stacked sole", sole, [
        (.076, .114, -.019, .001), (.081, .118, -.019, .005),
        (.083, .120, -.019, .020), (.082, .119, -.019, .024)], True)
    piping("Shoes", "Welt", satin, base[-1], .0037, foot, True)
    upper = shoe("Mary Jane", leather, [
        (.081, .119, -.019, .021), (.084, .122, -.019, .034),
        (.085, .122, -.019, .056), (.084, .119, -.018, .074, .003),
        (.081, .111, -.013, .086, .005), (.075, .104, -.009, .094, .005),
        (.069, .093, 0, .102, .004), (.064, .083, .008, .105, .005),
        (.061, .079, .008, .099, .006)])
    piping("Shoes", "Top binding", satin, upper[-2], .0035, foot, True)

    # Carry the stocking over the toe and inside the opening. The change
    # from foot to shin completes at the bottom of the calf (z = .170).
    # Otherwise the lower calf leaves the stocking when the toe turns.
    sock, skin = [], []
    for dims, influence in (
        ((.065, .095, -.006, .076), 0), ((.065, .09, -.004, .102), 0),
        ((.064, .083, .001, .109), 0), ((.063, .073, .011, .118), 0),
        ((.062, .064, .021, .136), 0), ((.064, .062, .025, .151), .42),
        ((.065, .063, .025, .164), .96), ((.066, .062, .025, .19), 1),
        ((.068, .065, .025, .227), 1),
        ((.070, .066, .025, .258), 1), ((.069, .066, .025, .29), 1),
        ((.068, .065, .025, .294), 1), ((.056, .05, .025, .295), 1)):
        sock.append(ring(*dims))
        skin.extend([{knee: influence, foot: 1-influence}]*48)
    grid("Stockings", "Silk sock " + side, lace, sock, skin)
    ruffle = [ring(*dims) for dims in (
        (.070, .068, .025, .288), (.074, .071, .025, .28, 0, .025),
        (.082, .079, .025, .264, 0, .06, .004), (.084, .081, .025, .26, 0, .07, .01))]
    obj = grid("Stockings", "Sock lace " + side, eyelet, ruffle, knee, flip=True)
    unwrap(obj, 48, repeat=8)
    piping("Stockings", "Garter", blush, ruffle[0], .004, knee, True)

    # Follow the stocking as it turns onto the shin. Both edges climb
    # over the instep, so the band is readable from the front and in profile.
    strap = []
    for i in range(21):
        a = pi*i/20
        strap.append([V((x+(.078-.011*sin(a))*cos(a), -.023-.024*sin(a)+d*(1-.44*sin(a)),
                         .083+(.057+.61*d)*sin(a)+.002*(1-(d/.016)**2)))
                      for d in (-.016, -.008, 0, .008, .016)])
    grid("Shoes", "Instep strap " + side, leather, strap, foot, wrap=False)
    for i in (0, -1):
        piping("Shoes", "Strap edge", satin, [r[i] for r in strap], .0025, foot)
    at = frame((x+sign*.077, -.032, .099), sign*1.16, -.23*sign)
    piping("Shoes", "Buckle " + side, gold, [at(u, v) for u, v in
           ((-.017, -.014), (.017, -.014), (.017, .014), (-.017, .014))], .004, foot, True)
    bow("Shoes", "Toe bow " + side, foot, frame((x, -.100, .088), pitch=.565),
        .049, rose, satin)
