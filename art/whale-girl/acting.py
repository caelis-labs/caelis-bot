"""Character-specific acting keys for the five basic desktop clips."""
from math import atan2, cos, pi, sin, sqrt
import bpy
from mathutils import Quaternion, Vector
from portrait import lids


def shape_portrait(face, pieces):
    """Redraw the painted features on the facial surface in each expression."""
    for obj in pieces:
        name=obj.name
        if name.startswith("Soft nose"):
            continue
        brow=name.startswith("Arched brow")
        lash=name.startswith("Swept upper lash")
        mouth=name.startswith(("Coral smile","Smile opening","Smile canine"))
        eye=name.startswith(("Sapphire iris","Ink pupil","Pupil glimmer","Key reflection","Lower reflection"))
        obj["caelisLayer"]="acting_iris" if eye else "acting_ink"
        source=[v.co.copy() for v in obj.data.vertices]
        keys=[obj.shape_key_add(name=n) for n in ("Basis","Focus","Joy","Alert","Blink")]
        gaze=[]
        if eye:
            gaze=[(obj.shape_key_add(name="Look"+direction),dx,dz) for direction,dx,dz in (
                ("Left",-.023,0),("Right",.023,0),("Up",0,.016),("Down",0,-.016))]
        if mouth:
            keys.append(obj.shape_key_add(name="MouthClose"))
        else:
            keys.append(obj.shape_key_add(name="Sleep"))
        targets=[(k,0,0) for k in keys]+gaze
        for i,(x,y,z) in enumerate(source):
            def depth(x,z):
                hit,p,_,_=face.ray_cast(Vector((x,-1,z)),Vector((0,1,0)))
                if not hit:
                    raise ValueError(f"{name} outside face")
                return p.y
            offset=y-depth(x,z)
            u=(abs(x)-.175)/.114
            arch=max(0,1-u*u)
            for key,dx,dz in targets:
                style="Basis" if dx or dz else key.name
                if style=="Blink" and (mouth or brow):
                    style="Basis"
                nx,nz,dy=x,z,offset
                if dx or dz:
                    # Preserve the iris crop at both lids. The gradient, pupil and
                    # reflections travel together on the curved facial surface.
                    lo,hi=lids(abs(x))
                    t=(z-lo)/(hi-lo)
                    nx+=dx
                    low,high=lids(abs(nx))
                    nz=low+t*(high-low)+dz*4*t*(1-t)
                if mouth:
                    # The jaw is independent of the blink, brow and gaze.
                    # The lips meet along an arc; the tongue and tooth retreat
                    # behind that seam instead of leaving a white horizontal line.
                    nx=.975*x
                    nz=1.213+(z-1.214)*1.15+.0014*x/.073
                    if style in ("Focus","Alert"):
                        # The jaw key is additive. Round the vowel while
                        # thinking and turn the corners down for a pout.
                        nx-=(.34 if style=="Focus" else .29)*x
                        nz-=(.011 if style=="Focus" else .025)*(x/.073)**2
                    if style=="MouthClose":
                        nx=.75*x
                        nz=1.211+.009*(x/.073)**2+(z-1.214)*.057
                        if name!="Coral smile":
                            # Retract only just behind the outer lip. A deep
                            # retreat would hide the tongue halfway through a smile.
                            dy=-.00765 if name=="Smile opening" else -.00725
                            nz=1.211+.009*(x/.073)**2+(z-1.214)*.020
                elif brow:
                    nz+= {"Basis":-.010,"Focus":.012-.009*u+(.013 if x<0 else 0),"Joy":.012-.018*u,"Sleep":-.018+.005*u,"Alert":-.037+.046*u}[style]
                elif style in ("Blink","Sleep","Joy"):
                    # The upper lid travels farther than the lower. Only a
                    # smile lifts the middle of the stroke above its corners.
                    if style=="Joy":
                        nz=1.327+.038*arch-.008*u
                    elif style=="Sleep":
                        nz=1.323-.028*arch+.004*u
                    else:
                        nz=1.330-.018*arch+.002*u
                    if lash:
                        upper=lids(abs(x))[1]
                        nz+=(z-upper)*{"Joy":.76,"Blink":.67,"Sleep":.58}[style]
                    else:
                        # Close every layer onto the seam before it passes
                        # beneath the cheek. Withdrawing too early clips
                        # the lower iris while the lid is still half open.
                        nz+=.003*arch
                        dy=.001
                elif style in ("Focus","Basis"):
                    if style=="Focus":
                        if not (lash or name.startswith(("Oval sclera","Outer canthus","Outer lower lid","Lid crease"))):
                            # Carry the sideways gaze along the lid margins.
                            # A full iris has little spare white at either end.
                            lo,hi=lids(abs(x))
                            nx-=.006
                            low,high=lids(abs(nx))
                            nz=low+(z-lo)*(high-low)/max(.001,hi-lo)
                        nz=1.340-.004*u+(nz-1.345)*(1.10 if nz>1.345 else .92)
                        if lash:
                            top=lids(abs(x))[1]
                            nz+=.10*max(0,z-top)
                    else:
                        # Share a single resting aperture across both eyes.
                        half=nz-1.335
                        aperture=.935 if half>0 else .89
                        nz=1.334+half*aperture
                        # The standing drawing shows more iris above the pupil.
                        opening=.40
                        nz+=opening*max(0,nz-1.335)+.055*max(0,1.335-nz)
                elif style=="Alert":
                    nz=1.333+.023*u+(nz-1.345)*(.83 if nz>1.345 else .90)
                # Register all painted layers to the same pupil in each eye.
                # Reproject *after* fitting so the ink stays on the curved skin.
                eye_center=.172 if x>=0 else -.172
                if brow:
                    nx=eye_center+.94*(nx-eye_center)
                    nz-=.008
                elif not mouth:
                    local_x=abs(nx if dx else x)
                    nx=eye_center+.798*(nx-eye_center)
                    # Open the entire painted eye around its optical center,
                    # including the blink stroke and lower lid.
                    pivot=.168 if x>=0 else -.168
                    nx=pivot+1.095*(nx-pivot)
                    if style=="Basis":
                        # Counter the inward lean of the projected iris as
                        # the cheeks taper. Keep both pupils at the same aim.
                        local_arch=max(0,1-((local_x-.175)/.114)**2) if dx else arch
                        nx+=(1 if x>0 else -1)*.16*(1.348-nz)*local_arch
                    nz=1.345+.966*(nz-1.345)
                    # Round the temporal corner as one surface, including the
                    # crease, lash and sclera. Keep the alert pose distinct.
                    outer=max(0,min(1,(local_x-.219)/.054))
                    outer=outer*outer*(3-2*outer)
                    nx+=(1 if x>0 else -1)*.003*outer
                    nz+=(.005 if style=="Alert" else -.002)*outer
                key.data[i].co=(nx,depth(nx,nz)+dy,nz)
        for vertex,point in zip(obj.data.vertices,keys[0].data):
            vertex.co=point.co


