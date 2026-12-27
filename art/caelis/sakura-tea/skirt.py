"""Cut the front, bias trims, under-ruffle and petticoat from one posed hem."""
from math import cos, sin, tau

from mathutils import Vector as V

from ribbons import sash
from sewing import eyelet, fruit, grid, piping, recut, rose, satin, unwrap, weights, wine


def skirt():
    panel = recut("sage flared skirt", "Skirt", "Orchard overskirt", fruit)
    count = 144
    assert len(panel.data.vertices) == count*24
    for i, v in enumerate(panel.data.vertices):
        a, t = tau*(i % count)/count, (i//count)/23
        # The front can flare farther than the back. Keep room under the
        # hair and preserve the stock waist and weight progression.
        flute = .028*cos(16*a + .24)*t**1.35
        v.co.x *= 1 + .057*t**1.45 + flute
        v.co.y += (v.co.y-.025)*((.092 if v.co.y < .025 else -.073)*t**1.5 + flute)
        v.co.z += t*(.008 + .003*cos(8*a)) + .27*(.793-.296*t - v.co.z)
    unwrap(panel, count, seam=36)
    rim = panel.data.vertices[-count:]
    skin, points = [], []
    for i, v in enumerate(rim):
        nxt = rim[(i+1) % count]
        w0, w1 = weights(panel, v), weights(panel, nxt)
        skin.extend((w0, {b: (w0.get(b, 0)+w1.get(b, 0))/2 for b in sorted(w0.keys() | w1.keys())}))
        points.extend((v.co.copy(), v.co.lerp(nxt.co, .5)))

    def row(width, depth, fall, gather=0, scallop=0):
        result = []
        for j, p in enumerate(points):
            a = tau*j/len(points)
            r = gather*cos(24*a+.35)
            # 36 eight-segment cutwork scallops. Sew both edges in register.
            lobe = (.5-.5*cos(36*a))**.45
            result.append(p + V(((width+r)*cos(a), (depth+r)*sin(a),
                                 -fall-scallop*lobe + .38*gather*sin(24*a))))
        return result

    def flounce(name, material, pattern):
        rows = [row(*dims) for dims in pattern]
        obj = grid("Skirt", name, material, rows, skin*len(rows), flip=True)
        if material == eyelet:
            unwrap(obj, len(points), 72, 36)
        return rows

    flounce("Overskirt lace", eyelet, [
        (-.005, -.005, -.006), (.001, 0, .002),
        (.005, .002, .012, .001, .004), (.005, .001, .014, .001, .012)])
    # Tuck the second tier inside the first, then roll it back under itself.
    bottom = flounce("Rose flounce", rose, [
        (-.041, -.037, -.032), (-.028, -.028, .008, .004),
        (-.013, -.016, .032, .006), (.006, -.006, .05, .009),
        (.007, -.004, .061, .007), (.006, -.006, .065, .007),
        (.002, -.012, .065, .007)])
    piping("Skirt", "Rolled hem", satin, bottom[-2], .0026, skin, True)
    flounce("Petticoat lace", eyelet, [
        (-.012, -.019, .056, .007), (.002, -.011, .064, .007),
        (.007, -.005, .076, .007, .005), (.009, -.003, .087, .007, .012)])

    belt = recut("gathered waist", "Sash", "Rosewood waistband", satin)
    for v in belt.data.vertices:
        v.co.z = .798 + 1.15*(v.co.z-.798)
    for i in (1, 5):
        piping("Sash", "Sash binding", wine, [v.co for v in belt.data.vertices[72*i:72*(i+1)]],
               .0022, "pelvis", True)
    sash(panel.data)
