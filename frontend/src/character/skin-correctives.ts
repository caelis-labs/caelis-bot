import {BufferAttribute,MathUtils,Mesh,SkinnedMesh,Vector3,type Object3D} from 'three';

// The fitted Caelis rig has relative, position-only targets driven by name.
// Build its extra offsets once before the first draw. Keep the authored
// expression indices intact, including when another pose layer binds again.
function offsetTarget(mesh:Mesh,name:string,fill:(delta:BufferAttribute)=>void){
 const {geometry,morphTargetDictionary:keys,morphTargetInfluences:weights}=mesh;
 const targets=geometry.morphAttributes;
 if(!keys||!weights||!geometry.morphTargetsRelative||targets.normal||targets.color)return;
 if(keys[name]===undefined){
  const delta=new BufferAttribute(new Float32Array(geometry.attributes.position.count*3),3);
  fill(delta);
  delta.name=name;
  keys[name]=weights.length;
  (targets.position??=[]).push(delta);
  weights.push(0);
 }
 const index=keys[name];
 return (amount:number)=>{weights[index]=amount;};
}

export function wristVolume(root:Object3D,side:string){
 const skin=root.getObjectByName('Caelis_body')?.children.find(o=>
  o instanceof SkinnedMesh&&!Array.isArray(o.material)&&o.material.name==='Caelis / soft hand skin');
 if(!(skin instanceof SkinnedMesh))return;
 const {bones,boneInverses}=skin.skeleton;
 const joint=(name:string)=>bones.findIndex(b=>b.name===name+side);
 const forearm=joint('forearm'),twist=joint('forearm_twist'),hand=joint('hand');
 if(forearm<0||twist<0||hand<0)return;
 return offsetTarget(skin,'wristVolume'+side,delta=>{
  const {position,skinIndex,skinWeight}=skin.geometry.attributes;
  const origin=(i:number)=>new Vector3().setFromMatrixPosition(boneInverses[i].clone().invert());
  const wrist=origin(hand),axis=wrist.clone().sub(origin(forearm)).normalize(),radius=new Vector3();
  for(let i=0;i<position.count;i++){
   let turn=0,adjacent=0;
   for(let j=0;j<4;j++){
    const bone=skinIndex.getComponent(i,j);
    if(bone===twist)turn+=skinWeight.getComponent(i,j);
    if(bone===forearm||bone===hand)adjacent+=skinWeight.getComponent(i,j);
   }
   if(!turn||!adjacent)continue;
   // Linear skinning shortens a radius by approximately w(1-w)(1-cos θ).
   // Only the two blends either side of the twist joint need compensation.
   radius.fromBufferAttribute(position,i).sub(wrist);
   radius.addScaledVector(axis,-radius.dot(axis)).multiplyScalar(turn*adjacent);
   delta.setXYZ(i,radius.x,radius.y,radius.z);
  }
 });
}

// The amber gradient includes the pupil. Its painted stars and glints
// are a separate layer just above it. Move both on the same curved shell,
// preserving the curved contact with the lower lid and the upper crop.
export function irisGaze(root:Object3D){
 if(root.userData.desktopPetViewMorphs?.version!==1)return;
 const face=root.getObjectByName('Caelis_face');
 const layers=['Soft ivory sclera','Amber iris gradient','Cream star reflections'].map(name=>
  face?.children.find(m=>m instanceof Mesh&&!Array.isArray(m.material)&&m.material.name===name));
 if(!layers.every((m):m is Mesh=>m instanceof Mesh&&m.morphTargetDictionary?.eyeFocused!==undefined))return;
 // Keep the upper edge under the lash. The focused shape used to recess
 // it by up to 34 mm, letting individual triangles dip behind the cheek.
 for(const mesh of layers){
  const focus=mesh.geometry.morphAttributes.position?.[mesh.morphTargetDictionary!.eyeFocused];
  if(focus)for(let i=0;i<focus.count;i++)focus.setZ(i,Math.max(-.0035,focus.getZ(i)));
 }
 const eyes=layers.slice(1).map(mesh=>{
  const p=mesh.geometry.attributes.position;
  // In bind space the cropped iris spans y=1.2495..1.4325. Project
  // the offset onto the tangent of the face centred at (0,1.44,-.05).
  const axis=(name:string,dx:number,dy:number)=>offsetTarget(mesh,name,delta=>{
   for(let i=0;i<p.count;i++){
    const x=p.getX(i),y=p.getY(i),z=p.getZ(i);
    const height=MathUtils.clamp((y-1.341)/.0915,-1,1);
    const fade=1-(dx?Math.min(height,0):height)**2;
    const dz=((1.44-y)*dy-x*dx)/(z+.05);
    delta.setXYZ(i,fade*dx,fade*dy,fade*dz);
   }
  });
  return {x:axis('gazeX',.019,0),y:axis('gazeY',0,.012)};
 });
 if(eyes.some(eye=>!eye.x||!eye.y))return;
 return (x:number,y:number)=>{for(const eye of eyes){eye.x!(x);eye.y!(y);}};
}