def assemble_portrait(scene):
    # The final cheek fit bends the painted layers differently from the
    # triangulated face. Seat closed eye paint just inside that surface.
    from mathutils.bvhtree import BVHTree
    face=scene.objects["Face / shallow cheeks and rounded jaw"].data
    skin=BVHTree.FromPolygons([v.co for v in face.vertices],[p.vertices[:] for p in face.polygons])
    meshes=[]
    for layer in ("acting_ink","acting_iris"):
        pieces=[o for o in scene.objects if o.get("caelisLayer")==layer]
        bpy.ops.object.select_all(action="DESELECT")
        for obj in pieces:
            obj.select_set(True)
            if layer=="acting_iris" or obj.name.startswith("Oval sclera"):
                for pose in ("Blink","Joy","Sleep"):
                    for p in obj.data.shape_keys.key_blocks[pose].data:
                        hit=skin.ray_cast(Vector((p.co.x,-1,p.co.z)),Vector((0,1,0)))[0]
                        p.co.y=hit.y+.001
        bpy.context.view_layer.objects.active=pieces[0]
        bpy.ops.object.join()
        joined=bpy.context.object
        joined.name=layer
        # Blink remains the closure channel for pointer gaze. Store Sleep
        # as only the extra settling motion, relative to that closed eye.
        blocks=joined.data.shape_keys.key_blocks
        # Append the correction after all existing morph indices.
        joined.active_shape_key_index=blocks.find("Sleep")
        if joined.active_shape_key_index!=len(blocks)-1:
            bpy.ops.object.shape_key_move(type='BOTTOM')
        joined.active_shape_key_index=0
        for p,base,blink in zip(blocks["Sleep"].data,blocks["Basis"].data,blocks["Blink"].data):
            p.co+=base.co-blink.co
        meshes.append(joined)
    return meshes


