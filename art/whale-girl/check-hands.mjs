// Check the two continuous arm-to-fingertip surfaces after glTF export.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {AnimationMixer, Box3, FrontSide, Quaternion, Vector3} from 'three';
import {GLTFLoader} from 'three/addons/loaders/GLTFLoader.js';

const bytes=readFileSync(process.argv[2]);
const {scene,animations}=await new GLTFLoader().parseAsync(bytes.buffer.slice(bytes.byteOffset,bytes.byteOffset+bytes.byteLength),'');
const mesh=scene.getObjectByName('body');
assert.ok(mesh?.isSkinnedMesh,'missing skinned hand surface');
const {position,skinIndex,skinWeight}=mesh.geometry.attributes;
const edgeCounts=new Map();
const neighbors=new Map();
const coords=new Map();
const joints=mesh.skeleton.bones;
const ids=[];
const wrists={L:0,R:0};
const shoulders={L:0,R:0}, hips={L:0,R:0};
const weighted=new Set();
for(let i=0;i<position.count;i++){
  // UV and shading seams may split one spatial vertex in the GLB.
  const coord=[position.getX(i),position.getY(i),position.getZ(i)].join(',');
  if(!coords.has(coord))coords.set(coord,coords.size);
  ids.push(coords.get(coord));
  let total=0;
  const blend=new Set();
  for(let j=0;j<4;j++){
    const w=skinWeight.getComponent(i,j);
    total+=w;
    if(w>.04){
      const name=joints[skinIndex.getComponent(i,j)].name;
      blend.add(name);
      weighted.add(name);
    }
  }
  assert.ok(Math.abs(total-1)<.0002,'unnormalized arm skin weights');
  for(const side of ['L','R']){
    if(blend.has('forearm'+side))assert.ok(!blend.has('pelvis'),'hip influence pinches the elbow when leaning');
    if(blend.has('chest')&&blend.has('upper_arm'+side))shoulders[side]++;
    if(blend.has('pelvis')&&blend.has('leg'+side))hips[side]++;
    if((blend.has('forearm'+side)||blend.has('forearm_twist'+side))&&blend.has('hand'+side))wrists[side]++;
  }
}
const indices=mesh.geometry.index.array;
for(let i=0;i<indices.length;i+=3){
  const tri=[ids[indices[i]],ids[indices[i+1]],ids[indices[i+2]]];
  for(let j=0;j<3;j++){
    const a=tri[j],b=tri[(j+1)%3];
    assert.notEqual(a,b,'collapsed hand triangle');
    const key=a<b?[a,b].join(','):[b,a].join(',');
    edgeCounts.set(key,(edgeCounts.get(key)??0)+1);
    if(!neighbors.has(a))neighbors.set(a,new Set());
    neighbors.get(a).add(b);
  }
}
for(const count of edgeCounts.values())assert.equal(count,2,'open or non-manifold hand edge');
let components=0;
const seen=new Set();
for(const id of neighbors.keys()){
  if(seen.has(id))continue;
  components++;
  const queue=[id];
  while(queue.length){
    const at=queue.pop();
    if(seen.has(at))continue;
    seen.add(at);
    for(const next of neighbors.get(at))queue.push(next);
  }
}
assert.equal(components,1,'disconnected skin in exported figure');
const mixer=new AnimationMixer(scene);
mixer.clipAction(animations.find(a=>a.name==='idle')).play();
mixer.setTime(0);
scene.updateMatrixWorld(true);
const point=name=>scene.getObjectByName(name).getWorldPosition(new Vector3());
// Use the actual skinned hem, sole and crown in the delivered standing pose.
const bounds=name=>new Box3().setFromObject(scene.getObjectByName(name),true);
const dress=bounds('maid_dress'),shoes=bounds('maid_footwear'),sole=shoes.min.y;
const height=bounds('accessories').max.y-sole;
const exposed=(dress.min.y-sole)/height, width=(dress.max.x-dress.min.x)/height;
assert.ok(exposed>.095 && exposed<.125,'keep the short stocking and shoe silhouette');
assert.ok(width>.50 && width<.57,'the bell skirt should span about half the standing height');
const shoulderSpan=point('upper_armL').x-point('upper_armR').x;
const stance=point('footL').x-point('footR').x;
const shoeSpan=shoes.max.x-shoes.min.x;
assert.ok(shoulderSpan>.35 && shoulderSpan<.37,'shoulders must fit the maid bodice');
assert.ok(stance>.24 && stance<.26 && shoeSpan/shoulderSpan>1.15 && shoeSpan/shoulderSpan<1.25,
  'keep the ankle spacing and shoes in proportion to the shoulders');
const skin=bounds('body');
assert.ok(skin.min.x<dress.min.x && skin.max.x>dress.max.x,
  'both resting hands should reach just past the skirt');
