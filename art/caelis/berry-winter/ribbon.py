"""The small silk tie and the single left-temple holly clip."""
from math import cos, pi, sin, tau
from mathutils import Vector as V

from atelier import bead, cord, cream, grid, leaf, pine, plaid, red, silk, unwrap, velvet, wine


def holly(at):
    # Each leaf has a curved spine, a cupped cross-section and three toothed pairs.
    for sign, angle, length in ((-1, .52, .138), (1, .65, .149)):
        rows = []
        widths = (.004, .018, .036, .028, .032, .046, .033, .031, .038, .022, .015, .001)
        for i, width in enumerate(widths):
            t = i/(len(widths)-1)
            row = []
            for k in range(-4, 5):
                edge = k/4
                u = width*edge
                v = t*length + (.010*abs(edge)**2 if i in (2, 5, 8) else 0.)
                x = sign*(.009 + sin(angle)*v) + cos(angle)*u
                y = .018 + cos(angle)*v - sign*sin(angle)*u
                row.append(at(x, y, .065 + .016*sin(pi*t) - .009*edge**2 - .036*t))
            rows.append(row)
        grid("Holly", "Serrated leaf", pine, rows, "head", open_edge=True)
        cord("Holly", "Midrib", leaf, [r[4] for r in rows], .0027, "head")
        for i in (2, 5, 8):
            for j in (0, 8):
                cord("Holly", "Leaf vein", leaf, [rows[i-1][4], rows[i][j]], .0014, "head")
    for x, y, d, radius in ((0, .033, .070, .0275), (.028, -.011, .071, .029), (-.026, -.014, .071, .031)):
        center = at(x, y, d)
        bead("Holly", "Winter berry", red, center, (radius,)*3, "head", 20)
        bead("Holly", "Berry glint", cream, center+V((-.005, -radius*.88, radius*.42)), (.005,)*3, "head", 8)


def bow(clip=False):
    if clip:
        origin, yaw, tilt, scale = (.384, -.322, 1.696), .40, .193, .948
        section, bone, mat = "Holly", "head", plaid
    else:
        origin, yaw, tilt, scale = (0, -.122, .968), 0., 0., .605
        section, bone, mat = "Bodice", "chest", silk
    across, up = V((cos(yaw), sin(yaw), 0)), V((0, 0, 1))
    front = across.cross(up)
    h = across*cos(tilt) + up*sin(tilt)
    z = up*cos(tilt) - across*sin(tilt)

    def at(x, y, d):
        if clip:
            # Follow the temple. A flat ribbon sticks past the fringe in
            # the opposite profile and obscures the eyebrow when turning.
            d = .54*d - .30*x*x - .20*y*y
        else:
            d -= 1.16*x*x + .78*min(0., y)**2
        return V(origin) + scale*(h*x + z*y + front*d)

    for sign in (-1, 1):
        # Fold the fabric back at the outside of each loop, leaving the end open.
        rows = []
        for i in range(17):
            t = i/16
            width = .019 + (.058 if clip else .044)*sin(1.87*t)
            row = []
            for j in range(32):
                a = tau*j/32
                u = cos(a)
                x = sign*(.014 + .150*t + .009*u*t - .010*u**2*t**4)
                y = (.017 if clip else -.020)*t + width*u + .011*sin(t*pi)
                d = .021 + .035*sin(pi*t) + (.012 + .021*t)*sin(a)
                d -= .014*(1-t)**2*cos(2*pi*u)
                row.append(at(x, y, d))
            rows.append(row)
        obj = grid(section, "Ribbon loop", mat, rows, bone, flip=sign < 0)
        if clip:
            def loop_uv(face):
                seam = any(i % 32 == 31 for i in face.vertices)
                return [(.08 + i//32*.086, (32 if seam and i%32 == 0 else i%32)/16+.11)
                        for i in face.vertices]
            unwrap(obj.data, loop_uv)
        cord(section, "Folded selvedge", wine if clip else velvet, rows[-1], .0034*scale, bone, closed=True)

        rows = []
        for i in range(17):
            t = i/16
            row = []
            for j in range(-6, 7):
                u = j/6
                width = (.027+.024*t) if clip else (.020+.018*t)
                x = sign*(.012 + (.106 if clip else .065)*sin(1.16*t) + u*width)
                y = -.01 - (.189 if clip else .165)*t + .011*u*t
                y += .041*t**5*(1-abs(u)) if clip else -.013*t**5*(1-abs(u))
                d = .004 + (.028 if clip else .011)*sin(pi*t*.83) + .009*cos(u*pi/2)
                row.append(at(x, y, d))
            rows.append(row)
        tail = grid(section, "Notched tail" if clip else "Ribbon tail", mat, rows, bone,
                    flip=sign > 0, open_edge=True)
        if clip:
            unwrap(tail.data, lambda f: [(.11+i%13*.071, .57-i//13*.116) for i in f.vertices])
        cord(section, "Tail edge", wine if clip else velvet,
             [r[0] for r in rows] + rows[-1][1:-1] + [r[-1] for r in reversed(rows)], .0027*scale, bone)
    bead(section, "Wrapped knot", wine if clip else silk, at(0, 0, .034),
         (.036*scale, .027*scale, .046*scale), bone, 16)
    if clip:
        bead(section, "Clip pad", velvet, at(0, 0, -.049), (.047, .045, .045), bone)
        holly(at)