def solve_arm(rig, side, target, pole, fingers, palm, forearm_roll, palm_normal,align=0):
    """Place wrist and fingertips in chest space; keep both segment lengths."""
    bones=[rig.pose.bones[n+"."+side] for n in ("upper_arm","forearm","hand")]
    root=bones[0].bone.head_local
    line=Vector(target)-root
    axis=line.normalized()
    a,b=(bone.bone.length for bone in bones[:2])
    reach=min(line.length,a+b-.002)
    along=(a*a-b*b+reach*reach)/(2*reach)
    outside=Vector(pole)-root
    elbow=root+axis*along+(outside-axis*outside.dot(axis)).normalized()*sqrt(max(0,a*a-along*along))
    lower=root+axis*reach-elbow
    aim=Vector(fingers).normalized().lerp(lower.normalized(),align)
    directions=(elbow-root,lower,aim)
    parent=Quaternion()
    for bone,direction in zip(bones,directions):
        rest=bone.bone.matrix_local.to_quaternion()
        neutral=bone.bone.tail_local-bone.bone.head_local
        if bone==bones[-1]:
            # Aim the palm itself. The shared hand bone points away from
            # the middle knuckle and introduces a kink when used as its axis.
            neutral=rig.data.bones["middle.01."+side].head_local-bone.bone.head_local
        # Carry twist from the parent instead of deriving wrist roll from
        # an independent world-space aim.
        swing=(parent @ neutral).rotation_difference(direction)
        rotation=swing @ parent
        if bone==bones[-1] or (bone==bones[1] and forearm_roll):
            # The aim alone leaves wrist roll unconstrained. Align the knuckle
            # row with the camera plane so the palm reads in a greeting.
            index=rig.data.bones["index.01."+side]
            pinky=rig.data.bones["pinky.01."+side]
            spread=rotation @ (pinky.head_local-index.head_local)
            axis=direction.normalized()
            natural=(spread-axis*spread.dot(axis)).normalized()
            wanted=axis.cross(palm_normal).normalized()
            if side=="R":
                wanted.negate()
            angle=atan2(axis.dot(natural.cross(wanted)),natural.dot(wanted))
            rotation=Quaternion(axis,angle*(palm if bone==bones[-1] else forearm_roll)) @ rotation
        bone.rotation_quaternion=rest.inverted() @ parent.inverted() @ rotation @ rest
        parent=rotation


