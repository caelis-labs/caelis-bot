// Verify that the delivered face curves survived the Blender action merge.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {AnimationMixer, Box3, LoopOnce, Quaternion, Raycaster, Vector3} from 'three';
import {GLTFLoader} from 'three/addons/loaders/GLTFLoader.js';

const data=readFileSync(process.argv[2]);
const model=await new GLTFLoader().parseAsync(data.buffer.slice(data.byteOffset,data.byteOffset+data.byteLength),'');
const mixer=new AnimationMixer(model.scene);
const faces=[];
model.scene.traverse(node=>{
  if(node.morphTargetDictionary?.Joy!==undefined) faces.push(node);
});
assert.ok(faces.length>=2,'missing animated eye or ink mesh');
for(const [name,key,seconds] of [
  ['idle','Blink',80/30], ['working','Focus',2], ['celebrate','Joy',20/30],
  ['attention','Alert',13/30], ['nod','Blink',12/30],
]){
  const clip=model.animations.find(clip=>clip.name===name);
  assert.ok(clip,name);
  assert.ok(clip.tracks.some(track=>track.name.endsWith('.quaternion')),name+' bone rotation');
  const action=mixer.clipAction(clip).setLoop(LoopOnce,1);
  action.clampWhenFinished=true;
  action.play();
  const weights=time=>{
    mixer.setTime(time);
    return faces.map(mesh=>mesh.morphTargetInfluences[mesh.morphTargetDictionary[key]]);
  };
  const joint=id=>model.scene.getObjectByName(id);
  const point=id=>joint(id).getWorldPosition(new Vector3());
  const start=weights(0);
  const rest=joint('head').getWorldQuaternion(new Quaternion());
  // Test local rotation so a parent turning cannot move a rigid lock past this check.
  for (const id of ['hairL','hairR','hairback','tailbase','tailflukes','tailfan']) {
    const q=joint(id).quaternion;
    const first=q.clone();
    let sweep=0;
    for (let i=1;i<30;i++) {
      mixer.setTime(clip.duration*i/30);
      sweep=Math.max(sweep,q.angleTo(first));
    }
    if(name==='idle'){
      assert.ok(sweep<.005,'idle hair and tail should rest: '+id);
    }else{
      assert.ok(sweep>.03,name+' missing follow-through on '+id);
    }
    mixer.setTime(0);
  }
  const peak=weights(seconds);
  if (name==='nod') {
    const rotation=joint('head').getWorldQuaternion(new Quaternion()).multiply(rest.invert());
    assert.ok(new Vector3(0,0,1).applyQuaternion(rotation).y<-.26,'bow the head with both eyes closed');
  }
  if (name==='working') {
    for (const [time,side] of [[20/30,1],[38/30,-1]]) {
      mixer.setTime(time);
      const left=point('handL'),right=point('handR');
      assert.ok((left.y-right.y)*side>.020,'alternate the keystrokes');
      for (const hand of [left,right]) {
        assert.ok(hand.z>.17 && hand.y<point('head').y-.15,'keep typing hands forward and clear of the mouth');
      }
    }
  }
  if (name==='attention') {
    for(const side of ['L','R']){
      const wrist=point('hand'+side);
      assert.ok(Math.abs(wrist.x)<Math.abs(point('forearm'+side).x) && wrist.y<.79,
        'draw the hands inward at the waist');
    }
  }
  if (name==='celebrate') {
    assert.ok(point('handR').y>point('head').y && point('footL').y>point('footR').y+.06,
      'lift the opposite foot during the wave');
    // A correct peak can still be a single-frame pop over baked leg keys.
    const joints=['footL','kneeL','head'];
    let previous;
    for(let frame=0;frame<=Math.round(clip.duration*30);frame++){
      mixer.setTime(frame/30);
      const pose=joints.map(point);
      if(previous)for(const [index,p] of pose.entries()){
        assert.ok(p.distanceTo(previous[index])<.035,'celebration jump on '+joints[index]+' at frame '+(frame+1));
      }
      previous=pose;
    }
  }
  const end=weights(clip.duration);
  for(let i=0;i<faces.length;i++){
    assert.ok(peak[i] > .97,name+' expression peak');
    assert.ok(Math.abs(start[i]-end[i])<.005,name+' endpoints');
    assert.ok(peak[i]-start[i]>.08,name+' curve was flattened');
  }
  action.stop();
}
// Sporadic clips return to the same posture as idle, even when played once.
// Check the actual exported hands, head and tail as well as the face.
const points=['chest','head','handL','handR','tailfan'].map(id=>model.scene.getObjectByName(id));
let rest;
const swings={};
for(const name of ['idle','working','ask','peek','sway']){
  const clip=model.animations.find(a=>a.name===name);
  if(name==='working')assert.ok(Math.abs(clip.duration-4)<.01,'one four-second typing gesture');
  const action=mixer.clipAction(clip).reset().setLoop(LoopOnce,1).play();
  action.clampWhenFinished=true;
  let rise=0,travel=0,previousChest;
  const frames=Math.round(clip.duration*30);
  for(let frame=0;frame<=frames;frame++){
    mixer.setTime(clip.duration*frame/frames);
    const pose=points.map(j=>({p:j.getWorldPosition(new Vector3()),q:j.getWorldQuaternion(new Quaternion()).normalize()}));
    rest??=pose;
    for(const [i,{p,q}] of pose.entries()){
      const delta=p.distanceTo(rest[i].p);
      if(frame===0||frame===frames){
        assert.ok(delta<.002&&q.angleTo(rest[i].q)<.01,name+' changed its resting '+points[i].name);
      }
      if(points[i].name.startsWith('hand'))travel=Math.max(travel,delta);
      if(name==='idle'){
        if(points[i].name==='chest'){
          if(previousChest)assert.ok(p.distanceTo(previousChest)<.00025,'abrupt breathing step');
          previousChest=p;
          rise=Math.max(rise,p.y-rest[i].p.y);
        }
        assert.ok(delta<.006&&q.angleTo(rest[i].q)<.009,'too much idle motion on '+points[i].name);
      }
    }
  }
  if(name==='idle')assert.ok(rise>.002,'idle should still breathe');
  swings[name]=travel;
  action.stop();
}
assert.ok(swings.peek>.025&&swings.peek<swings.sway*.7,'a small peek and a broader sway');
console.log('Whale Girl: paired performances, resting posture, breathing and occasional gestures passed');
// Both soles must stay off the floor throughout the held loop.
const lift=model.animations.find(clip=>clip.name==='lift');
const dress=model.scene.getObjectByName('maid_dress'),bounds=new Box3();
const shoes=[];
model.scene.getObjectByName('maid_footwear').traverse(node=>{
  if(node.isSkinnedMesh)shoes.push(node);
});
const position=new Vector3(),swing=[];
const action=mixer.clipAction(lift).play();
for(let i=0;i<24;i++){
  mixer.setTime(lift.duration*i/24);
  model.scene.updateMatrixWorld(true);
  const soles=[Infinity,Infinity];
  for(const shoe of shoes)for(let j=0;j<shoe.geometry.attributes.position.count;j++){
    shoe.getVertexPosition(j,position).applyMatrix4(shoe.matrixWorld);
    const side=position.x>0?0:1;
    soles[side]=Math.min(soles[side],position.y);
  }
  // The hem rises with the root. Check clearance against the actual
  // deformed skirt, independent of how high the pet has been picked up.
  const hem=bounds.setFromObject(dress,true).min.y;
  assert.ok(soles.every(y=>y>.025&&hem-y>.13),'keep shoes off the floor and clear of the raised hem');
  const left=model.scene.getObjectByName('footL').getWorldPosition(new Vector3());
  const right=model.scene.getObjectByName('footR').getWorldPosition(new Vector3());
  swing.push(left.z-right.z);
}
action.stop();
assert.ok(Math.min(...swing)<-.04&&Math.max(...swing)>.04,'swing both legs through the vertical');
for(const name of ['peek','sway','ask','listen','dream','greet','lift']){
  const clip=model.animations.find(clip=>clip.name===name);
  assert.ok(clip?.tracks.some(track=>track.name.endsWith('.morphTargetInfluences')),name+' missing face');
  for(const joint of ['head','hairback','tailfan',...(name==='lift'?['skirtL','skirtR']:[])]){
    const track=clip.tracks.find(track=>track.name===joint+'.quaternion');
    assert.ok(track?.times.length>2,name+' missing movement on '+joint);
  }
}
console.log('Seven additional paired performances and suspended foot motion passed');

