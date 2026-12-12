"""Local-space performance clips. Host movement is never baked into the stride."""
from math import acos, atan2, cos, pi, sin, sqrt

import bpy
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


def run(scene, rig):
    """Two steps per cycle. Solve sagittal flexion against a rolling sole."""
    bones=rig.pose.bones
    for b in bones:
        b.matrix_basis=Matrix.Identity(4)
    shoe=[v.co-bones['foot.L'].bone.head_local for obj in scene.objects
          if obj.name.startswith(('Mary Jane upper.L','Mary Jane heel.L')) for v in obj.data.vertices]
    def stride(frame):
        t=2*pi*(frame-1)/24
        bounce=cos(2*t)
        rise=-.002+.02*bounce
        root=bones['root']
        root.location=root.bone.matrix_local.to_quaternion().inverted() @ Vector((.014*sin(t),0,rise))
        root.keyframe_insert('location',frame=frame)
        rotate(bones['chest'],.115+.035*sin(2*t),-.045*sin(t),.114*cos(t))
        rotate(bones['head'],-.079-.041*sin(2*t-.57),.042*sin(t-.48),-.087*cos(t-.26))
        rotate(bones['hair.back'],.081+.052*cos(2*t-.55),.11*sin(t-.85))
        rotate(bones['tail.base'],.044*sin(2*t-.6),-.045*cos(t),.075*sin(t))
        rotate(bones['tail.flukes'],.084*cos(t-.64),.082*sin(t-.8),-.073*cos(t-.59))
        rotate(bones['tail.fan'],.18*cos(t-1.10),-.088*cos(t-.99),.065*sin(2*t-.81))
        for side,sign in [('L',1),('R',-1)]:
            def joint(name):
                return bones[name+'.'+side]
            cycle=t if sign==1 else t+pi
            front=cos(cycle)
            recovery=max(0,-sin(cycle))
            # Flatten the landing, then roll onto the ball of the shoe
            # before toe-off. The recovering heel leads the toes.
            pitch=.27*max(0,-front)**3-.085*max(0,front)**3+.055*recovery
            ankle=-min(p.y*sin(pitch)+p.z*cos(pitch) for p in shoe)
            lift=.048*max(0,abs(front)-.59)/.41+.038*recovery
            hip=joint('leg').bone
            shin=joint('knee').bone
            a,b=abs(hip.head_local.z-hip.tail_local.z),abs(shin.head_local.z-shin.tail_local.z)
            y=-.154*front+.035*recovery
            z=hip.head_local.z+rise-ankle-lift
            distance=min(a+b-.0001,sqrt(y*y+z*z))
            thigh=atan2(y,z)-acos((a*a+distance*distance-b*b)/(2*a*distance))
            knee=acos((distance*distance-a*a-b*b)/(2*a*b))
            rotate(joint('leg'),thigh)
            rotate(joint('knee'),knee)
            rotate(joint('foot'),pitch-thigh-knee)
            rotate(joint('skirt'),-.115*cos(cycle-.51),-.054*sign*bounce,-.085*cos(t-.46))
            upper,fore=joint('upper_arm'),joint('forearm')
            direction=Vector((.75*sign,.53*front-.15,-.76))
            elbow=upper.bone
            upper_q=(elbow.tail_local-elbow.head_local).rotation_difference(direction)
            rest=elbow.matrix_local.to_quaternion()
            upper.rotation_quaternion=rest.inverted() @ upper_q @ rest
            wrist=fore.bone
            target=Vector((.57*sign,.57*front-.76,-.14-.42*front))
            fore_q=(wrist.tail_local-wrist.head_local).rotation_difference(target)
            rest=wrist.matrix_local.to_quaternion()
            fore.rotation_quaternion=rest.inverted() @ upper_q.inverted() @ fore_q @ rest
            rotate(joint('hand'),.16)
            rotate(joint('hair'),.072+.038*bounce,.08*sin(t-.62)+sign*.055*sin(2*t-.42))
        for bone in bones:
            if bone.name.split('.')[0] in ('leg','knee','foot','chest','head','hair','upper_arm','forearm','hand','skirt','tail'):
                bone.keyframe_insert('rotation_quaternion',frame=frame,group=bone.name)
    record(rig,'run',range(1,26),stride)
    scene.frame_set(1)


