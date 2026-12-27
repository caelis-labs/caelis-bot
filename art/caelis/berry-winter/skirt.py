"""A seamed bell and six raised, individually skinned strawberries."""
from math import atan2, cos, floor, sin, tau
from mathutils import Vector as V

from atelier import brass, cord, cream, floss, leaf, mesh, pine, plaid, recut, unwrap, velvet, wine

COLUMNS, ROWS = 144, 24
BACK = 36


def tartan(data):
    # The horizontal threads traverse the *surface* of each pleat. Measure
    # the open width at the hem and use that pattern up to the gathered waist.
    assert len(data.vertices) == COLUMNS*ROWS
    hem = [v.co for v in data.vertices[-COLUMNS:]]
    hem = hem[BACK:] + hem[:BACK+1]
    length = [0.]
    for a, b in zip(hem, hem[1:]):
        length.append(length[-1] + (b-a).length)
    # The weft follows the hem undulation. Average all vertical sections so
    # the horizontal checks keep their pitch across the flare.
    drop = [0.]
    for i in range(1, ROWS):
        distances = [(data.vertices[j].co-data.vertices[j-COLUMNS].co).length
                     for j in range(i*COLUMNS, (i+1)*COLUMNS)]
        drop.append(drop[-1] + sum(distances)/COLUMNS)

    def sett(face):
        cols = [(idx-BACK) % COLUMNS for idx in face.vertices]
        crossed = COLUMNS-1 in cols
        return [(.50 + 16*length[COLUMNS if crossed and j == 0 else j]/length[-1],
                 .51 - drop[idx//COLUMNS]/.121)
                for idx, j in zip(face.vertices, cols)]
    unwrap(data, sett)


def strawberry(obj, col, row, scale, tilt):
    # Stay on the cloth even across a flute. Transfer both position and
    # influences from the same four dress vertices to each embroidery stitch.
    def cloth(x, y, height):
        u = col + scale*(x*cos(tilt)-y*sin(tilt))*2.02
        v = row - scale*(x*sin(tilt)+y*cos(tilt))*2.22
        point, normal, weights = V(), V(), {}
        for j in (floor(u), floor(u)+1):
            for i in (floor(v), floor(v)+1):
                vertex = obj.data.vertices[i*COLUMNS+j]
                amount = (1-abs(j-u))*(1-abs(i-v))
                point += vertex.co*amount
                normal += vertex.normal*amount
                for group in vertex.groups:
                    bone = obj.vertex_groups[group.group].name
                    weights[bone] = weights.get(bone, 0.) + group.weight*amount
        return point + normal.normalized()*height, weights

    def patch(name, mat, outline, base, relief):
        points, faces, weights, uv = [], [], [], []

        def add(x, y, height):
            point, skin = cloth(x, y, height)
            points.append(point)
            weights.append(skin)
            if mat == floss:
                uv.append((.5+x*.47, .55+y*.49))

        n = len(outline)
        center = sum(outline, V((0, 0)))/n
        add(*center, base+relief)
        for row, factor in enumerate((.45, .78, 1)):
            for j, tip in enumerate(outline):
                add(*center.lerp(tip, factor), base + relief*(1-factor**2))
                a, b = 1+row*n+j, 1+row*n+(j+1) % n
                faces.append((0, a, b) if row == 0 else (a-n, a, b, b-n))
        obj = mesh("Embroidery", name, mat, points, faces, weights)
        if uv:
            unwrap(obj.data, lambda face: [uv[i] for i in face.vertices])

    def oval(x, y, rx, ry, angle=0):
        a = V((cos(angle), sin(angle)))
        b = V((-a.y, a.x))
        return [V((x, y)) + a*(rx*cos(t)) + b*(ry*sin(t)) for t in (tau*j/9 for j in range(9))]

    berry = [V((cos(a)*(.88 + .30*sin(a)), .94*sin(a)-.07-.09*max(0., sin(a))**6))
             for a in (tau*j/24 for j in range(24))]
    patch("Blanket stitch", velvet, [p*1.105 for p in berry], .0018, .0032)
    patch("Strawberry", floss, berry, .0039, .0062)
    for x, y in ((-.48, .27), (0, .35), (.48, .27), (-.27, -.15), (.27, -.15), (0, -.57)):
        patch("Seed", brass, oval(x, y, .075, .13, -.32*x), .0107-.003*(x*x+y*y), .0018)
    for j in range(-2, 3):
        a = -.66*j
        p = V((sin(a), cos(a)))
        q = V((p.y, -p.x))
        center = V((0, .79)) + p*.36
        edge = [center + p*(.49*sin(b)) + q*(.219*cos(b)**3) for b in (tau*k/12 for k in range(12))]
        patch("Calyx", leaf if j%2 == 0 else pine, edge, .0085, .0038)


def skirt():
    for source, name, mat in (
        ("sage flared skirt", "Pleated tartan", plaid),
        ("cream gathered petticoat", "Vanilla frill", cream),
        ("garden hem turn", "Bound hem", velvet),
    ):
        obj = recut(source, "Skirt", name, mat)
        for vertex in obj.data.vertices:
            x, y, z = vertex.co
            t = min(1., max(0., (.782-z)/.275))
            angle = atan2((y-.025)*1.32, x)
            flutes = t**1.75*(.025*cos(16*angle) - .010*cos(32*angle))
            vertex.co.x += x*(.097*t**1.4+flutes)
            vertex.co.y += (y-.025)*((.094 if y < .025 else -.035)*t**1.5+flutes)
            vertex.co.z -= .038*t
            if mat == cream:
                vertex.co.z -= max(0., (.497-z)*.16)
        obj.data.update()
        if mat == plaid:
            tartan(obj.data)
            for side in (-1, 1):
                for dx, row, size, tilt in ((9, 18.55, 1.05, .11), (15, 17.4, .92, .24), (21.5, 16.1, .97, .04)):
                    strawberry(obj, 108+side*dx, row, size, side*tilt)

    belt = recut("gathered waist", "Skirt", "Wine sash", wine)
    for i in (1, 5):
        path = [v.co for v in belt.data.vertices[72*i:72*(i+1)]]
        cord("Skirt", "Belt edge", velvet, path, .0027, "pelvis", closed=True)
    border = [(-.031, .160, .785), (.031, .160, .785), (.031, .151, .813), (-.031, .151, .813)]
    cord("Skirt", "Rear slide", brass, border, .004, "pelvis", closed=True)
    cord("Skirt", "Slide pin", brass, [(0, .161, .785), (0, .152, .813)], .003, "pelvis")
