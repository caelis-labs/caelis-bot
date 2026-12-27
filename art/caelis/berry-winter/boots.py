"""Round-toe boots with a rolled shearling collar, laces and ribbed socks."""
from math import cos, pi, sin, tau
from mathutils import Vector as V

from atelier import bead, brass, cord, cream, grid, lace, sole, suede, wool


def boot(side, sign):
    foot, knee = "foot."+side, "knee."+side
    x = sign*.119

    def section(rx, ry, y, z, flute=0., n=48):
        points = []
        for i in range(n):
            a = tau*i/n
            r = 1+flute*cos(16*a)
            points.append(V((x+rx*r*cos(a), y+ry*r*sin(a), z)))
        return points

    def part(name, material, shape, cap=False):
        rows = [section(*row) for row in shape]
        grid("Boots", name+" "+side, material, rows, foot, cap=cap)
        return rows

    base = part("Outsole", sole, (
        (.077, .114, -.022, .001), (.082, .119, -.022, .005), (.084, .121, -.022, .022),
        (.083, .12, -.022, .032), (.079, .116, -.022, .036),
    ), True)
    cord("Boots", "Welt", lace, base[-2], .0029, foot, closed=True)
    upper = part("Lace-up boot", suede, (
        (.080, .115, -.022, .03), (.085, .12, -.022, .045), (.083, .118, -.021, .063),
        (.079, .113, -.018, .078), (.076, .103, -.011, .093), (.074, .088, .004, .108),
        (.072, .074, .018, .12), (.072, .070, .025, .133), (.072, .071, .025, .152),
        (.074, .072, .025, .171), (.078, .075, .025, .194), (.077, .074, .025, .208),
    ))
    for k in (-1, 1):
        seam = [ring[36+k*j] for ring, j in zip(upper, (9, 9, 9, 9, 8, 6, 5, 5, 5, 5, 6, 6))]
        cord("Boots", "Quarter seam", sole, seam, .0017, foot)
        heel = [ring[12+k*j] for ring, j in zip(upper, (9, 9, 8, 7, 6, 5, 3))]
        cord("Boots", "Heel seam", sole, heel, .002, foot)
    # Fit eyelets along the curved instep. Each lace crosses in front.
    lace_rows = ((.025, -.077, .110), (.026, -.046, .126), (.027, -.042, .15), (.029, -.044, .174))
    for j, (dx, y, z) in enumerate(lace_rows):
        for k in (-1, 1):
            anchor = V((x+k*dx, y, z))
            bead("Boots", "Eyelet", brass, anchor, (.009, .005, .009), foot, 8)
            if j:
                a, b, c = lace_rows[j-1]
                end = V((x-k*a, b, c))
                path = [anchor.lerp(end, t/8)+V((0, -(.006+.0019*k)*sin(pi*t/8)-.003, 0))
                        for t in range(9)]
                cord("Boots", "Cross lace", lace, path, .0047, foot)
    for k in (-1, 1):
        path = [(x+k*.043*sin(pi*t/16), -.053-.008*sin(pi*t/16),
                 .172+.014*sin(t*tau/16)-.01*sin(pi*t/16)) for t in range(17)]
        cord("Boots", "Lace loop", lace, path, .0051, foot)
        cord("Boots", "Lace end", lace,
             [(x, -.061, .173), (x+k*.016, -.069, .157), (x+k*.018, -.071, .133)], .0046, foot)
    bead("Boots", "Lace knot", lace, (x, -.063, .174), (.012, .011, .01), foot)

    # Uneven scallops on the continuous outer roll, avoiding separate tufts
    # that could separate on a running foot.
    roll, weights = [], []
    for j in range(21):
        t = pi+tau*j/20
        row = []
        for i in range(96):
            a = tau*i/96
            pile = .0034*sin(11*a+t)+.0016*cos(17*a-3*t)+.0012*sin(5*a+4*t)
            # The outer pile has volume. The inside follows the sock
            # instead of curving all the way back through the ankle.
            r = .079 + (.017+pile if cos(t) > 0 else .007)*cos(t)
            z = .211+(.032+pile)*sin(t)
            row.append((x+r*cos(a), .025+(r-.002)*sin(a), z))
            q = max(0., (z-.21)/.055)
            weights.append({foot: 1-q, knee: q})
        roll.append(row)
    grid("Boots", "Shearling roll "+side, wool, roll, weights)
    socks, weights = [], []
    for z, radius, rib in ((.161,.059,0), (.215,.064,0), (.239,.068,.022),
                           (.287,.072,.052), (.303,.075,.046), (.307,.075,.021), (.307,.064,0)):
        ring = section(radius, radius-.002, .025, z, rib, 64)
        socks.append(ring)
        q = min(1., max(0., (z-.21)/.055))
        weights.extend([{foot: 1-q, knee: q}]*len(ring))
    grid("Boots", "Ribbed sock "+side, cream, socks, weights)
    # Turn the binding in against the calf. Without this return the camera
    # can see down inside the loose ribbing when the pet swings forward.
    grid("Boots", "Sock facing "+side, cream,
         [socks[-1], section(.046, .044, .025, .305, n=64)], knee)
