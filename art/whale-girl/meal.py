"""Two-handed rice bowl. All dimensions and contacts are in the finished rig."""
from math import cos, pi, radians, sin
import bpy
from mathutils import Quaternion, Vector

from acting import solve_arm
from motion import expression, record, rotate


def cradle(rig, side, height):
    # The palm and the bowl travel together. Lock the knuckle row to the
    # glaze, independent of elbow swivel as the bowl clears the apron.
    sign = 1 if side == 'L' else -1
    solve_arm(rig, side, (.162*sign, -.241-.023*height, .831+.136*height),
              (.35*sign, -.052, .747), (-.44*sign, -.88, .18),
              1, .18, Vector((-.89*sign, .33, .36)))


def dish(scene, rig, surface, fabric):
    # Express the whole prop in the left hand's bind space. In its neutral
    # morph it fits inside the palm, including while fading into a drag.
    cradle(rig, 'L', 0)
    hand = rig.pose.bones['hand.L']
    bpy.context.view_layer.update()
    inverse = hand.bone.matrix_local @ hand.matrix.inverted()
    centre = Vector((0, -.291, .831))
    points, faces, colors = [], [], []

    def lathe(rows, slices, offset=(0, 0, 0), aspect=1, angle=0):
        start = len(points)
        for row, (radius, z, color) in enumerate(rows):
            for i in range(slices):
                a = i*2*pi/slices
                p = Vector((radius*cos(a), radius*sin(a)*aspect, z))
                p.rotate(Quaternion((0, 0, 1), angle))
                points.append(inverse @ (centre + Vector(offset) + p))
                if row:
                    j = start + (row-1)*slices + i
                    k = start + (row-1)*slices + (i+1)%slices
                    faces.append((j, k, k+slices, j+slices))
                    colors.append(color)

    # A dark foot, a turquoise band and white rim separate rice from apron.
    lathe([(.001,-.071,0),(.058,-.071,0),(.06,-.056,0),(.082,-.049,1),
           (.109,-.029,1),(.123,-.006,1),(.131,.016,0),(.134,.025,2),
           (.136,.036,0),(.136,.043,1),(.127,.044,1),(.123,.033,0),
           (.112,.044,3),(.079,.067,3),(.042,.077,3),(.001,.082,3)], 32)
    # Rice grains break the smooth dome in silhouette, even at pet size.
    for n, r, z in [(15,.096,.056),(10,.063,.070),(5,.029,.079)]:
        for i in range(n):
            a = 2*pi*i/n + n
            lathe([(.006,-.011,3),(.018,0,3),(.014,.009,3),(.003,.013,3)],
                  6, (r*cos(a),r*sin(a),z+.003*sin(7*a)), .64, a+i*1.7)
    # A bite at the back of the mound reaches the lips and disappears
    # during closure. The rest of the rice stays in the bowl.
    bite = len(points)
    for x, y, z in [(0,.094,.081),(-.013,.098,.073),(.016,.098,.077)]:
        lathe([(.009,-.02,3),(.022,.003,3),(.017,.019,3),(.003,.026,3)],
              9, (x,y,z))
    palm = hand.bone.head_local.lerp(rig.data.bones['middle.01.L'].head_local, .58)
    obj = surface('Porcelain and rice', [palm.lerp(p,.001) for p in points],
                  faces, fabric('Bowl / indigo','203663'), 'hand.L', 0)
    obj['caelisLayer'] = 'supper'
    for name, color in [('Porcelain','d1efff'),('Wave','1cc6dc'),('White rice','fffbe9')]:
        obj.data.materials.append(fabric('Bowl / '+name, color))
    for poly, color in zip(obj.data.polygons, colors):
        poly.material_index = color
    obj.shape_key_add(name='Basis')
    serve = obj.shape_key_add(name='Serve')
    for point, target in zip(serve.data, points):
        point.co = target
    eaten = obj.shape_key_add(name='Bite', from_mix=False)
    for i in range(bite,len(points)):
        eaten.data[i].co += (inverse @ (centre + Vector((0,.062,.036))) - points[i])
    for frame, value in [(1,0),(69,0),(78,1),(162,1),(169,0),(201,0)]:
        eaten.value = value
        eaten.keyframe_insert('value',frame=frame)
    for frame, value in [(1,0),(31,0),(38,1),(162,1),(169,0),(201,0)]:
        serve.value = value
        serve.keyframe_insert('value',frame=frame)
    animation = obj.data.shape_keys.animation_data
    animation.action.name = 'supper_rice'
    track = animation.nla_tracks.new()
    track.name = 'rice'
    track.strips.new('rice', 1, animation.action)
    track.mute = True
    animation.action = None
    scene.frame_set(1)