if (process.argv.includes('--jaw')) {
  const materialPart = name => faces.find(mesh => mesh.material.name === name);
  const lip = materialPart('Warm lip tint');
  const tooth = materialPart('Ivory milk tooth');
  const interior = materialPart('Smile interior');
  for (const part of [lip, tooth, interior]) assert.ok(part?.morphTargetDictionary.MouthClose !== undefined);
  const bounds = mesh => {
    const p = new Vector3(), lo = new Vector3(Infinity,Infinity,Infinity), hi = lo.clone().negate();
    for (let i=0; i<mesh.geometry.attributes.position.count; i++) {
      mesh.getVertexPosition(i,p);
      lo.min(p); hi.max(p);
    }
    return {lo,hi,height:hi.y-lo.y};
  };
  for (const clip of model.animations) {
    const action = mixer.clipAction(clip).reset().setLoop(LoopOnce,1).play();
    action.clampWhenFinished = true;
    const values=[];
    for (let frame=0; frame<=60; frame++) {
      mixer.setTime(clip.duration*frame/60);
      values.push(lip.morphTargetInfluences[lip.morphTargetDictionary.MouthClose]);
    }
    if(clip.name==='idle')assert.ok(Math.min(...values)>.99,'quiet idle should not mouth words');
    else assert.ok(Math.max(...values)-Math.min(...values)>.10,'mouth does not articulate in '+clip.name);
    action.stop();
  }
  mixer.clipAction(model.animations.find(a=>a.name==='idle')).reset().play();
  mixer.setTime(0);
  model.scene.updateMatrixWorld(true);
  const socket=model.scene.getObjectByName('head').getWorldPosition(new Vector3()).y;
  assert.ok(socket>1.02 && socket<1.04,'head socket must align with the standing figure');
  for (const x of [-.025,0,.025]) {
    for (const y of [socket-.015,socket-.010,socket-.004]) {
      const ray=new Raycaster(new Vector3(x,y,1),new Vector3(0,0,-1));
      assert.equal(ray.intersectObject(model.scene,true)[0]?.object.material.name,'Caelis / soft hand skin',
        'a visible band of neck must separate the collar and jaw');
    }
  }
  // Check both tails below the knot, where the blouse curves forward.
  for (const x of [-.021,.021]) {
    const ray=new Raycaster(new Vector3(x,socket-.114,1),new Vector3(0,0,-1));
    assert.equal(ray.intersectObject(model.scene,true)[0]?.object.material.name,'Maid / indigo neck ribbon',
      'collar ribbon must stay outside the blouse');
  }
  const closed=bounds(lip);
  assert.ok(lip.morphTargetInfluences[lip.morphTargetDictionary.MouthClose]>.99);
  for (const mesh of [lip,tooth,interior]) mesh.morphTargetInfluences[mesh.morphTargetDictionary.MouthClose]=0;
  const open=bounds(lip),fang=bounds(tooth);
  assert.ok(open.height>closed.height*5,'mouth aperture stays open in rest');
  assert.ok(fang.height<open.height*.22 && fang.hi.x<0 && fang.lo.y>open.lo.y+open.height*.60,
            'canine should be small and seated in the upper rim');
  for (const mesh of [lip,tooth,interior]) mesh.morphTargetInfluences[mesh.morphTargetDictionary.MouthClose]=.55;
  const parted=bounds(interior);
  const ray=new Raycaster(new Vector3(0,(parted.lo.y+parted.hi.y)/2,1),new Vector3(0,0,-1));
  assert.equal(ray.intersectObject(model.scene,true)[0]?.object.material.name,'Smile interior',
    'the tongue must stay visible while the lips are parted');
  console.log('Five jaw curves, closed rest, parted tongue, upper canine and visible neckline passed');
}