def author_clips(rig, meshes, fit_landmark):
    scene=bpy.context.scene
    actions=list(bpy.data.actions)
    # In each row: wrist target, elbow pole and relaxed fingertip direction.
    rests={side:((sign*.438,-.087,.710),(sign*.364,.057,.854),(sign*.615,-.27,-.764))
           for side,sign in (("L",1),("R",-1))}
    frames={"idle":[(1,0),(289,0)],"working":[(1,0),(21,.89),(61,1),(99,.84),(121,0)],
            "nod":[(1,0),(6,.14),(12,1),(16,1),(23,.10),(28,0)],"attention":[(1,0),(14,1),(30,.82),(46,0)],
            "celebrate":[(1,0),(12,.94),(21,1),(29,.93),(36,.98),(49,0)]}
    closed={"idle":[(1,1),(289,1)],
            "working":[(1,1),(31,.87),(61,.50),(82,.68),(121,1)],
            "celebrate":[(1,1),(7,.54),(12,.08),(19,0),(27,.25),(34,.06),(42,.48),(49,1)],
            "attention":[(1,1),(8,.49),(14,.88),(26,.94),(37,.68),(46,1)],
            "nod":[(1,1),(7,.78),(13,.95),(21,.58),(28,1)]}
    for action in actions:
        label=action.name
        rig.animation_data.action=action
        slot=action.slots[0]
        rig.animation_data.action_slot=slot
        # Clear the imported per-frame keys on the channels we reauthor.
        # Otherwise a weight shift lasts one frame at each celebration beat.
        bag=action.layers[0].strips[0].channelbag(slot)
        rotations=[joint+"."+side for side in ("L","R") for joint in ("upper_arm","forearm","hand")]
        if label=="celebrate":
            rotations.extend(("chest","leg.L","knee.L","foot.L"))
        replaced={rig.pose.bones[name].path_from_id("rotation_quaternion") for name in rotations}
        if label=="celebrate":
            replaced.add(rig.pose.bones["leg.L"].path_from_id("location"))
        for curve in list(bag.fcurves):
            if curve.data_path in replaced:
                bag.fcurves.remove(curve)
        for mesh in meshes:
            keys=mesh.data.shape_keys
            anim=keys.animation_data_create()
            anim.action=None
        for frame,strength in frames[label]:
            scene.frame_set(frame)
            if label=="celebrate":
                # Transfer weight onto the planted right foot. The left hip is
                # under the skirt; toe and heel rise on the same leg chain.
                for joint,axis,angle in (("chest",(0,1,0),.095),("leg.L",(0,1,0),-.38),
                                         ("knee.L",(1,0,0),.62),
                                         ("foot.L",(1,0,0),.18)):
                    bone=rig.pose.bones[joint]
                    rest=bone.bone.matrix_local.to_quaternion()
                    bone.rotation_quaternion=rest.inverted() @ Quaternion(axis,angle*strength) @ rest
                    bone.keyframe_insert("rotation_quaternion",frame=frame,group=joint)
                leg=rig.pose.bones["leg.L"]
                leg.location=leg.bone.matrix_local.to_quaternion().inverted() @ Vector((0,0,.052*strength))
                leg.keyframe_insert("location",frame=frame,group=leg.name)
            for side in ("L","R"):
                w=0 if label in ("idle","nod") else strength*(.50 if label=="attention" else 1)
                # Only the frame-one standing pose defines the new arm bind.
                # perform() solves all five gestures after fitting the sleeve.
                if label=="idle" and frame==1:
                    wrist,pole,direction=rests[side]
                    sign=1 if side=="L" else -1
                    normal=Vector((-sign*.91,.36,-.20)).normalized()
                    solve_arm(rig,side,fit_landmark(wrist),fit_landmark(pole),direction,1,.76,normal)
                    for joint in ("upper_arm","forearm","hand"):
                        bone=rig.pose.bones[joint+"."+side]
                        bone.keyframe_insert("rotation_quaternion",frame=frame,group=bone.name)
                spread={"thumb":.55,"index":.32,"middle":.11,"ring":-.13,"pinky":-.40}
                for digit,fan in spread.items():
                    base=rig.pose.bones[digit+".00."+side]
                    rest=base.bone.matrix_local.to_quaternion()
                    opening=.19 if label=="idle" else w if label=="celebrate" else .18 if side=="R" else .10
                    if label=="working":
                        opening=.19+(opening-.19)*w
                    angle=fan*opening*(1 if side=="L" else -1)
                    knuckle=.035+.025*w if label=="working" else .035*(1-w)
                    if digit=="thumb":
                        knuckle*=.70
                        if label=="working" and side=="R":
                            angle+=.09*w
                    flex=Quaternion((0,0,1),knuckle*(1 if side=="R" else -1))
                    base.rotation_quaternion=rest.inverted() @ Quaternion((0,1,0),angle) @ flex @ rest
                    base.keyframe_insert("rotation_quaternion",frame=frame,group=base.name)
                # Roll the finger chain towards the palm for the typing gesture.
                fan_axis=(rig.data.bones["pinky.01."+side].head_local-
                          rig.data.bones["index.01."+side].head_local).normalized()
                if side=="R":
                    fan_axis.negate()
                for digit,rest_curl in (("thumb",.09),("index",.17),("middle",.22),("ring",.30),("pinky",.34)):
                    for segment in ("01","02"):
                        finger=rig.pose.bones[digit+"."+segment+"."+side]
                        rest=finger.bone.matrix_local.to_quaternion()
                        curl=.15+.15*w if label=="working" else .07*(1-w)
                        if digit=="thumb":
                            curl*=.57
                        relaxed=Quaternion(fan_axis,rest_curl*(.74 if segment=="02" else 1))
                        gesture=Quaternion((0,0,1),curl*(1 if side=="R" else -1))
                        finger.rotation_quaternion=rest.inverted() @ relaxed.slerp(gesture,w) @ rest
                        finger.keyframe_insert("rotation_quaternion",frame=frame,group=finger.name)
            for mesh in meshes:
                keys=mesh.data.shape_keys
                for name in ("Focus","Joy","Alert","Blink","Sleep"):
                    active={"working":"Focus","celebrate":"Joy","attention":"Alert","nod":"Blink"}.get(label)
                    key=keys.key_blocks[name]
                    key.value=strength if name==active else 0
                    key.keyframe_insert("value",frame=frame)
        for mesh in meshes:
            anim=mesh.data.shape_keys.animation_data
            jaw=mesh.data.shape_keys.key_blocks.get("MouthClose")
            if jaw:
                for frame,value in closed[label]:
                    jaw.value=value
                    jaw.keyframe_insert("value",frame=frame)
            if label=="idle":
                blink=mesh.data.shape_keys.key_blocks["Blink"]
                # A quick blink on the exhale, then a slower one before the next head turn peaks.
                for frame,value in ((77,0),(80,1),(82,1),(86,0),(192,0),(196,1),(199,1),(205,0)):
                    blink.value=value
                    blink.keyframe_insert("value",frame=frame)
            face_action=anim.action
            face_action.name=mesh.name+"_"+label
            track=anim.nla_tracks.new()
            track.name=label
            track.strips.new(label,1,face_action)
            track.mute=True
            anim.action=None
        track=rig.animation_data.nla_tracks.new()
        track.name=label
        track.strips.new(label,1,action)
        track.mute=True
    rig.animation_data.action=bpy.data.actions["idle"]
    for mesh in meshes:
        mesh.data.shape_keys.animation_data.action=bpy.data.actions[mesh.name+"_idle"]
    scene.frame_set(1)


