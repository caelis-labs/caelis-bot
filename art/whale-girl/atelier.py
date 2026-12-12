"""Finish the fitted maid layers in their standing, skinned coordinates."""
from math import atan2, cos, exp, pi, sin
from mathutils import Vector
from cel import ramp
from textiles import cloth_paint, cotton_shadow


def temple_piece(surface, name, sign, wing, end, dye):
    """Wind a ribbon over the temple, leaving its turned lip open at the top."""
    verts,faces=[],[]
    rows=10 if end else 24
    cols=9
    for i in range(rows+1):
        t=i/rows
        for j in range(cols):
            u=2*j/(cols-1)-1
            if end:
                x=wing*(.008+.028*t)+u*(.008+.010*t)
                y=.012*t-.009*sin(pi*t)+.005*u*sin(1.5*pi*t)
                z=-.008-.080*t+.011*(1-abs(u))*t**5-.006*wing*u
            else:
                a=2*pi*t
                r=(1-cos(a))/2
                x=wing*(.005+.075*r-.009*u*u*r*r)
                y=-.023*sin(a)-.006*cos(pi*u)*sin(pi*r)
                z=.011*r+u*(.012+.028*r**.72)+.006*sin(a)
            verts.append((sign*(.324+x),-.097+.67*x+y,1.349+z))

            if i and j:
                k=len(verts)-1
                faces.append((k-cols-1,k-cols,k,k-1))
    obj=surface(name,verts,faces,dye,'head',subdiv=0)
    if obj.data.polygons[cols-1].normal.y>0:
        obj.data.flip_normals()
    obj.modifiers.new('Turned edge','SOLIDIFY').thickness=.0018


def satin_shadow(v, end):
    row,col=divmod(v.index,9)
    t=row/(10 if end else 24)
    u=col/4-1
    if end:
        shadow=.24+.22*u*u+.12*sin(2*pi*t)
    else:
        a=2*pi*t
        r=(1-cos(a))/2
        shadow=.08+.15*u*u+.48*exp(-((u-.18*r)/.23)**2)*(1-r)+.34*max(0,-sin(a))
    return (1-.83*shadow,1-.77*shadow,1-.44*shadow,1)


def headpiece(scene,linear):
    objects=scene.objects
    cap=objects['Pleated pearl headdress']
    # Gather the lower edge against the band. Ease the free edge forward
    # into broad, round petals, pinching the seam in each valley.
    shades=[]
    for v in cap.data.vertices:
        row,col=divmod(v.index,6)
        t=pi*row/128
        u=col/5
        phase=28*t+.25*sin(4*t)
        pleat=(.5+.5*cos(phase))**.43
        rise=(.056+.015*pleat)*u
        base=cap.data.vertices[row*6].co
        depth=.027*u-.018*sin(pi*u)+.030*(1-pleat)*u
        v.co=base+Vector((rise*cos(t),depth,rise*sin(t)))
        shades.append(cotton_shadow(.49*(1-pleat)**2+.29*(1-u)**2+.06*u**8))
    cap.data.update()
    cotton=objects['Scalloped white apron'].data.materials[0]
    cloth_paint(cap,{0:cotton},lambda v,_:shades[v.index])
    # Share the cotton shader setup, with a separate sky-blue dye.
    dye=cotton.copy()
    dye.name='Maid / sky blue satin'
    mix=next(n for n in dye.node_tree.nodes if n.type=='MIX')
    next(s for s in mix.inputs if s.identifier=='A_Color').default_value=(*linear('4994ec'),1)
    knot=objects["Back waist knot"]
    knot.data.materials[0]=objects["Knotted collar ribbon"].data.materials[0]
    for v in knot.data.vertices:
        v.co.x*=1.22
        v.co.z=.715+1.22*(v.co.z-.709)
        v.co.y=.213+1.8*(v.co.y-.147)
    knot.data.update()
    for side in ('L','R'):
        knot=objects['Temple bow knot.'+side]
        cloth_paint(knot,{0:dye},lambda v,_:cotton_shadow(.19))
        for wing in [-1,1]:
            for label,end in [('loop',False),('end',True)]:
                piece=objects[f'Temple ribbon {label} {wing}.{side}']
                cloth_paint(piece,{0:dye},lambda v,_:satin_shadow(v,end))


def dress(scene):
    for obj in scene.objects:
        name=obj.name.removeprefix('Contour / ')
        if obj.type!='MESH':
            continue
        if name.startswith(('Back waist bow.','Back sash.','Collar bow')):
            back=name.startswith('Back')
            loop=name.startswith(('Back waist bow.','Collar bow loop.'))
            for v in obj.data.vertices:
                row,col=divmod(v.index,13)
                u=col/6-1
                t=row/(56 if loop else 36)
                r=sin(pi*t)**2 if loop else t
                v.co.x*=1+(.12 if back else .32)*r
                v.co.y+=(.021 if back else -.006)*sin(pi*r)*cos(pi*u)
                v.co.z+=(.018 if back else .008)*u*r
                if back:
                    v.co.z-=(.035*r if loop else .018*r)
                    v.co.y+=.013*r
                else:
                    v.co.y+=.006*r
                    v.co.z-=.004*r
                if not loop:
                    v.co.z-=(.029 if back else .008)*t**2
        elif name.startswith(('Caelis / sage flared skirt','Whale hem','Scalloped white apron',
                              'Pleated apron border','Embroidered whale')):
            apron=name.startswith(('Scalloped','Pleated','Embroidered'))
            for v in obj.data.vertices:
                x,y,z=v.co
                a=atan2(x,-1.42*(y-.021))
                t=1-ramp(.24,.69,z)
                wave=sin(12*a+.38*sin(3*a)+.7*z)
                pleat=t*(.026*wave+.011*sin(6*a-.6))
                v.co.x*=1+pleat-.019*sin(pi*t)
                v.co.y+=(y-.021)*pleat
                v.co.z+=t*(.009*wave+.007*cos(5*a))
                if apron:
                    # Carry both borders and the appliqué along the same drape.
                    v.co.y-=.013*exp(-((z-.56-.9*x*x)/.051)**2)*cos(17*x)**2
                    v.co.x*=.96
        else:
            continue
        obj.data.update()


def finish(scene,linear):
    headpiece(scene,linear)
    dress(scene)
