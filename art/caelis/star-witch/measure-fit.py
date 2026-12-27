"""Fit review using per-frame skinning matrices sampled from the actual GLB."""
import json
import sys
from collections import defaultdict
from pathlib import Path

import bpy
import numpy as np
from mathutils.bvhtree import BVHTree


sc = bpy.context.scene
source = Path(sys.argv[-2])
motion = json.loads(source.read_bytes())
wrists = json.loads(source.with_name("wrists.json").read_bytes())
bones = motion.pop('bones')
seams = motion.pop('seams', [])
if seams:
    # The application slightly eases the stock cotton only when animated.
    # Match by original bind coordinates. Blender and glTF split seams differently.
    fitted = {tuple(row[:3]): row[3:] for row in seams}
    rings = {}
    for side in ('L', 'R'):
        cuff = sc.objects['Caelis / wrist binding ' + side]
        rim = cuff.data.vertices[160:192]
        assert all(len(v.groups) == 1 and cuff.vertex_groups[v.groups[0].group].name == 'forearm.' + side for v in rim)
        rings['forearm' + side] = [[x, z, -y] for x, y, z in (cuff.matrix_world @ v.co for v in rim)]
    Path(sys.argv[-1]).with_name('cuff-rims.json').write_text(json.dumps(rings))

parts = {
    'body':['continuous fitted body'],
    'sleeves':['connected blouse and sleeves','Bishop sleeves'],
    'skirt':['sage flared skirt','Star chart, pleated','Luminous frill','cream gathered petticoat'],
    'cuffs':['Turned cuff','wrist binding'],
    'boots':['Notched boot','sage shoe','shoe sole','Outsole','Gold welt'],
    'sock':['Frilled sock','ivory sock'],
    'hair':[],
}


if sc.get("desktopPetCostume") == "berry-winter-v1":
    parts["skirt"] += ["Pleated tartan", "Vanilla frill", "Bound hem", "Strawberry", "Seed", "Calyx", "Blanket stitch"]
    parts["cuffs"] += ["Berry welt", "Cuff binding"]
    parts["boots"] += ["Lace-up boot", "Shearling roll", "Quarter seam", "Heel seam", "Eyelet", "Cross lace", "Welt", "Lace loop", "Lace knot", "Lace end"]
    parts["sock"] += ["Ribbed sock", "Sock facing"]
    parts["sleeves"] += ["Underarm gusset"]


class Block:
    def __init__(self, name, terms):
        points, weights, faces, objects = [], [], [], []
        for obj in sc.objects:
            if obj.type!='MESH':
                continue
            if name=='hair':
                if obj.get('caelisLayer') != 'hair' or min(v.co.z for v in obj.data.vertices)>1.16:
                    continue
            elif not any(t in obj.name for t in terms):
                continue
            offset = len(points)
            for v in obj.data.vertices:
                x,y,z = obj.matrix_world @ v.co
                if seams and 'connected blouse and sleeves' in obj.name:
                    x,z,forward = fitted.pop((x,z,-y),(x,z,-y))
                    y = -forward
                points.append([x,z,-y,1])
                weights.append({bones.index(obj.vertex_groups[g.group].name.replace('.','')):g.weight for g in v.groups})
            for f in obj.data.polygons:
                faces.append([v+offset for v in f.vertices])
                objects.append(obj.name)
        self.points = np.asarray(points)
        self.offsets = None
        if name == "body":
            # Match exported offsets by bind position as for the sleeve seams.
            self.offsets = np.zeros((2, len(points), 4))
            for delta, rows in zip(self.offsets, wrists["targets"], strict=True):
                offsets = {tuple(row[1:4]): row[4:] for row in rows}
                for i, point in enumerate(points):
                    delta[i, :3] = offsets.pop(tuple(point[:3]), (0, 0, 0))
                assert not offsets, f"{len(offsets)} unmatched wrist coordinates"
        self.faces = faces
        self.objects = objects
        self.weights = np.zeros((len(points),len(bones)))
        for i,row in enumerate(weights):
            for b,w in row.items():
                self.weights[i,b] = w
        active = np.flatnonzero(np.any(self.weights, axis=0))
        self.active = active
        self.weights = self.weights[:,active]
        assert len(points) and np.allclose(self.weights.sum(axis=1),1.),name

    def rest(self, index):
        x,z,y,w = self.points[self.faces[index]].mean(axis=0)
        return [round(x,4),round(-y,4),round(z,4)]

    def update(self, matrices, amounts):
        transform = self.weights @ matrices[self.active]
        points = self.points
        if self.offsets is not None:
            points = points + np.einsum('i,ijk->jk', amounts, self.offsets)
        p = np.einsum('ni,nij->nj', points, transform.reshape(-1,4,4))
        self.xyz = p[:,:3]
        self.tree = BVHTree.FromPolygons(self.xyz.tolist(), self.faces)


blocks = {k:Block(k,v) for k,v in parts.items()}
if seams:
    assert not fitted, f'{len(fitted)} unmatched underarm coordinates'
pairs = [('body','skirt'),('body','cuffs'),('body','boots'),('sleeves','skirt'),
         ('cuffs','skirt'),('hair','skirt'),('hair','boots'),('hair','sleeves'),
         ('hair','cuffs'),('skirt','boots'),('skirt','sock'),('body','sleeves')]
results = {}
for name,frames in motion.items():
    episode = defaultdict(list)
    for frame,values,*_ in frames:
        matrices = np.array(values[:16 * len(bones)]).reshape(len(bones),16)
        for piece in blocks.values():
            piece.update(matrices, wrists["weights"][name][str(frame)])
        for a,b in pairs:
            u,v = blocks[a],blocks[b]
            hits = u.tree.overlap(v.tree)
            if (a,b)==('body','sleeves'):
                # The stock internal torso, waist and neck joins have deliberate contact.
                hits = [(i,j) for i,j in hits if abs(u.rest(i)[0])>.21]
            if hits:
                episode[a+'/'+b].append([frame,len(hits),[[u.objects[i],v.objects[j],u.rest(i),v.rest(j)] for i,j in hits[::max(1,len(hits)//6)]]])
    results[name] = episode
    print(name,len(frames),'samples',', '.join('%s %d (peak %d)'%(k,len(v),max(p[1] for p in v)) for k,v in episode.items()),flush=True)
with open(sys.argv[-1],'w') as out:
    json.dump(results,out)
print(sum(map(len, motion.values())), "frames,", len(results), "episodes")
if sc.get("desktopPetCostume") in ("star-witch-v1", "berry-winter-v1"):
    assert all(set(row) <= {"body/sleeves"} for row in results.values()), "Review unexpected contacts"
    # Joint folds can be internal. Check actual visibility with render.mjs sleeves.
