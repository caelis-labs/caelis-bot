"""Fit the standing figure, joint pivots and sewn layers to one set of landmarks."""
import bpy
from mathutils import Quaternion, Vector
from body import smooth
from dress import SLEEVE_SECTIONS


def fit_stature(scene, rig):
    # Keep the face, crown, head socket and all expression keys rigid.
    # In head widths the visible legs and shoes, skirt and bodice span
    # about .68, .87 and .48. Fit each region independently.
    rise = .405
    heights = [(0,0),(.12,.177),(.265,.478),(.48,.773),(.72,1.093),
               (.935,1.333),(.998,1.403)]

    def height(z):
        for (a,b),(c,d) in zip(heights,heights[1:]):
            if z <= c:
                return b+(d-b)*(z-a)/(c-a)
        return z+rise

    def head(p):
        return p+Vector((0,0,rise))

    def tail(p):
        x,y,z=p
        return Vector((x,y,z+.382-.173*smooth(.14,.49,y)))

    def leg(p):
        x,y,z=p
        sign=1 if x>=0 else -1
        calf=smooth(.09,.18,z)*(1-smooth(.25,.34,z))
        distance=.012+.048*(1-smooth(.12,.375,z))
        width=1+.29*calf
        return Vector((x+(x-sign*.113)*(width-1)+sign*distance,
                       .02+(y-.02)*width,height(z)))

    def dress(p):
        x,y,z=p
        waist=smooth(.35,.73,z)
        return Vector((x*(1.10-.34*waist),.021+(y-.021)*(1.095-.19*waist),height(z)))

    def torso(p):
        x,y,z=p
        waist=smooth(.48,.72,z)
        shoulder=smooth(.73,.92,z)
        neck=smooth(.94,1.007,z)
        width=.93-.17*waist+.035*shoulder+.035*neck
        depth=.99-.085*waist+.17*shoulder-.13*neck
        drop=.012*shoulder*smooth(.06,.18,abs(x))
        return Vector((x*width,.021+(y-.021)*depth,height(z)-drop))

    spread={}
    for side,sign in (("L",1),("R",-1)):
        shoulder=rig.data.bones["upper_arm."+side].head_local.copy()
        wrist=rig.data.bones["hand."+side].head_local.copy()
        axis=(wrist-shoulder).normalized()
        reach=(wrist-shoulder).length
        turn=Quaternion((0,1,0),-.203*sign)
        start=Vector((.165*sign,shoulder.y,1.314))
        spread[sign]=(shoulder,axis,reach,turn,start)

    def limb(p, sign):
        # Gain reach along the arm, without stretching the fingers. Follow
        # the twist smoothly from the elbow through the wrist into the palm.
        shoulder,axis,reach,turn,start=spread[sign]
        t=(p-shoulder).dot(axis)
        fraction=t/reach
        radial=p-shoulder-axis*t
        wrist=smooth(.72,1.04,fraction)
        twist=Quaternion(axis,sign*.08*smooth(.53,1.04,fraction))
        length=t+.235*max(0,min(reach,t))+.09*max(0,t-reach)
        width=.87+.25*wrist
        return start+turn @ (axis*length+twist @ radial*width)

    def figure(p, v, groups):
        arm=sum(g.weight for g in v.groups if groups[g.group].name.startswith(
            ("upper_arm.","forearm.","forearm_twist.","hand.","thumb.","index.","middle.","ring.","pinky.")))
        if arm:
            return torso(p).lerp(limb(p,1 if p.x>0 else -1),arm)
        if p.z<.55:
            return leg(p).lerp(torso(p),smooth(.35,.55,p.z))
        return torso(p)

    def sash(p):
        return Vector((p.x,p.y-.044-.045*smooth(.48,.70,p.z),height(p.z)))

    def sleeve(p, side, row):
        # Ease the gathers down the forearm. Separate the two ruffles
        # so the turned wrist band shows between them.
        station=17 if row is None else row
        pull=.74*smooth(6,12,station)+.26*smooth(15,19,station)
        result=limb(p,side)+Vector((side*.066,-.025,-.054))*pull
        if row is None:
            return result
        _,axis,_,turn,start=spread[side]
        axis=turn @ axis
        offset=result-start
        normal=offset-axis*offset.dot(axis)
        # Round the puff over the elbow and flare the lace without
        # scaling the cuff band or its sewn button.
        ease=(.25,.26,.25,.18,.08,.06,.09,.13,.12,.10,.06,
              0,.04,.10,.10,.04,0,0,.045,.05,.06,.05)
        result+=normal*ease[row]
        result.y+=.021*smooth(.005,.06,normal.y)*(1-smooth(2,6,row))
        result.x-=side*.016*(1-smooth(2,5,row))
        result.z-=.008*(1-smooth(2,5,row))+.012*smooth(3,5,row)*(1-smooth(7,11,row))
        return result

    for obj in scene.objects:
        if obj.type!="MESH" or "deform_group" not in obj:
            continue
        name=obj.name.removeprefix("Contour / ")
        joint=obj["deform_group"]
        if joint=="head" or joint.startswith("hair."):
            transform=head
        elif joint.startswith("tail.") or name.startswith("Whale tail root"):
            transform=tail
        elif name.startswith(("Whale Girl / continuous","Whale Girl palms","Caelis / connected blouse",
                              "Pinafore shoulder frill")):
            transform=None
        elif name.startswith(("Gathered sleeve","Pearl cuff")):
            side=1 if name.endswith(".L") else -1
            for v in obj.data.vertices:
                row=v.index//SLEEVE_SECTIONS if name.startswith("Gathered sleeve") else None
                v.co=sleeve(v.co,side,row)
            obj.data.update()
            continue
        elif name.startswith(("Mary Jane","Caelis / ivory sock")):
            transform=leg
        elif name.startswith(("Caelis / sage flared skirt","Whale hem","Scalloped white apron",
                              "Pleated apron border","Embroidered whale")):
            transform=dress
        elif name.startswith(("Back waist","Back sash")):
            transform=sash
        else:
            transform=torso

        keys=obj.data.shape_keys
        if keys:
            assert transform==head,name
            for key in keys.key_blocks:
                for v in key.data:
                    v.co=transform(v.co)
            for v,base in zip(obj.data.vertices,keys.reference_key.data):
                v.co=base.co
        else:
            for v in obj.data.vertices:
                v.co=transform(v.co) if transform else figure(v.co,v,obj.vertex_groups)
                if obj.get("caelisLayer")=="back_hair" and not name.startswith(("Hair / Collar wave","Hair / Under curl")):
                    v.co.y+=.038*(1-smooth(1.12,1.54,v.co.z))
        obj.data.update()

    # Fit each endpoint with its owner. The shin shares an ankle with the
    # foot, and all metacarpals inherit exactly the wrist displacement.
    bpy.context.view_layer.objects.active=rig
    rig.select_set(True)
    bpy.ops.object.mode_set(mode="EDIT")
    edits=rig.data.edit_bones
    points=[]
    for bone in edits:
        name=bone.name
        if name=="root":
            continue
        if name=="head" or name.startswith("hair."):
            transform=head
        elif name.startswith("tail."):
            transform=tail
        elif name.startswith("skirt."):
            transform=dress
        elif name.startswith(("leg.","foot.","knee.")):
            transform=leg
        elif name in ("chest","pelvis"):
            transform=torso
        else:
            side=1 if name.endswith(".L") else -1
            transform=lambda p:limb(p,side)
        points.append((name,transform(bone.head),transform(bone.tail),bone.matrix.to_3x3().col[2].copy()))
    for name,start,end,up in points:
        bone=edits[name]
        bone.head,bone.tail=start,end
        bone.align_roll(up)
    bpy.ops.object.mode_set(mode="OBJECT")
    open_hands(rig)
    scene.frame_set(1)


def open_hands(rig):
    """Show the backs of both hands while resting. Keep the wave palm forward."""
    for name in ("idle","nod","attention","celebrate"):
        action=bpy.data.actions[name]
        curves=action.layers[0].strips[0].channelbag(action.slots[0]).fcurves
        for side,sign in (("L",1),("R",-1)):
            bone=rig.pose.bones["forearm."+side]
            path=bone.path_from_id("rotation_quaternion")
            channels=[curves.find(path,index=i) for i in range(4)]
            for points in zip(*(c.keyframe_points for c in channels)):
                frame=points[0].co.x
                weight=1
                if name=="celebrate":
                    weight=1-smooth(1,12,frame)+smooth(36,49,frame)
                if name=="attention":
                    weight=1-smooth(1,14,frame)+smooth(30,46,frame)
                rotation=Quaternion([p.co.y for p in points])
                rotation @= Quaternion((0,1,0),sign*.42*weight)
                for point,value in zip(points,rotation.normalized()):
                    point.co.y=value
            for curve in channels:
                curve.update()
