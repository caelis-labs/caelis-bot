"""Bias-cut ribbon loops, forked ends and curled five-petal Kanzashi."""
from math import cos, pi, sin, tau

from mathutils import Vector as V
from mathutils.bvhtree import BVHTree

from sewing import (bead, blush, cream, gold, grid, pearl, piping, rose,
                    satin, scene, wine)


def frame(origin, yaw=0, tilt=0, pitch=0):
    right = V((cos(yaw), sin(yaw), 0))
    up = V((-sin(yaw)*sin(pitch), cos(yaw)*sin(pitch), cos(pitch)))
    normal = right.cross(up)
    horizontal = right*cos(tilt) + up*sin(tilt)
    vertical = up*cos(tilt) - right*sin(tilt)

    def at(u, v, depth=0):
        return V(origin) + horizontal*u + vertical*v + normal*depth

    return at


def bow(section, name, joint, at, size, cloth, edge, tails=0, hair=False, drape=None):
    """A compressed fabric tube with a pinched inner fold and turned outer edge."""
    def p(u, v, d):
        return at(u*size, v*size, d*size)

    for sign in (-1, 1):
        loop = []
        for i in range(17):
            t = i/16
            half = .123 + .375*sin(t*1.84) - .060*t**8
            ring = []
            for j in range(24):
                a = tau*j/24
                u = .091 + .904*t + .051*sin(pi*t)*cos(a) - .109*cos(a)**4*t**4
                v = .084*t + half*cos(a)
                d = .12 + .106*sin(pi*t) + (.058 + .17*t - .095*t**5)*sin(a)
                d -= .151*max(0, sin(a))**12*sin(t*pi)
                d += .043*cos(3*pi*cos(a))*t*(1-t)*sin(a)
                if hair:
                    d -= (.255 if sign < 0 else .155)*t*t
                ring.append(p(sign*u, v, d))
            loop.append(ring)
        grid(section, name + " loop", cloth, loop, joint, flip=sign < 0)
        piping(section, name + " rolled lip", edge, loop[-1], .022*size, joint, True)
        for j in (2, 10):
            piping(section, name + " selvedge", edge, [row[j] for row in loop], .016*size, joint)
        if not tails:
            continue
        rows, skin = [], []
        for i in range(17):
            t = i/16
            row = []
            for j in range(9):
                s = j/4-1
                x = .044 + (.47 if sign == 1 else .38)*sin(1.35*t) + s*(.16 + .13*t)
                y = -.06 - tails*t*(1-sign*.078) + .196*t**7*(1-abs(s)) + .091*s*t
                # Sweep the waist ends forward over the bell. Let the barrette
                # tails curve back from the eyes along the temple instead.
                d = .06 + .055*cos(s*2.6) + .101*sin(pi*t)
                point = p(sign*x, y, d)
                if drape:
                    hit = drape.ray_cast(V((point.x, -1, point.z)), V((0, 1, 0)))[0]
                    assert hit is not None
                    point.y = hit.y - (.009 + .012*(1-t) + .004*cos(s*pi) + .004*sin(pi*t))
                    skin.append({"pelvis": 1-.181*t*t, "skirt.L": .181*t*t})
                else:
                    point += V((.013, .034, .012))*t*t
                row.append(point)
            rows.append(row)
        grid(section, name + " fork", cloth, rows, joint if hair else skin, wrap=False, flip=sign > 0)
        for col in (0, 8):
            piping(section, name + " binding", edge, [r[col] for r in rows],
                   size*.02, joint if hair else skin[col::9])
        piping(section, name + " bias cut", edge, rows[-1], size*.021, joint if hair else skin[-9:])
        if hair:
            for col in (1, 7):
                piping(section, "Silk inset", cream, [r[col] for r in rows[5:]], size*.012, joint)
            for i in (12, 14):
                bead(section, "Pearl stitch", pearl, rows[i][4], (.0045,)*3, joint, steps=8)
            # Raised thread follows the pleat vertex by vertex. A straight
            # chord disappears into the silk in the 3/4 view.
            thread = at(0, 0, .0021) - at(0, 0, 0)
            for slope in (-1, 1):
                stitch = [rows[13+k][4+slope*k]+thread for k in range(-2, 3)]
                piping(section, "Point lace", cream, stitch, .00155, joint)
    axes = ((at(1, 0)-at(0, 0)), (at(0, 0)-at(0, 0, 1)), (at(0, 1)-at(0, 0)))
    bead(section, name + " knot", cloth, p(0, 0, .232),
         (size*.206, size*.161, size*.227), joint, axes, steps=16)