def fit_elbows(figure):
    # The fitted elbow lies outside the rib cage. Keep turning forearm
    # influence off the underarm bridge when the wrists move inward.
    from body import smooth
    groups=figure.vertex_groups
    for vertex in figure.data.vertices:
        x,y,z=vertex.co
        if z<.745 or z>.925 or abs(x)>.34:
            continue
        side='.L' if x>0 else '.R'
        weights={groups[item.group].name:item.weight for item in vertex.groups}
        upper,fore='upper_arm'+side,'forearm'+side
        if not weights.get(upper) or not weights.get(fore):
            continue
        blend=smooth(.745,.801,z)*(1-smooth(.86,.925,z))
        # The back of the sleeve folds more tightly when the palm turns up.
        support=.56+.18*smooth(-.020,.003,y)
        shift=weights[fore]*support*blend*(1-smooth(.191,.278,abs(x)))
        groups[fore].add([vertex.index],weights[fore]-shift,'REPLACE')
        groups[upper].add([vertex.index],weights[upper]+shift,'REPLACE')


def pose_arm(rig,side,label,frame,amount):
    """Keep wrists clear of the bell skirt and aim elbows below the shoulder."""
    sign=1 if side=='L' else -1
    bones=[rig.pose.bones[name+'.'+side] for name in ('upper_arm','forearm','hand')]
    def target(x,y,z,pole,direction,normal,roll=.15,align=0):
        px,py,pz=pole
        dx,dy,dz=direction
        nx,ny,nz=normal
        solve_arm(rig,side,(sign*x,y,z),(sign*px,py,pz),(sign*dx,dy,dz),.88,roll,
                  Vector((sign*nx,ny,nz)),align)

    def rest():
        breath=amount if label=='idle' else 0
        target(.270+.002*sign+.006*breath,-.117-.006*breath,.733+.006*breath,
               (.275,.106,.790),(.19,-.58,-.79),(-.77,.64,-.30),align=.55)

    if label=='working':
        if frame in (1,121):
            rest()
            return
        tap=sign*amount
        target(.218+.004*tap,-.194,.845+.012*tap,(.32,-.045,.756),
               (-.63,-.71,-.22+.19*tap),(0,.15,-1),.10)
        return
    if label=='lift':
        # Let the hands drop just ahead of the skirt, trailing the elbows.
        sway=sign*sin(amount-.55)
        target(.266+.011*sway,-.126+.022*sign*cos(amount-.52),.719+.006*sway,
               (.255,.106,.778),(.28+.1*sway,-.52,-.85),(-.85,.44,-.23))
        # Open the underarm fold during the blend out of typing. Counter
        # most of that turn at the elbow so the fingers still point down.
        upper,fore,_=bones
        rest=upper.bone.matrix_local.to_quaternion()
        elbow=rest @ upper.rotation_quaternion @ rest.inverted() @ fore.bone.matrix_local.to_quaternion()
        for joint,basis,angle in ((upper,rest,.18),(fore,elbow,-.14)):
            axis=basis.inverted() @ Vector((0,-sign,0))
            joint.rotation_quaternion=Quaternion(axis,angle) @ joint.rotation_quaternion
        return
    if label in ('idle','ask','peek','sway','nap','fluke'):
        # These occasional gestures begin and end on the resting silhouette.
        rest()
    else:
        ease=amount if label in ('nod','dream') else 0
        target(.278+.003*sign-.009*ease,-.098-.012*ease,.736+.006*ease,
               (.256,.13,.80),(.38,-.64,-.73),(-.79,.50,-.32))
    relaxed=[b.rotation_quaternion.copy() for b in bones]
    if label in ('celebrate','greet') and side=='R':
        period=13 if label=='celebrate' else 9
        target(.332,-.141,1.052,(.40,-.050,.84),
               (.26-.42*sin((frame-12)*pi/period),-.07,.95),(0,-1,0),.26,align=.30)
    elif label=='celebrate':
        target(.34,-.136,.997,(.39,.01,.825),(.63,-.17,.73),(.28,-1,0),.26,align=.30)
    elif label=='listen':
        target(.175,-.188,.801,(.356,-.008,.824),(-.84,-.35,-.34),(-.45,.76,-.47))
        amount=.72+.23*amount
    elif label=='ask' and side=='R':
        target(.257,-.210,.829,(.357,-.025,.79),(-.16,-.91,.28),(-.23,-.07,.95),.32,align=.66)
    elif label=='attention':
        target(.216,-.147,.754,(.32,.03,.82),(-.64,-.45,-.53),(-1,.66,-.1),.26)
    elif label=='nod':
        target(.235,-.138,.742,(.325,.053,.794),(-.28,-.56,-.73),(-.62,.69,-.27))
    elif label=='sway':
        target(.32,-.156,.811,(.307,.064,.74),(.72,-.63,-.14),(-.15,.5,-.82))
    elif label=='peek' and side=='R':
        target(.239,-.178,.832,(.325,.012,.761),(-.32,-.87,.25),(-.55,.51,-.52))
    elif label in ('dream','nap'):
        target(.241,-.126,.729,(.27,.106,.812),(.08,-.48,-.84),(-.68,.72,-.11),align=.53)
    else:
        return
    for bone,start in zip(bones,relaxed):
        bone.rotation_quaternion=start.slerp(bone.rotation_quaternion,amount)


