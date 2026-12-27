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
            (.091,.274,1.13,.166,.109),(.104,.316,1.01,.153,.102),
            (.155,.363,.925,.132,.086),(.229,.396,.858,.092,.068),
            (.247,.405,.791,.054,.045),(.211,.393,.739,.029,.025),
            (.207,.366,.699,.013,.012),(.236,.343,.686,.001,.001)],
        "Cascade": [
            (.123,.20,1.52,.05,.04),(.185,.214,1.34,.133,.09),
            (.213,.236,1.13,.138,.107),(.284,.295,.972,.137,.096),
            (.366,.351,.865,.114,.085),(.365,.391,.765,.075,.060),
            (.309,.399,.691,.042,.038),(.303,.381,.634,.023,.021),
            (.338,.349,.601,.011,.010),(.363,.328,.615,.001,.001)],
        "Lateral wave": [
            (.215,.114,1.49,.05,.04),(.257,.122,1.33,.126,.105),
            (.289,.131,1.144,.136,.122),(.350,.161,1.005,.131,.114),
            (.449,.216,.884,.115,.097),(.474,.265,.783,.096,.083),
            (.442,.294,.699,.072,.058),(.388,.282,.625,.049,.041),
            (.395,.249,.565,.027,.025),(.437,.212,.545,.013,.011),
            (.465,.192,.575,.001,.001)],
        "Breaking wave": [
            (.239,.099,1.39,.055,.038),(.302,.071,1.218,.066,.062),
            (.365,.044,1.063,.065,.053),(.457,.052,.949,.064,.055),
            (.522,.076,.858,.058,.047),(.548,.109,.777,.048,.037),
            (.526,.135,.701,.034,.030),(.482,.116,.658,.023,.021),
            (.486,.082,.613,.018,.014),(.520,.061,.591,.010,.008),
            (.549,.054,.618,.001,.001)],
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
            (.264,.055,1.294,.05,.035),(.313,.022,1.166,.044,.03),
            (.377,.005,1.048,.026,.021),(.447,.011,1.013,.016,.013),
            (.499,.031,1.028,.009,.008),(.504,.048,1.068,.001,.001)],
        "Sea spray": [
            (.27,.098,1.26,.039,.03),(.336,.073,1.097,.058,.042),
            (.462,.082,.986,.034,.026),(.592,.127,.929,.025,.021),
            (.650,.182,.86,.018,.014),(.634,.237,.799,.013,.009),
            (.584,.261,.774,.007,.006),(.531,.267,.790,.001,.001)],
        "Outer flick": [
            (.321,.102,1.133,.023,.016),(.401,.097,1.022,.035,.029),
            (.503,.079,.970,.025,.019),(.568,.073,.976,.013,.010),
            (.590,.096,1.025,.001,.001)],
        "Tide curl": [
            (.206,.206,1.348,.048,.037),(.271,.271,1.15,.075,.059),
            (.349,.318,1.004,.070,.056),(.453,.345,.910,.060,.046),
            (.517,.321,.813,.047,.035),(.525,.301,.729,.034,.029),
            (.482,.306,.676,.019,.017),(.451,.295,.690,.009,.009),
            (.445,.290,.718,.001,.001)],
        "Crown part": [
            (.016,.088,1.587,.04,.03),(.039,.232,1.51,.118,.061),
            (.054,.312,1.392,.141,.062),(.058,.343,1.251,.124,.062),
            (.056,.376,1.139,.093,.052),(.027,.406,1.057,.045,.032),
            (.004,.425,1.005,.001,.001)]
    }

    glance_lift={"Cascade":.062,"Lateral wave":.127,"Breaking wave":.055}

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
                # The left tips pass over the rising tail during the
                # backward glance. Stagger them before sweeping the rings
                # so their sections stay round through the turn.
                if name in glance_lift:
                    # Leave daylight between the wrist lace and the curl tips.
                    x+=.029*fall**3
                    if sign>0:
                        z+=glance_lift[name]*fall
                        y-=.043*fall
                    else:
                        z+=.031*fall
                flutter=sign*(i/(len(rings)-1))**2
                centers.append(Vector((sign*(x+.023*flutter*sin(index)),y+.017*flutter,
                                       z+.021*flutter*cos(2*index))))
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
