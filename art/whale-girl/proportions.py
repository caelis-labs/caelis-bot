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
        # Bring the ankle under the knee, retaining the soft calf contour.
        distance=.006+.006*(1-smooth(.12,.375,z))
        width=.914+.029*calf+.086*smooth(.28,.39,z)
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
        # Give the shoulder straps more room above the fitted waistband.
        width=.93-.17*waist+.225*shoulder-.145*neck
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
        start=Vector((.180*sign,shoulder.y,.931))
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
        elif name.startswith(("Mary Jane","Caelis / ivory sock","Stocking instep")):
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


def tailor_sleeves(scene,rig):
    """Fit a longer lower arm under each gather without changing finger lengths."""
    moves={}
    for side in ('L','R'):
        shoulder=rig.data.bones['upper_arm.'+side].head_local
        wrist=rig.data.bones['hand.'+side].head_local
        elbow=rig.data.bones['forearm.'+side].head_local
        axis=(wrist-elbow).normalized()
        line=(elbow-shoulder).normalized()
        high=line*.012
        low=axis*.045
        moves[side]=(high,high+low)
        # Restrict the fit to the arm band between the hips and chin.
        for name in ('Whale Girl / continuous figure','Contour / Whale Girl palms'):
            obj=scene.objects[name]
            for v in obj.data.vertices:
                if (v.co.x>0)!=(side=='L') or abs(v.co.x)<.14 or not .68 < v.co.z < 1.04:
                    continue
                aft=smooth(-.012,.115,(v.co-elbow).dot(axis))
                upper=smooth(.01,.14,(v.co-shoulder).dot(line))
                # Allow the underside of the gathered sleeve to fold without
                # exposing the upper arm as it swings back at the shoulder.
                centre=shoulder+line*(v.co-shoulder).dot(line)
                pressure=.21*smooth(.14,.171,abs(v.co.x))*(1-smooth(.193,.264,abs(v.co.x)))
                v.co=v.co.lerp(centre,pressure)+high*upper+low*aft
            obj.data.update()
        sleeve=scene.objects['Gathered sleeve and lace.'+side]
        vertices=sleeve.data.vertices
        centres=[]
        for i in range(0,len(vertices),SLEEVE_SECTIONS):
            ring=vertices[i:i+SLEEVE_SECTIONS]
            centres.append(sum((v.co for v in ring),Vector())/len(ring))
        def refit(p,row):
            radial=p-centres[row]
            narrowing=(.142-.054*smooth(12,18,row))*smooth(1,6,row)
            narrowing+=.056*smooth(10,14,row)*(1-smooth(14,18,row))
            narrowing-=.21*smooth(1,5,row)*(1-smooth(7,11,row))
            # Expose a little wrist between the flounce and the thumb.
            narrowing+=.046*smooth(14,18,row)
            cap=smooth(.008,.052,-radial.y)*(1-smooth(3,6,row))*smooth(0,2,row)
            return p-Vector((0,.013*cap,0))-radial*narrowing+high*smooth(2,7,row)+(low-axis*.015)*smooth(7,17,row)
        for prefix in ('','Contour / '):
            for name in ('Gathered sleeve and lace.', 'Pearl cuff button.'):
                obj=scene.objects.get(prefix+name+side)
                if obj is None:continue
                for v in obj.data.vertices:
                    v.co=refit(v.co,v.index//SLEEVE_SECTIONS if name.startswith('Gathered') else 17)
                if name.startswith('Gathered'):
                    # Roll the two ivory flounces over the gathered edge.
                    for row in (11,12,13,17,18,19,20):
                        first=row*SLEEVE_SECTIONS
                        ring=obj.data.vertices[first:first+SLEEVE_SECTIONS]
                        pts=[v.co.copy() for v in ring]
                        for i,v in enumerate(ring):
                            v.co=.46*pts[i]+.27*(pts[i-1]+pts[(i+1)%len(pts)])
                obj.data.update()
    bpy.context.view_layer.objects.active=rig
    rig.select_set(True)
    bpy.ops.object.mode_set(mode='EDIT')
    edits=rig.data.edit_bones
    shifts=[]
    for side,(high,both) in moves.items():
        upper=edits['upper_arm.'+side]
        fore=edits['forearm.'+side]
        shifts.append((upper,upper.head.copy(),upper.tail+high))
        shifts.append((fore,fore.head+high,fore.tail+both))
        for child in fore.children_recursive:
            shifts.append((child,child.head+both,child.tail+both))
    for joint,head,tail in shifts:
        joint.head,joint.tail=head,tail
    bpy.ops.object.mode_set(mode='OBJECT')
    scene.frame_set(1)


def clear_curls(scene):
    for obj in scene.objects:
        name=obj.name.removeprefix('Contour / ')
        if not name.startswith(('Hair / Breaking wave','Hair / Under curl','Hair / Collar wave')):continue
        # The two cheek curls follow the temples more closely than the back hair.
        if 'Breaking wave' not in name:
            head=obj.vertex_groups.get('head') or obj.vertex_groups.new(name='head')
            for v in obj.data.vertices:
                for g in list(v.groups):
                    group=obj.vertex_groups[g.group]
                    if group==head:continue
                    weight=.57*g.weight
                    group.add([v.index],weight,'SUBTRACT')
                    head.add([v.index],weight,'ADD')
        for v in obj.data.vertices:
            x,y,z=v.co
            if 'Breaking wave' in name:
                v.co.y+=.104*(1-smooth(.815,1.145,z))
            else:
                blend=1-smooth(.96,1.20,z)
                # Curl outwards above the lace as the bowl rises.
                v.co.z+=.106*blend
                if 'Collar wave' in name:
                    # Leave room for the flounce as the bowl reaches the mouth.
                    v.co.z+=.005*(1-smooth(1.065,1.20,v.co.z))
                v.co.y-=.018*blend
                v.co.x*=1-.022*blend
        obj.data.update()


def seat_cuffs(scene, rig):
    """Fit the two gathers to the new forearm and keep the band on that bone."""
    for side in ('L','R'):
        elbow=rig.data.bones['forearm.'+side].head_local
        axis=(rig.data.bones['hand.'+side].head_local-elbow).normalized()
        sleeve=scene.objects['Gathered sleeve and lace.'+side]
        shell=scene.objects['Contour / '+sleeve.name]
        button=scene.objects['Pearl cuff button.'+side]
        n=SLEEVE_SECTIONS
        # The old sleeve still carried upper-arm weights halfway down the
        # forearm. Ease those out above the lace so a bent elbow cannot pull
        # the inside of the band through the wrist.
        def bind(obj,v,amount):
            fore=obj.vertex_groups['forearm.'+side]
            shifts=[(g.group,g.weight*amount) for g in v.groups if g.group!=fore.index]
            for group,weight in shifts:
                obj.vertex_groups[group].add([v.index],weight,'SUBTRACT')
                fore.add([v.index],weight,'ADD')
        for i in range(9,len(sleeve.data.vertices)//n):
            ring=sleeve.data.vertices[i*n:i*n+n]
            center=sum((v.co for v in ring),Vector())/n
            shift=elbow+axis*(center-elbow).dot(axis)-center
            fit=smooth(8,12,i)
            if i==17:
                anchor=min(ring,key=lambda v:(v.co-button.data.vertices[0].co).length).index
            for v in ring:
                radial=v.co-center
                radial-=axis*radial.dot(axis)
                # Preserve folds above and below the narrow woven band.
                width=max(.044-radial.length,.007)
                delta=(shift+radial.normalized()*width)*fit
                for obj in (sleeve,shell):
                    point=obj.data.vertices[v.index]
                    point.co+=delta
                    bind(obj,point,fit)
                if i==17 and v.index==anchor:
                    for point in button.data.vertices:
                        point.co+=delta
                        bind(button,point,1)
        for obj in (sleeve,shell,button):
            obj.data.update()
