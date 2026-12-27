"""Local-space performance clips. The desktop host controls window placement."""
from math import cos, pi, sin

from acting import pose_arm
from mathutils import Euler, Matrix, Vector


def rotate(bone, pitch=0, bank=0, yaw=0):
    rest=bone.bone.matrix_local.to_quaternion()
    delta=Euler((pitch,bank,yaw)).to_quaternion()
    bone.rotation_quaternion=rest.inverted() @ delta @ rest


def record(owner, name, frames, pose):
    animation=owner.animation_data if owner.type=="ARMATURE" else owner.data.shape_keys.animation_data
    idle=animation.action
    action=idle.copy()
    action.name=name if owner.type=="ARMATURE" else owner.name+"_"+name
    animation.action=action
    animation.action_slot=action.slots[0]
    curves=action.layers[0].strips[0].channelbag(action.slots[0]).fcurves
    for curve in list(curves):
        curves.remove(curve)
    for frame in frames:
        pose(frame)
    track=animation.nla_tracks.new()
    track.name=name
    track.strips.new(name,1,action)
    track.mute=True
    animation.action=idle
    animation.action_slot=idle.slots[0]


def fit_knees(scene):
    # The final fitted stocking spans the moving knee and the instep.
    # Skin it and its outline with the same profile as the figure.
    from body import smooth
    def refit(obj, body):
        groups=obj.vertex_groups
        for v in obj.data.vertices:
            x,_,z=v.co
            if body and z>.39: continue
            total=sum(g.weight for g in v.groups if groups[g.group].name.startswith(('leg.','knee.','foot.'))) if body else 1
            suffix='.L' if x>0 else '.R'
            for group in [g.group for g in v.groups if groups[g.group].name!="pelvis"]:
                groups[group].remove([v.index])
            leg=smooth(.155,.39,z)
            foot=1-smooth(.073,.154,z)
            for name,weight in [('leg',leg),('knee',1-leg-foot),('foot',foot)]:
                if weight*total>0:
                    group=groups.get(name+suffix) or groups.new(name=name+suffix)
                    group.add([v.index],weight*total,'REPLACE')
    refit(scene.objects["Whale Girl / continuous figure"],True)
    for o in scene.objects:
        if o.name.startswith(('Caelis / ivory sock ','Contour / Caelis / ivory sock ')):
            refit(o,False)


def lift(scene, rig):
    """Swing below the head, with a slower return in the skirt, hair and tail."""
    bones=rig.pose.bones
    for b in bones:
        b.matrix_basis=Matrix.Identity(4)

    def suspended(frame):
        t=2*pi*(frame-1)/60
        sway=sin(t)
        root=bones['root']
        root.location=root.bone.matrix_local.to_quaternion().inverted() @ Vector((-.033*sway,0,.133+.009*cos(2*t)))
        root.keyframe_insert('location',frame=frame)
        rotate(root,0,.024*sway)
        rotate(bones['chest'],.026+.020*cos(t),.026*sin(t-.34))
        rotate(bones['head'],.056+.021*cos(t-.65),-.085*sin(t-.25),-.049*cos(t))
        rotate(bones['hair.back'],.049+.026*cos(t-.52),.052*sin(t-.81))
        rotate(bones['tail.base'],.029*sin(2*t-.5),-.03*cos(t),.082*sin(t-.65))
        rotate(bones['tail.flukes'],.078*cos(t-.9),.062*sin(t-.85),-.062*cos(t-.81))
        rotate(bones['tail.fan'],.12*cos(t-1.44),-.083*cos(t-1.23),.063*sin(2*t-.81))
        for side,sign in [('L',1),('R',-1)]:
            def joint(name):
                return bones[name+'.'+side]
            swing=sign*cos(t-.34)
            rotate(joint('leg'),-.08+.144*swing,.04*sign+.025*sin(t-.27))
            rotate(joint('knee'),.18+.065*sign*sin(t-.68))
            rotate(joint('foot'),.165+.14*sign*cos(t-1.13),-.045*sign,.10*sign)
            rotate(joint('skirt'),-.022*swing,.021*sin(t-.69),.034*cos(t-.62))
            pose_arm(rig,side,'lift',frame,t)
            rotate(joint('hair'),.068+.028*cos(2*t-.68),.073*sin(t-.72))
        for bone in bones:
            if bone.name.split('.')[0] in ('root','leg','knee','foot','chest','head','hair','upper_arm','forearm','hand','skirt','tail'):
                bone.keyframe_insert('rotation_quaternion',frame=frame,group=bone.name)
    record(rig,'lift',range(1,62,3),suspended)
    expression(scene,'lift',61,{1:(0,0,.26,0,.36),23:(0,0,.13,0,.59),30:(0,0,.10,0,.66),
                                33:(0,0,0,1,.72),37:(0,0,.09,0,.6),61:(0,0,.26,0,.36)})