def expression(scene,name,length,keys):
    for layer in ('acting_iris','acting_ink'):
        mesh=scene.objects[layer]
        def draw(frame):
            focus,joy,alert,blink,closed=keys[frame]
            values=dict(Focus=focus,Joy=joy,Alert=alert,Blink=blink,MouthClose=closed)
            for key in mesh.data.shape_keys.key_blocks:
                if key.name in values:
                    key.value=values[key.name]
                    key.keyframe_insert('value',frame=frame)
        assert min(keys)==1 and max(keys)==length
        record(mesh,name,sorted(keys),draw)
    scene.frame_set(1)


def gestures(scene,rig):
    """Short variations are sampled only when selected by the host."""
    from acting import solve_arm
    from math import radians
    from mathutils import Quaternion

    # Frame, head pitch/bank/yaw in degrees, arm reach, secondary lag, fluke.
    scores={
        'peek':[(1,0,0,0,0,0,0),(24,-5,-9,11,.46,4,5),(38,-7,-12,15,.72,1,2),
                (53,-2,-7,8,.51,-5,-7),(72,3,5,-6,.12,2,4),(91,0,0,0,0,0,0)],
        'sway':[(1,0,0,0,0,0,0),(25,3,7,-3,.75,-5,-6),(44,-6,5,1,1,3,-3),
                (67,-3,-8,8,.68,-3,7),(83,2,-4,2,.44,5,4),(106,0,0,0,0,0,0)],
        'greet':[(1,0,0,0,0,0,0),(13,-4,5,3,.86,-5,6),(21,-6,8,5,1,3,-5),
                 (29,-3,6,4,.92,-4,3),(38,-4,7,3,1,3,-6),(53,0,0,0,0,0,0)],
        'ask':[(1,0,0,0,0,0,0),(9,-8,4,1,.52,-4,-5),(19,4,-9,3,1,4,6),
               (30,1,-6,2,.59,-1,-2)],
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
        'peek':{1:neutral,24:(.62,0,0,0,.62),40:(.8,0,0,0,.28),57:neutral,
                61:blink,65:neutral,91:neutral},
        'sway':{1:neutral,18:neutral,33:(0,1,0,0,.2),51:(0,1,0,0,.05),67:(0,0,0,0,.63),106:neutral},
        'greet':{1:neutral,14:(0,0,0,0,.32),22:(0,1,0,0,.15),31:(0,1,0,0,.36),42:(0,0,0,0,.14),53:neutral},
        'ask':{1:neutral,10:(0,0,1,0,.22),19:(0,0,.88,0,.43),30:(.34,0,0,0,.82)},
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
            turn('hair.back',lag,-.4*bank,.5*lag)
            turn('tail.base',-.6*sweep,.48*sweep,sweep)
            turn('tail.flukes',1.1*lag,sweep,-.48*sweep)
            turn('tail.fan',lag,-1.2*lag,.82*sweep)
            for side,sign in (('L',1),('R',-1)):
                turn('hair.'+side,.5*lag,lag-.45*bank,.35*lag*sign)
                arm,fore,hand=[bones[label+'.'+side] for label in ('upper_arm','forearm','hand')]
                neutral=(Quaternion(),Quaternion((0,1,0),sign*.26),Quaternion())
                if name=='greet' and side=='R':
                    wrist=(-.332,-.141,1.052)
                    direction=(-.26+.42*sin((frame-12)*pi/9),-.07,.95)
                    solve_arm(rig,side,wrist,(-.40,-.05,.84),direction,.90,.26,Vector((0,-1,0)))
                elif name in ('ask','listen'):
                    solve_arm(rig,side,(sign*.216,-.147,.754),(sign*.38,.02,.88),
                              (-.64*sign,-.45,-.53),.90,.26,Vector((-sign,.66,-.1)))
                else:
                    lift=-.32 if name=='sway' else .20
                    rotate(arm,0,lift*sign,0)
                    fore.rotation_quaternion=neutral[1]
                    hand.rotation_quaternion=neutral[2]
                for bone,start in zip((arm,fore,hand),neutral):
                    bone.rotation_quaternion=start.slerp(bone.rotation_quaternion,reach)
                    bone.keyframe_insert('rotation_quaternion',frame=frame,group=bone.name)
        record(rig,name,sorted(beats),gesture)
        expression(scene,name,score[-1][0],faces[name])


def add_motion(scene,rig):
    fit_knees(scene)
    run(scene,rig)
    expression(scene,'run',25,{1:(.13,0,0,0,.44),7:(.21,0,0,0,.72),13:(.13,0,0,0,.44),
                               19:(.21,0,0,0,.72),25:(.13,0,0,0,.44)})
    gestures(scene,rig)
    scene.frame_set(1)
