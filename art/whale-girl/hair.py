"""Swept, tapered locks in standing space. Lengths and widths are in metres."""
from math import cos, pi, sin
from mathutils import Quaternion, Vector


def sweep_back(surface, material):
    # Each control ring has a centre, half-width and thickness. Split the
    # lower mass around the waist knot. The small return curls turn back
    # towards the face and frame the larger waves from the side.
    paths = {
        "Nape": [
            (.045,.19,1.50,.065,.05),(.078,.235,1.32,.174,.093),
            (.095,.251,1.13,.191,.115),(.125,.295,1.01,.169,.103),
            (.153,.338,.91,.157,.089),(.267,.334,.823,.112,.072),
            (.310,.302,.745,.055,.046),(.267,.29,.69,.027,.022),
            (.226,.288,.699,.001,.001)],
        "Cascade": [
            (.123,.20,1.52,.05,.04),(.188,.214,1.34,.143,.09),
            (.224,.229,1.13,.159,.108),(.307,.286,.972,.155,.091),
            (.403,.342,.838,.121,.087),(.396,.371,.718,.082,.064),
            (.354,.374,.634,.043,.035),(.371,.342,.575,.019,.016),
            (.416,.32,.56,.001,.001)],
        "Lateral wave": [
            (.215,.114,1.49,.05,.04),(.257,.122,1.33,.126,.105),
            (.289,.131,1.144,.143,.122),(.356,.166,1.012,.143,.114),
            (.458,.22,.897,.128,.108),(.513,.256,.773,.104,.084),
            (.501,.266,.649,.064,.052),(.457,.239,.589,.035,.026),
            (.459,.212,.532,.016,.014),(.498,.193,.517,.001,.001)],
        "Breaking wave": [
            (.239,.099,1.39,.055,.038),(.302,.071,1.218,.066,.062),
            (.363,.044,1.065,.058,.049),(.461,.052,.946,.061,.054),
            (.506,.076,.846,.056,.046),(.502,.103,.742,.046,.034),
            (.445,.131,.653,.032,.025),(.442,.116,.580,.020,.016),
            (.476,.093,.544,.012,.008),(.507,.068,.556,.001,.001)],
        "Collar wave": [
            (.26,-.022,1.28,.034,.028),(.292,-.073,1.162,.06,.042),
            (.278,-.112,1.08,.041,.038),(.225,-.145,1.015,.037,.034),
            (.216,-.161,.956,.030,.026),(.237,-.163,.923,.021,.016),
            (.261,-.156,.934,.008,.007),(.266,-.141,.953,.001,.001)],
        "Under curl": [
            (.269,-.054,1.24,.027,.025),(.303,-.090,1.113,.045,.034),
            (.278,-.137,1.031,.026,.024),(.235,-.150,.985,.022,.017),
            (.248,-.174,.929,.015,.011),(.271,-.181,.915,.006,.005),
            (.293,-.168,.930,.001,.001)],
        "Upper flick": [
            (.264,.055,1.294,.05,.035),(.319,.021,1.181,.041,.03),
            (.38,.012,1.093,.026,.021),(.456,.021,1.062,.019,.013),
            (.512,.045,1.095,.009,.008),(.496,.071,1.137,.001,.001)],
        "Sea spray": [
            (.27,.098,1.26,.039,.03),(.346,.074,1.105,.055,.04),
            (.483,.092,1.025,.034,.026),(.614,.137,.964,.028,.021),
            (.664,.16,.86,.019,.015),(.641,.185,.807,.013,.009),
            (.575,.201,.777,.007,.006),(.532,.201,.789,.001,.001)],
        "Outer flick": [
            (.349,.102,1.114,.017,.015),(.411,.106,1.025,.034,.028),
            (.509,.122,.999,.019,.015),(.57,.134,1.024,.011,.009),
            (.566,.157,1.092,.001,.001)],
        "Crown part": [
            (.016,.088,1.587,.04,.03),(.043,.238,1.51,.098,.061),
            (.06,.296,1.392,.132,.062),(.077,.309,1.251,.113,.066),
            (.066,.352,1.139,.089,.052),(.029,.391,1.057,.045,.037),
            (.004,.405,1.01,.001,.001)]
    }

    def sample(path):
        for i,(b,c) in enumerate(zip(path,path[1:])):
            a,d=path[max(i-1,0)],path[min(i+2,len(path)-1)]
            for step in range(5):
                t=step/5
                yield tuple(.5*(2*q+(-p+r)*t+(2*p-5*q+4*r-s)*t*t+
                                 (-p+3*q-3*r+s)*t**3) for p,q,r,s in zip(a,b,c,d))
        yield path[-1]

    for side,sign in (("L",1),("R",-1)):
        for index,(name,path) in enumerate(paths.items()):
            rings=list(sample(path))
            vertices,faces=[],[]
            centers=[]
            for i,(x,y,z,w,d) in enumerate(rings):
                # Clear the puff sleeves before deriving the contour shell.
                if name not in ("Collar wave","Under curl"):
                    fall=min(1,max(0,(1.135-z)/.42))
                    y+=.038*fall*fall*(3-2*fall)
                flutter=sign*(i/(len(rings)-1))**2
                centers.append(Vector((sign*(x+.023*flutter*sin(index)),y+.017*flutter,
                                       z+.033*flutter*cos(2*index))))
            for i,(*_,width,depth) in enumerate(rings):
                t=i/(len(rings)-1)
                tangent=(centers[min(i+1,len(rings)-1)]-centers[max(0,i-1)]).normalized()
                axis=tangent.cross(Vector((0,1,0))).normalized()
                twist=.46*sin(pi*t*1.7+index*.7)
                axis=Quaternion(tangent,sign*twist) @ axis
                normal=tangent.cross(axis)
                for j in range(14):
                    a=2*pi*j/14
                    vertices.append(centers[i]+axis*width*cos(a)+normal*depth*sin(a))
                    if i:
                        k=(i-1)*14+j
                        n=(i-1)*14+(j+1)%14
                        faces.append((k,n,n+14,k+14))
            faces.extend([tuple(reversed(range(14))),tuple(range(len(vertices)-14,len(vertices)))])
            obj=surface("Hair / "+name+"."+side,vertices,faces,material,"head",0)
            obj["caelisLayer"]="back_hair"
            bone="hair.back" if name in ("Nape","Cascade","Crown part") else "hair."+side
            follow=obj.vertex_groups.new(name=bone)
            for i,center in enumerate(centers):
                w=min(1,max(0,(1.345-center.z)/.325))
                w=w*w*(3-2*w)
                row=list(range(i*14,i*14+14))
                obj.vertex_groups["head"].add(row,1-w,"REPLACE")
                follow.add(row,w,"REPLACE")