def meal(scene, rig, surface, fabric):
    # The fitted forearms are longer than the original armature. Start
    # from the actual standing rotations instead of solving the old targets.
    scene.frame_set(1)
    arms = {side:[rig.pose.bones[name+'.'+side] for name in ('upper_arm','forearm','hand')]
            for side in ('L','R')}
    rest = {b.name:b.rotation_quaternion.copy() for arm in arms.values() for b in arm}
    dish(scene, rig, surface, fabric)
    # Pitch, head tilt, grip, lift, fringe. Anticipate, scoop into the mouth,
    # lower for two small chews, swallow, smile, then stow before releasing.
    beats = {
        1:(0,0,0,0,0), 15:(5,-3,.41,0,-2), 31:(10,-2,1,0,-1),
        43:(9,0,1,0,2), 59:(4,0,1,.74,2), 70:(12,0,1,1,-3),
        78:(14,0,1,1,0), 91:(6,1,1,.37,3), 101:(10,1,1,.31,-2),
        110:(6,1,1,.31,1), 119:(9,0,1,.30,-1), 128:(3,-2,1,.24,2),
        140:(-6,-6,1,.18,3), 151:(-4,-5,1,.15,-1), 162:(6,0,1,0,-3),
        169:(7,0,1,0,0), 189:(-1,1,.21,0,2), 201:(0,0,0,0,0)
    }
    bones = rig.pose.bones
    previous = {}

    def eat(frame):
        pitch, bank, grip, lift, lag = beats[frame]
        rotate(bones['head'], radians(pitch), radians(bank))
        rotate(bones['hair.back'], radians(lag))
        rotate(bones['tail.base'], 0, radians(-bank*.6), radians(lag))
        rotate(bones['tail.flukes'], radians(lag), radians(bank))
        rotate(bones['tail.fan'], radians(-lag), radians(-bank))
        for side in ('L','R'):
            rotate(bones['hair.'+side], radians(lag), radians(lag-bank*.4))
            cradle(rig,side,lift)
            for b in arms[side]:
                b.rotation_quaternion = rest[b.name].slerp(b.rotation_quaternion,grip)
        for b in bones:
            if b.name.split('.')[0] in ('head','hair','tail','upper_arm','forearm','hand'):
                if b.name in previous:
                    b.rotation_quaternion.make_compatible(previous[b.name])
                previous[b.name] = b.rotation_quaternion.copy()
                b.keyframe_insert('rotation_quaternion',frame=frame,group=b.name)

    record(rig,'rice',sorted(beats),eat)
    still = (0,0,0,0,1)
    shut = (0,0,0,1,1)
    expression(scene,'rice',201,{
        1:still, 22:(.55,0,0,0,1), 43:(.55,0,0,0,.83), 53:still,
        65:(0,0,0,0,0), 71:(0,0,0,1,0), 79:shut, 88:still,
        94:(0,0,0,0,.50), 102:still, 111:(0,0,0,0,.57), 120:still,
        128:shut, 139:(0,1,0,0,.25), 150:(0,1,0,0,.36),
        161:still, 201:still
    })
