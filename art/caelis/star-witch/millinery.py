"""Off-center folded witch hat, suspended star and pinned temple ornaments."""
from math import cos, pi, sin, tau, radians

from mathutils import Vector as V
from mathutils.bvhtree import BVHTree

from atelier import bead, bow, cord, crescent, gold, ink, loft, satin, scene, star, velvet

section = "Millinery"
bone = "head"


def hat():
    # Plane tangent to her left temple. A shallow curved flange nestles into
    # the crown. The brim itself stays clear of the forelock and curl.
    center = V((.283, -.136, 1.899))
    up = V((.466, -.2, .862)).normalized()
    across = V((up.z, 0, -up.x)).normalized()
    back = up.cross(across)

    def local(u, v, w):
        return center + u*across + v*back + w*up

    def brim(r, h):
        return [local(r*cos(a), .91*r*sin(a),
                      h + (.016*cos(2*a+.6) + .009*sin(3*a-.9) + .014*cos(a))*(r/.27)**2)
                for a in (tau*j/80 for j in range(80))]

    rings = [brim(r, h) for r, h in ((.081, -.087), (.132, -.063), (.143, -.033),
                                      (.185, -.023), (.243, -.023), (.272, -.021),
                                      (.277, -.015), (.277, -.006), (.272, 0),
                                      (.228, .002), (.183, .005), (.117, .005))]
    loft(section, "Rolled brim and seat", velvet, rings, bone)
    cord(section, "Gilt rolled edge", gold, brim(.276, -.006), .0056, bone, closed=True)
    cord(section, "Underside stitch", satin, brim(.249, -.023), .0034, bone, closed=True)

    def crown(u, z, width, angle):
        turn = radians(angle)
        x = across*cos(turn) - up*sin(turn)
        pivot = local(u, -.019 * u / .2, z)
        return [pivot + width*((1+.055*sin(4*a+4*z))*x*cos(a) + .9*back*sin(a))
                for a in (tau*j/48 for j in range(48))]

    rings = [crown(*k) for k in (
        (0, -.008, .166, 0), (-.002, .031, .161, 0), (-.004, .080, .14, -2),
        (-.009, .122, .123, -2), (-.011, .171, .107, -3), (-.007, .214, .093, 1),
        (.001, .239, .082, 9), (.009, .257, .066, 26), (.022, .267, .056, 56),
        (.043, .269, .052, 85), (.068, .267, .043, 103), (.084, .26, .034, 110),
        (.094, .26, .034, 94), (.116, .265, .032, 82), (.129, .266, .028, 96),
        (.153, .259, .020, 118), (.179, .243, .012, 130), (.197, .219, .005, 140))]
    loft(section, "Bent crown", velvet, rings, bone, ends=True)
    ribbon = [crown(-.003, h, w, 0) for h, w in
              ((.009, .171), (.018, .172), (.05, .161), (.075, .151), (.08, .148))]
    loft(section, "Velvet hatband", satin, ribbon, bone)
    for ring in (ribbon[1], ribbon[-2]):
        cord(section, "Hatband braid", gold, ring, .0037, bone, closed=True)
    end = local(.196, -.019, .219)
    bead(section, "Tip bell", gold, end, (.011, .011, .011), bone)
    cord(section, "Pendant stem", gold, [end, end + V((.001, 0, -.054))], .004, bone)
    star(section, "Guiding star", end + V((.001, 0, -.095)), .062, bone, yaw=.15, tilt=-.11)
    knot = bow(section, "Hat bow", local(.069, -.169, .038), 1.16, bone, yaw=.49, tilt=-.37)
    crescent(knot, .053, .49)


def pins():
    vertices, polygons = [], []
    for obj in scene.objects:
        if obj.type != "MESH" or obj.get("caelisLayer") != "hair":
            continue
        offset = len(vertices)
        vertices.extend(obj.matrix_world @ v.co for v in obj.data.vertices)
        polygons.extend(tuple(i + offset for i in p.vertices) for p in obj.data.polygons)
    tree = BVHTree.FromPolygons(vertices, polygons)

    def surface(x, z, inset):
        p = tree.ray_cast(V((x, -.85, z)), V((0, 1, 0)))[0]
        assert p is not None
        p.y -= inset
        return p

    for i in range(2):
        pin = [surface(.184 + j*.010 + i*.018, 1.622 + j*.0034 - i*.048, .009) for j in range(13)]
        for j in range(1, len(pin)-1):
            pin[j] = pin[0].lerp(pin[-1], j/12) - V((0, .013*sin(pi*j/12), 0))
        cord(section, "Hair slide", gold, pin, .009, bone)
        for p in [pin[0], pin[-1]]:
            bead(section, "Slide tip", gold, p, (.009,)*3, bone)
        if i:
            star(section, "Pinned star", pin[-1] + V((0, -.009, 0)), .036, bone, yaw=.49)
    for i, (x, z, radius) in enumerate(((-.331, 1.664, .046), (-.357, 1.567, .04), (-.362, 1.473, .037))):
        c = surface(x, z, .009)
        star(section, "Spark pin", c, radius, bone, points=4, yaw=-.61, tilt=-.13*i)
