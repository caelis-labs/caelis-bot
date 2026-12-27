"""Blender authoring check for the continuous figure and its performances."""
import bpy
import bmesh
from mathutils.bvhtree import BVHTree

scene = bpy.context.scene
body = scene.objects['Whale Girl / continuous figure']
rig = body.find_armature()
assert rig and len([o for o in scene.objects if o.type == 'ARMATURE']) == 1
# Thin, reversed hair shells should follow every lock through fitting.
# Detached contours leave solid dark hooks at the ends of moving curls.
shells = [o for o in scene.objects if o.name.startswith("Contour / Hair /")]
assert shells, "no hair outlines"
for shell in shells:
    lock = scene.objects[shell.name.removeprefix("Contour / ")]
    assert len(shell.data.vertices) == len(lock.data.vertices)
    gap = max((a.co-b.co).length for a,b in zip(shell.data.vertices,lock.data.vertices))
    assert gap < .004, (shell.name, "detached contour", gap)

bm = bmesh.new()
bm.from_mesh(body.data)
assert all(e.is_manifold for e in bm.edges), 'body has an open or non-manifold edge'
assert len(bm.verts) - len(bm.edges) + len(bm.faces) == 2
seen = set()
pending = [next(iter(bm.verts))]
while pending:
    v = pending.pop()
    if v not in seen:
        seen.add(v)
        pending.extend(e.other_vert(v) for e in v.link_edges)
assert len(seen) == len(bm.verts), 'body is disconnected'
bm.free()

triangles = [p.vertices[:] for p in body.data.polygons]
neighbors = [set(t) for t in triangles]
assert all(len(t) == 3 for t in triangles)
for vertex in body.data.vertices:
    assert 1 <= len(vertex.groups) <= 4
    assert abs(sum(g.weight for g in vertex.groups)-1) < .0001
    assert all(body.vertex_groups[g.group].name in rig.data.bones for g in vertex.groups)


def intersections(mesh, pose=None):
    coords = [v.co[:] for v in mesh.vertices]
    tree = BVHTree.FromPolygons(coords, triangles, all_triangles=True)
    if pose:
        # The shoulder cap is sewn into the bodice. Only the ivory cuff
        # (slot 1) needs continuous clearance from the underlying skin.
        for sleeve in sleeves:
            cloth = sleeve.evaluated_get(depsgraph).data
            if any(cloth.polygons[j].material_index == 1 for _,j in tree.overlap(BVHTree.FromObject(sleeve,depsgraph))):
                failures.append((*pose,sleeve.name,'skin through cuff'))
    return sum(1 for a,b in tree.overlap(tree) if a<b and neighbors[a].isdisjoint(neighbors[b]))


assert intersections(body.data) == 0, 'rest mesh intersects itself'
depsgraph = bpy.context.evaluated_depsgraph_get()

def surface(obj):
    mesh = obj.evaluated_get(depsgraph).data
    return BVHTree.FromPolygons([v.co[:] for v in mesh.vertices], [p.vertices[:] for p in mesh.polygons])


shoes = [o for o in scene.objects if o.name.startswith(('Mary Jane upper.', 'Mary Jane heel.'))]
skirt = scene.objects['Caelis / sage flared skirt']
assert len(shoes) == 4
# The fluke used to pierce the long curls even at rest. Include the
# turning stem and the raised cuff when she brings the bowl to her face.
locks = [o for o in scene.objects if o.get('caelisLayer') == 'back_hair']
assert locks
stem = scene.objects['Whale tail']
fan = scene.objects['Paired whale flukes']
sleeves = [scene.objects['Gathered sleeve and lace.'+side] for side in ('L','R')]
clearance = [(lock, other) for lock in locks for other in [stem,fan,skirt,*sleeves]]
clearance.append((fan,skirt))
for side in ('L','R'):
    fin = scene.objects['Scalloped head fin.'+side]
    for lock in ('Upper flick','Outer flick','Sea spray'):
        clearance.append((fin,scene.objects['Hair / '+lock+'.'+side]))


def check_clearance(name, frame):
    trees = {}
    for a,b in clearance:
        for obj in (a,b):
            if obj not in trees:
                trees[obj] = BVHTree.FromObject(obj,depsgraph)
        if trees[a].overlap(trees[b]):
            failures.append((name,frame,a.name,b.name))
    if not trees[stem].overlap(trees[fan]):
        failures.append((name,frame,'detached flukes'))


failures = []
for name in ('idle','working','attention','nod','celebrate','peek','sway','ask','listen','dream','greet','lift','fluke','nap','rice'):
    anim = rig.animation_data
    anim.action = bpy.data.actions[name]
    anim.action_slot = anim.action.slots[0]
    first,last = map(int,anim.action.frame_range)
    # Sample between keys as the hanging feet swing below the lace.
    steps = 2 if name == 'lift' else 1
    samples = (last-first)*steps+1
    for sample in range(samples):
        frame = first+sample/steps
        scene.frame_set(int(frame),subframe=frame%1)
        check_clearance(name,frame)
        count = intersections(body.evaluated_get(depsgraph).data, (name,frame))
        if count:
            failures.append((name,frame,count))
        # The stocking and shoe meshes share their foot's lateral motion.
        # Keep the whole shoe on its side of the midline during leg swings.
        for shoe in shoes:
            side = 1 if shoe.name.endswith('.L') else -1
            if any(side * v.co.x <= 0 for v in shoe.evaluated_get(depsgraph).data.vertices):
                failures.append((name,frame,shoe.name,'crossed midline'))
        if name == 'lift':
            hem = surface(skirt)
            for shoe in shoes:
                if surface(shoe).overlap(hem):
                    failures.append((name,frame,shoe.name))
    print(name,samples,'samples checked',flush=True)

# A clean key pose at either end can still pinch the underarm at a
# partial rotation, especially when lifting a working or waiting figure.
def sample_pose(name, frame):
    anim.action = bpy.data.actions[name]
    anim.action_slot = anim.action.slots[0]
    scene.frame_set(frame)
    return [bone.matrix_basis.copy() for bone in rig.pose.bones]


transitions = [('working',60,1),('working',38,36),('listen',30,1),
               ('ask',19,1),('peek',38,1),('sway',44,1),
               ('rice',45,1),('rice',60,36),('rice',70,1),
               ('nap',108,36),('fluke',46,1)]
for name, frame, held in transitions:
    first,second = sample_pose(name,frame),sample_pose('lift',held)
    anim.action = None
    for weight in (.15,.25,.35,.45,.55,.65,.75,.85):
        for bone,start,end in zip(rig.pose.bones,first,second):
            bone.matrix_basis = start.lerp(end, weight)
        depsgraph.update()
        count = intersections(body.evaluated_get(depsgraph).data, (name,frame,'lift',held,weight))
        if count:
            failures.append((name,frame,'lift',held,weight,count))
print(len(transitions)*8,'suspension blends checked',flush=True)
assert not failures, failures