def blossom(at, center, radius, angle, material, *, section="Barrette", joint="head"):
    """Raised notched petals. Rim and vein share the petal's local coordinates."""
    u, v, depth = center
    for j in range(5):
        a = angle + tau*j/5
        rows = []
        for i in range(9):
            t = i/8
            row = []
            for k in range(9):
                s = k/4-1
                breadth = s*(.048 + .331*sin(2.28*t))
                length = .045 + .966*t - (.21*abs(s)**3 + .138*max(0, 1-2.3*abs(s)))*t**4
                h = .018 + .249*t - .084*t*t + .094*s*s*t + .024*sin(j*3+t*3)
                row.append(at(u + radius*(breadth*cos(a) - length*sin(a)),
                              v + radius*(breadth*sin(a) + length*cos(a)), depth + h*radius))
            rows.append(row)
        grid(section, "Cherry petal", material, rows, joint, wrap=False)
        piping(section, "Petal margin", rose, [row[0] for row in rows] + rows[-1][1:-1]
               + [row[-1] for row in reversed(rows)], radius*.024, joint)
        tip = at(u-radius*.355*sin(a), v+radius*.355*cos(a), depth+radius*.201)
        piping(section, "Filament", gold, [at(u, v, depth+radius*.14), tip], .022*radius, joint)
        bead(section, "Anther", gold, tip, (radius*.06,)*3, joint, steps=8)
    bead(section, "Pollen heart", gold, at(u, v, depth+radius*.14), (.157*radius,)*3, joint)


def barrette():
    # Project the seat onto the *actual* left forelock, not a sphere around the head.
    vertices, faces = [], []
    for obj in scene.objects:
        if obj.get("caelisLayer") == "hair" and obj.type == "MESH":
            n = len(vertices)
            vertices.extend(obj.matrix_world @ v.co for v in obj.data.vertices)
            faces.extend(tuple(n+i for i in f.vertices) for f in obj.data.polygons)
    hair = BVHTree.FromPolygons(vertices, faces)
    hit = hair.ray_cast(V((.382, -1, 1.679)), V((0, 1, 0)))[0]
    assert hit and -.34 < hit.y < -.27
    at = frame(hit + V((0, -.021, 0)), .72, .302, .167)
    bead("Barrette", "Hairslide", satin, hit, (.048, .04, .038), "head")
    bow("Barrette", "Sakura", "head", at, .155, rose, satin, 1.33, hair=True)
    blossom(at, (-.006, .01, .059), .078, -.17, cream)
    blossom(at, (-.073, .087, .045), .046, .3, blush)
    piping("Barrette", "Pearl spray", gold, [at(0, .01, .025), at(-.047, .046, .032),
                                               at(-.073, .087, .045), at(-.116, .093, .045)], .004, "head")
    bead("Barrette", "Dewdrop", pearl, at(-.116, .093, .045), (.016,)*3, "head")


def sash(panel):
    tree = BVHTree.FromPolygons([v.co for v in panel.vertices], [p.vertices[:] for p in panel.polygons])
    at = frame((.077, -.105, .795), .282, .042)
    bow("Sash", "Rosewood", "pelvis", at, .091, satin, wine, 1.40, drape=tree)
    # Small center-back fastening hidden by the released long hair.
    for sign in (-1, 1):
        piping("Sash", "Clasp", gold, [(sign*.018, .153, .789), (sign*.018, .154, .805),
                                        (sign*.002, .156, .805), (sign*.002, .158, .791),
                                        (sign*.018, .153, .789)], .0028, "pelvis")
    bead("Sash", "Clasp stud", pearl, (0, .16, .797), (.007,)*3, "pelvis")