def expression(scene,name,length,keys):
    for layer in ('acting_iris','acting_ink'):
        mesh=scene.objects[layer]
        def draw(frame):
            focus,joy,alert,blink,closed=keys[frame]
            # The first drowsy blink and the last wake-up blink stay
            # neutral. Ease into the resting arc only on the long closure.
            asleep=name=='dream' or (name=='nap' and 79<=frame<=349)
            values=dict(Focus=focus,Joy=joy,Alert=alert,Blink=blink,
                        Sleep=blink if asleep else 0,MouthClose=closed)
            for key in mesh.data.shape_keys.key_blocks:
                if key.name in values:
                    key.value=values[key.name]
                    key.keyframe_insert('value',frame=frame)
        assert min(keys)==1 and max(keys)==length
        record(mesh,name,sorted(keys),draw)
    scene.frame_set(1)


def gestures(scene,rig):
    """Short variations are sampled only when selected by the host."""
    from math import radians

    # Frame, head pitch/bank/yaw in degrees, arm reach, secondary lag, fluke.
    scores={
        'fluke':[(1,0,0,0,0,0,0),(15,3,-5,-6,0,3,2),(33,-4,7,28,0,-6,-3),
                 (46,-6,9,37,0,-2,-10),(61,-3,7,36,0,5,-12),(77,1,4,27,0,-3,5),
                 (95,-2,2,8,0,4,-3),(112,1,-1,-2,0,-2,1),(130,0,0,0,0,0,0)],
        'nap':[(1,0,0,0,0,0,0),(32,6,4,2,.33,-2,2),(48,13,6,2,.52,-4,3),
               (58,4,3,1,.47,4,1),(89,16,10,-3,.95,-4,-2),(108,17,11,-4,1,1,-3),
               (156,12,9,-4,.84,2,1),(223,17,11,-4,1,-2,-3),
               (272,12,9,-4,.84,2,1),(326,17,11,-4,1,-2,-3),
               (345,18,12,-4,1,0,-2),(362,-5,-3,3,.5,6,5),(380,2,2,-2,.2,-3,-2),
               (405,0,0,0,0,0,0)],
        'peek':[(1,0,0,0,0,0,0),(24,-2,-3,5,.12,1,1),(38,-3,-5,7,.23,.4,.4),
                (53,-1,-3,4,.16,-1,-1),(72,1,1,-2,.04,.6,.5),(91,0,0,0,0,0,0)],
        'sway':[(1,0,0,0,0,0,0),(25,3,7,-3,.75,-5,-6),(44,-6,5,1,1,3,-3),
                (67,-3,-8,8,.68,-3,7),(83,2,-4,2,.44,5,4),(106,0,0,0,0,0,0)],
        # One trailing sweep and a small rebound under the faster waves.
        'greet':[(1,0,0,0,0,0,0),(13,-4,5,3,.86,-3,2),(21,-6,8,5,1,-1,5),
                 (29,-3,6,4,.92,2,3),(38,-4,7,3,1,1,-2),(53,0,0,0,0,0,0)],
        'ask':[(1,0,0,0,0,0,0),(9,-8,4,1,.52,-4,-5),(19,4,-9,3,1,4,6),
               (30,1,-6,2,.59,-1,-2),(42,0,0,0,0,0,0)],
        'listen':[(1,1,-6,2,.59,-1,-2),(23,-2,-9,4,.69,2,6),
                  (46,4,5,-4,.45,-3,-4),(63,2,7,-5,.52,2,-6),(85,1,-6,2,.59,-1,-2)],
        'dream':[(1,10,8,-2,.85,2,-4),(38,13,10,-3,.99,-3,1),
                 (78,7,6,1,.72,1,5),(121,10,8,-2,.85,2,-4)]
    }
    # Focus, joy, alert, blink and lip closure at each beat. Blinks are
    # separate from expression peaks so gaze can recede before eyelids meet.
    neutral=(0,0,0,0,1)
    blink=(0,0,0,1,1)
    faces={
        'fluke':{1:neutral,15:(.4,0,0,0,1),34:(0,0,.64,0,.36),55:(0,0,0,0,.19),
                 69:(0,1,0,0,.17),80:(0,1,0,0,.33),96:neutral,130:neutral},
        'nap':{1:neutral,23:neutral,42:blink,49:blink,57:neutral,68:neutral,
               79:blink,105:blink,156:(0,0,0,1,.68),223:blink,272:(0,0,0,1,.71),
               326:blink,349:blink,361:(0,0,.81,0,.38),371:neutral,375:blink,381:neutral,405:neutral},
        'peek':{1:neutral,24:(.62,0,0,0,.62),40:(.8,0,0,0,.28),57:neutral,
                61:blink,65:neutral,91:neutral},
        'sway':{1:neutral,18:neutral,33:(0,1,0,0,.2),51:(0,1,0,0,.05),67:(0,0,0,0,.63),106:neutral},
        'greet':{1:neutral,14:(0,0,0,0,.32),22:(0,1,0,0,.15),31:(0,1,0,0,.36),42:(0,0,0,0,.14),53:neutral},
        'ask':{1:neutral,10:(0,0,1,0,.22),19:(0,0,.88,0,.43),30:(.34,0,0,0,.82),42:neutral},
        'listen':{1:(.34,0,0,0,.82),27:(.53,0,0,0,1),38:neutral,42:blink,46:neutral,
                  64:(.27,0,0,0,.46),85:(.34,0,0,0,.82)},
        'dream':{1:blink,35:(0,0,0,1,.78),74:blink,121:blink},
    }
    bones=rig.pose.bones
    for name,score in scores.items():
        beats={beat[0]:beat[1:] for beat in score}
        def gesture(frame):
            pitch,bank,yaw,reach,lag,sweep=beats[frame]
            def turn(joint,x,y,z):
                bone=bones[joint]
                rotate(bone,radians(x),radians(y),radians(z))
                bone.keyframe_insert('rotation_quaternion',frame=frame,group=joint)
            turn('head',pitch,bank,yaw)
            turn('chest',.2*pitch,.24*bank,.23*yaw)
            if name=='nap':
                chest=bones['chest']
                rise={156:.016,272:.016}.get(frame,0)
                chest.location=chest.bone.matrix_local.to_quaternion().inverted() @ Vector((0,0,rise))
                chest.keyframe_insert('location',frame=frame,group='chest')
            turn('hair.back',lag,-.4*bank,.5*lag)
            turn('tail.base',-.6*sweep,.48*sweep,sweep)
            turn('tail.flukes',1.1*lag,sweep,-.48*sweep)
            turn('tail.fan',lag,-1.2*lag,.82*sweep)
            for side,sign in (('L',1),('R',-1)):
                turn('hair.'+side,.5*lag,lag-.45*bank,.35*lag*sign)
                pose_arm(rig,side,name,frame,reach)
                for label in ('upper_arm','forearm','hand'):
                    bone=bones[label+'.'+side]
                    bone.keyframe_insert('rotation_quaternion',frame=frame,group=bone.name)
        record(rig,name,sorted(beats),gesture)
        expression(scene,name,score[-1][0],faces[name])


def add_motion(scene,rig):
    fit_knees(scene)
    lift(scene,rig)
    gestures(scene,rig)
    scene.frame_set(1)