def perform(scene,rig):
    """Pose against the fitted joints. Angles are in chest space, in degrees."""
    from math import radians
    from mathutils import Euler
    # Frame, pitch, cant, gaze direction, gesture, hair lag, tail sweep.
    beats={
        # Two unequal breaths. The fringe settles after the head, then the
        # flukes coast into a still hold before the next inhale.
        "idle":[(1,0,0,0,0,0,0),(34,-1.6,1.2,1.8,.84,-1.3,.8),
                (49,-2.1,1.7,2.1,1,-.4,1.8),(65,-1.7,1.5,1.9,.88,1.6,2.4),
                (106,.45,-.3,.1,.09,.8,-.7),(126,0,0,0,0,0,0),
                (148,0,0,0,0,0,0),(180,-1.2,-1.6,-1.8,.78,-1.4,-.8),
                (202,-1.6,-2.1,-2.5,.74,.3,-1.8),(221,-.8,-1.6,-2,.40,1.3,-2.4),
                (254,.4,.25,0,0,.3,.4),(271,0,0,0,0,0,0),(289,0,0,0,0,0,0)],
        "working":[(1,0,0,0,0,0,0),(21,9,-3,-4,1,1,-1),
                   (39,8,-2,-3,-1,2,2),(61,5,4,4,1,-2,1),
                   (79,8,3,2,-1,2,-2),(99,8,-1,-2,.7,1,-1),
                   (121,0,0,0,0,0,0)],
        "attention":[(1,0,0,0,0,0,0),(6,-4,-4,1,.35,-1,3),
                     (14,1,-7,-5,1,5,-8),(20,-2,-4,-2,.90,-2,2),
                     (29,2,3,3,.95,-4,-6),(37,-1,2,1,.52,3,4),
                     (46,0,0,0,0,0,0)],
        "nod":[(1,0,0,0,0,0,0),(6,-4,-1,0,.10,0,2),
               (13,19,2,-1,1,-8,-4),(16,16,2,0,.88,-2,-6),
               (23,-2,0,0,.15,6,2),(28,0,0,0,0,0,0)],
        "celebrate":[(1,0,0,0,0,0,0),(6,3,-3,2,.25,2,6),
                     (12,-3,6,0,.94,-5,-4),(21,-5,10,3,1,-6,-9),
                     (29,-4,7,-2,.96,4,-5),(36,-3,9,1,1,-2,-7),
                     (42,2,4,0,.48,5,5),(49,0,0,0,0,0,0)]
    }
    bones=rig.pose.bones
    arms=('upper_arm','forearm','hand')
    joints=['head','hair.L','hair.R','hair.back','tail.base','tail.flukes','tail.fan']
    joints.extend(j+'.'+s for s in ('L','R') for j in arms)
    paths={bones[j].path_from_id('rotation_quaternion') for j in joints}
    animation=rig.animation_data
    for label,timing in beats.items():
        action=bpy.data.actions[label]
        animation.action=action
        animation.action_slot=action.slots[0]
        curves=action.layers[0].strips[0].channelbag(action.slots[0]).fcurves
        replaced=paths.copy()
        if label=='idle':
            # The imported chest has a baked location and scale on every
            # frame. Replace both so the breath can interpolate between keys.
            chest=bones['chest']
            chest.scale=(1,1,1)
            replaced.update(chest.path_from_id(channel) for channel in ('location','scale'))
        for curve in list(curves):
            if curve.data_path in replaced:
                curves.remove(curve)
        previous={}
        for frame,pitch,cant,yaw,amount,lag,tail in timing:
            def rotate(name,x,y,z):
                rest=bones[name].bone.matrix_local.to_quaternion()
                q=Euler(tuple(map(radians,(x,y,z)))).to_quaternion()
                bones[name].rotation_quaternion=rest.inverted() @ q @ rest

            if label=='idle':
                # The shoulders follow the breath without a separate wrist swing.
                chest.location=chest.bone.matrix_local.to_quaternion().inverted() @ Vector((.006*cant,0,.018*amount))
                chest.keyframe_insert('location',frame=frame,group='chest')
            rotate('head',pitch,cant,yaw)
            rotate('tail.base',-.55*tail,.32*tail,tail)
            rotate('tail.flukes',.8*lag,tail+.3*lag,-.46*tail)
            rotate('tail.fan',.64*lag,-.79*lag,.38*tail)
            rotate('hair.back',lag,-.35*cant,.6*lag)
            for side,sign in (('L',1),('R',-1)):
                rotate('hair.'+side,.52*lag,lag-.45*cant,.35*lag*sign)
                pose_arm(rig,side,label,frame,amount)
            for name in joints:
                bone=bones[name]
                q=bone.rotation_quaternion.copy()
                if name in previous:
                    q.make_compatible(previous[name])
                previous[name]=q
                bone.rotation_quaternion=q
                bone.keyframe_insert('rotation_quaternion',frame=frame,group=name)
    animation.action=bpy.data.actions['idle']
    animation.action_slot=animation.action.slots[0]
    scene.frame_set(1)