for(const [side,sign] of [['L',1],['R',-1]]){
  assert.ok(shoulders[side]>8 && hips[side]>8,'missing shoulder or hip transition '+side);
  for(const digit of ['thumb','index','middle','ring','pinky'])
    assert.ok(weighted.has(digit+'02'+side),'unbound finger '+digit+side);
  assert.ok(wrists[side]>8,'no blended wrist '+side);
  const elbow=point('forearm'+side),wrist=point('hand'+side),palm=point('middle01'+side);
  const shoulder=point('upper_arm'+side);
  assert.ok(shoulder.y-elbow.y>.10 && elbow.y-wrist.y>.052,
    'arm must hang beside the torso');
  const upper=elbow.clone().sub(shoulder), fore=wrist.clone().sub(elbow);
  assert.ok(upper.length()>.146 && upper.length()<.157 && fore.length()>.162 && fore.length()<.176,
    'arm segments must fit the gathered sleeve');
  assert.ok(point('thumb02'+side).z>point('pinky02'+side).z+.025,
    'relaxed thumb must lead the little finger toward the front');
  const flexion=upper.angleTo(fore)*180/Math.PI;
  assert.ok(flexion>30 && flexion<43,'resting elbow should stay softly extended');
  assert.ok(sign*(wrist.x-shoulder.x)>.215 && sign*(wrist.x-shoulder.x)<.25 && wrist.z>.05 && wrist.z<.09,
    'reach diagonally out with the wrists just ahead of the hips');
  const across=point('pinky01'+side).sub(point('index01'+side));
  const normal=across.cross(palm.clone().sub(wrist)).normalize().multiplyScalar(sign);
  assert.ok(sign*normal.x<-.20 && normal.y<-.68 && normal.z<-.40,
    'relaxed hands must show the backs, palms facing down and inward');
  const bend=wrist.clone().sub(elbow).angleTo(palm.sub(wrist))*180/Math.PI;
  assert.ok(bend<13,'excessive resting wrist bend '+side);
}
// Check the release of the wave as well as its two endpoint poses. An
// antipodal pair of quaternion keys can send the wrist around the long arc.
mixer.stopAllAction();
const wave=animations.find(a=>a.name==='celebrate');
mixer.clipAction(wave).play();
mixer.setTime(.60);
scene.updateMatrixWorld(true);
const span=point('pinky01R').sub(point('index01R'));
const fingers=point('middle01R').sub(point('handR'));
assert.ok(span.cross(fingers).normalize().negate().z>.72,'greeting must show the palm');
for(const clip of animations){
  mixer.stopAllAction();
  mixer.clipAction(clip).play();
  const previous=new Map();
  for(let frame=0;frame<clip.duration*60;frame++){
    mixer.setTime(frame/60);
    scene.updateMatrixWorld(true);
    for(const side of ['L','R']){
      const wrist=point('hand'+side),shoulder=point('upper_arm'+side),elbow=point('forearm'+side);
      if(clip.name==='ask'&&frame===36&&side==='R'){
        const across=point('pinky01R').sub(point('index01R'));
        const palm=across.cross(point('middle01R').sub(wrist)).normalize().negate();
        assert.ok(palm.y>.60&&wrist.z>.16,'turn one palm up when asking');
      }
      if(clip.name==='lift'){
        assert.ok(shoulder.y-elbow.y>.09&&elbow.y-wrist.y>.08,'relax arms during suspension');
        assert.ok(wrist.z>shoulder.z+.04&&Math.abs(wrist.x)>.23,'keep wrists forward of the skirt');
        assert.ok(point('middle01'+side).y<wrist.y,'fingertips should hang below the wrist');
      }
      if(clip.name==='idle'){
        assert.ok(shoulder.y-elbow.y>.095 && elbow.y-wrist.y>.04 && point('middle01'+side).y<wrist.y,
          'keep a downward slope from the shoulder to the fingertips');
      }
      if(['nod','dream'].includes(clip.name)){
        assert.ok(shoulder.y-wrist.y>Math.abs(wrist.x-shoulder.x),'lower resting wrists');
      }
      if(clip.name==='listen')assert.ok(Math.abs(wrist.x)<.20&&wrist.z>.13,'soft hands in front of apron');
      for(const joint of ['upper_arm','forearm','hand']){
        const name=joint+side;
        const q=scene.getObjectByName(name).getWorldQuaternion(new Quaternion());
        if(previous.has(name))assert.ok(q.angleTo(previous.get(name))<.30,'abrupt rotation '+clip.name+' '+name);
        previous.set(name,q);
      }
    }
  }
}
const palette=new Map();
scene.traverse(o=>{if(o.isMesh)palette.set(o.material.name,o);});
const skirt=palette.get('Indigo skirt cloth');
assert.ok(skirt?.material.isMeshStandardMaterial && skirt.material.color.b>2*skirt.material.color.r,
  'the skirt must retain its indigo dye in the exported pack');
for(const key of ['Marine contour','Warm skin contour']){
  assert.equal(palette.get(key)?.material.side,FrontSide,'outline must cull its back faces');
}
for(const key of ['Cel / Whale hair / painted indigo locks','Cel / Indigo whale with blue belly']){
  const part=palette.get(key);
  assert.ok(part?.material.isMeshBasicMaterial&&part.material.vertexColors,'missing portable cel paint '+key);
  const c=part.geometry.attributes.color;
  let min=1,max=0;
  for(let i=0;i<c.count;i++){min=Math.min(min,c.getZ(i));max=Math.max(max,c.getZ(i));}
  assert.ok(max-min>.02,'flattened cel paint '+key);
}
console.log('Whale Girl: closed skin, blended wrists, relaxed idle pose and exported cel paints passed');
