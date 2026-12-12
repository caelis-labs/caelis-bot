"""Fit the standing figure, joint pivots and sewn layers to one set of landmarks."""
import bpy
from math import exp
from mathutils import Quaternion, Vector
from body import smooth
from dress import SLEEVE_SECTIONS


def fit_stature(scene, rig):
    # Keep the head socket and crown fixed relative to the eye line.
    # In head widths the visible legs and shoes, skirt and bodice span
    # about .30, .79 and .37. Fit each region independently.
    rise = .018
    heights = [(0,0),(.12,.113),(.265,.215),(.48,.467),(.72,.732),
               (.935,.949),(.998,1.016)]

    def height(z):
        for (a,b),(c,d) in zip(heights,heights[1:]):
            if z <= c:
                return b+(d-b)*(z-a)/(c-a)
        return z+rise

    def head(p):
        # Carry the cheeks into a lower, round jaw while leaving the
        # mouth centre and the head socket in their original positions.
        x,y,z=p
        pad=exp(-((abs(x)-.140)/.085)**2-((z-1.066)/.062)**2)
        pad*=(1-smooth(1.075,1.13,z))*smooth(.025,.090,abs(x))*(1-smooth(-.065,.04,y))
        return Vector((x*(1+.055*pad),y-.016*pad,z+rise-.018*pad))

    def tail(p):
        x,y,z=p
        return Vector((x*1.18,y,.64+(z-.64)*.98-.027*smooth(.14,.49,y)))

    def leg(p):
        x,y,z=p
        sign=1 if x>=0 else -1
        calf=smooth(.09,.18,z)*(1-smooth(.25,.34,z))
        distance=.006+.016*(1-smooth(.12,.375,z))
        width=1+.055*calf
        return Vector((x+(x-sign*.113)*(width-1)+sign*distance,
                       .02+(y-.02)*(1-.14*calf),height(z)))

    def dress(p):
        x,y,z=p
        waist=smooth(.32,.73,z)
        # The skirt springs away from the waistband, then turns inward
        # at the lace. Move the facing and embroidery on the same arc.
        flare=.165*exp(-((z-.535)/.161)**2)*(1-smooth(.60,.74,z))
        return Vector((x*(.98-.22*waist+flare),.021+(y-.021)*(1.09-.185*waist+.6*flare),height(z)))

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
        turn=Quaternion((0,1,0),-.123*sign)
        start=Vector((.157*sign,shoulder.y,.931))
        spread[sign]=(shoulder,axis,reach,turn,start)

    def limb(p, sign):
        # Shorten each arm along its axis, without stretching the fingers. Follow
        # the twist smoothly from the elbow through the wrist into the palm.
        shoulder,axis,reach,turn,start=spread[sign]
        t=(p-shoulder).dot(axis)
        fraction=t/reach
        radial=p-shoulder-axis*t
        wrist=smooth(.72,1.04,fraction)
        twist=Quaternion(axis,sign*.08*smooth(.53,1.04,fraction))
        length=t-.175*max(0,min(reach,t))-.24*max(0,t-reach)
        width=.77+.10*wrist
        elbow=reach*.825*.53
        bend=Quaternion((0,1,0),-.398*sign)
        rotation=turn @ Quaternion().slerp(bend,smooth(.28,.74,fraction))
        centre=axis*min(length,elbow)+bend @ axis*max(0,length-elbow)
        return start+turn @ centre+rotation @ twist @ radial*width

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
        result=limb(p,side)+Vector((side*.045,-.009,-.013))*pull
        if row is None:
            return result
        _,axis,_,turn,start=spread[side]
        axis=turn @ axis
        offset=result-start
        normal=offset-axis*offset.dot(axis)
        # Round the puff over the elbow and flare the lace without
        # scaling the cuff band or its sewn button.
        ease=(.16,.22,.22,.15,.02,-.03,.00,.05,.05,.01,.00,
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
    scene.frame_set(1)