def support_wrists(scene, rig):
    """Share axial roll with the existing twist bones without moving the palms."""
    from body import smooth
    from math import exp
    animation=rig.animation_data
    idle=animation.action
    for side in ('L','R'):
        fore,twist,hand=[rig.pose.bones[name+'.'+side] for name in ('forearm','forearm_twist','hand')]
        wrist=hand.bone.head_local
        axis=(wrist-fore.bone.head_local).normalized()
        # Transfer only the forearm contribution. Both the skin and its
        # inverted outline must keep the same fit through the heel of the hand.
        for name in ('Whale Girl / continuous figure','Contour / Whale Girl palms'):
            obj=scene.objects[name]
            lower=obj.vertex_groups[fore.name]
            roll=obj.vertex_groups.get(twist.name) or obj.vertex_groups.new(name=twist.name)
            for v in obj.data.vertices:
                weight=next((g.weight for g in v.groups if g.group==lower.index),0)
                if not weight and not any(obj.vertex_groups[g.group].name==hand.name for g in v.groups):
                    continue
                along=(v.co-wrist).dot(axis)
                share=weight*smooth(-.13,-.024,along)
                if share:
                    if share==weight:
                        lower.remove([v.index])
                    else:
                        lower.add([v.index],weight-share,'REPLACE')
                    roll.add([v.index],share,'REPLACE')
                # Ease the narrow wrist into the base of the thumb.
                radial=v.co-wrist-axis*along
                v.co+=radial*(.105*exp(-((along-.005)/.029)**2))
            obj.data.update()

        # Twist Y follows the fitted forearm. Express the hand rotation
        # in that frame, keeping swing and the bowl contact on the hand.
        basis=twist.bone.matrix_local.to_quaternion().inverted() @ hand.bone.matrix_local.to_quaternion()
        for track in animation.nla_tracks:
            action=track.strips[0].action
            animation.action=action
            animation.action_slot=action.slots[0]
            curves=action.layers[0].strips[0].channelbag(action.slots[0]).fcurves
            for curve in list(curves):
                if curve.data_path==twist.path_from_id('rotation_quaternion'):
                    curves.remove(curve)
            channels=[curves.find(hand.path_from_id('rotation_quaternion'),index=i) for i in range(4)]
            for key in channels[0].keyframe_points:
                frame=key.co.x
                q=Quaternion([c.evaluate(frame) for c in channels]).normalized()
                _,roll=(basis @ q @ basis.inverted()).to_swing_twist('Y')
                twist.rotation_quaternion=Quaternion((0,1,0),.55*roll)
                twist.keyframe_insert('rotation_quaternion',frame=frame,group=twist.name)
    animation.action=idle
    animation.action_slot=idle.slots[0]
    scene.frame_set(1)
