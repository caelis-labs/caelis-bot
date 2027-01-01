import { SkinnedMesh, Box3, Group, Mesh, Texture, TextureLoader, Vector3, type Material, type Object3D } from 'three';
import { GLTFLoader, type GLTF } from 'three/addons/loaders/GLTFLoader.js';
import { actorSkeleton, checkBindPose } from './costume';
import { CharacterAnimation } from './animation';
import type {CharacterSource, Presentation} from './assets';
import { pruneEmptyViewTargets } from './view-correctives';

export async function loadCharacterModel(url:string,signal?:AbortSignal,mode:'rig'|'actor'|'portrait'|'costume'='actor'){
 const loader=new GLTFLoader();
 if(mode!=='actor')loader.register(parser=>({
  name:'caelis-rig',
  beforeRoot(){
   const {nodes,scenes,meshes,accessors}=parser.json;
   if(mode==='costume'){
    // Caelis needs a hair mesh for binding. A Ne10 spare is already
    // just clothing and joints, with no second actor in the transfer.
    for(const scene of scenes){
     scene.nodes=scene.nodes.filter((i:number)=>!['Caelis_body','Caelis_face'].includes(nodes[i].name));
    }
   }
   if(mode!=='rig')parser.json.animations=[];
   // Skip exporter padding before Three allocates dense zero arrays.
   // Preserve sparse deltas and any weight tracks on the full actor.
   if(parser.json.animations?.some((clip:{channels:{target:{path:string}}[]})=>
    clip.channels.some(channel=>channel.target.path==='weights')))return Promise.resolve();
   type Primitive={targets?:Record<string,number>[]};
   const empty=(index:number)=>accessors[index].bufferView===undefined&&!accessors[index].sparse;
   for(const mesh of meshes){
    if(!mesh.primitives.every((p:Primitive)=>p.targets?.every(target=>Object.values(target).every(empty))))continue;
    for(const primitive of mesh.primitives)delete primitive.targets;
    delete mesh.weights;
   }
   return Promise.resolve();
  },
 }));
 // The web surface permits local blob images under img-src. Three's
 // ImageBitmapLoader fetches the blob again under connect-src instead.
 // Keep the same network policy and decode packed PNGs as images.
 if(typeof document!=='undefined')loader.register(parser=>({
  name:'caelis-packed-images',
  loadTexture(index){
   const source=parser.json.textures[index].source;
   const image=parser.json.images?.[source];
   if(image?.bufferView===undefined||image.mimeType!=='image/png')return null;
   return parser.loadTextureImage(index,source,new TextureLoader(parser.options.manager));
  },
 }));
 // Workers cannot use DOM images. Decode embedded bytes without fetching
 // blob URLs under the Web surface's same-origin connect policy.
 else if(typeof createImageBitmap!=='undefined')loader.register(parser=>({
  name:'caelis-worker-images',
  beforeRoot(){
   const original=parser.loadImageSource.bind(parser);
   parser.loadImageSource=async(index,decoder)=>{
    const image=parser.json.images[index];
    if(image.bufferView===undefined)return original(index,decoder);
    const bytes=await parser.getDependency('bufferView',image.bufferView);
    const texture=new Texture(await createImageBitmap(new Blob([bytes],{type:image.mimeType}),{colorSpaceConversion:'none'}));
    texture.needsUpdate=true;return texture;
   };
   return Promise.resolve();
  },
 }));
 if(!signal)return loader.loadAsync(url);
 // Each Web preview owns its fetch. FileLoader pools in-flight requests by
 // URL, so a remount could otherwise inherit a cancelled or stalled read.
 const response=await fetch(url,{signal});
 if(!response.ok)throw new Error('Model unavailable');
 const bytes=await response.arrayBuffer();
 signal.throwIfAborted();
 // Imported packs contain only self-contained GLBs.
 return loader.parseAsync(bytes,'');
}

export function releaseModel(root:Object3D) {
 const materials=new Set<Material>(),textures=new Set<Texture>();
 root.traverse(node=>{
  if(!(node instanceof Mesh))return;
  node.geometry.dispose();
  for(const material of Array.isArray(node.material)?node.material:[node.material])materials.add(material);
  if('skeleton' in node)(node.skeleton as {dispose():void}).dispose();
 });
 for(const material of materials){
  for(const value of Object.values(material))if(value instanceof Texture)textures.add(value);
  material.dispose();
 }
 const images=new Set(Array.from(textures,texture=>texture.image));
 textures.forEach(texture=>texture.dispose());
 for(const image of images)if(typeof ImageBitmap!=='undefined'&&image instanceof ImageBitmap)image.close();
}

export type LoadedCharacter={
 base?:string;root:Object3D;player:CharacterAnimation;presentation:Presentation;referenceLighting:boolean;dispose():void;
};

export function prepareCharacter(gltf:GLTF,source:CharacterSource):LoadedCharacter {
 const {presentation}=source;
 const rig=presentation.rig==='desktop-pet-v1';
 const scene=gltf.scene;
 const referenceLighting=!rig||scene.userData.desktopPetProfile==='reference-v1';
 let root:Object3D=scene;
 if(!rig){
  // Keep imported metadata outside procedural posing. Turn the centered,
  // floor-aligned parent while the mixer addresses the unmodified source rig.
  const bounds=new Box3().setFromObject(scene),size=bounds.getSize(new Vector3()),center=bounds.getCenter(new Vector3());
  if(!Number.isFinite(size.length())||size.y<.001||size.x<.001)throw new Error('Invalid character bounds');
  const pivot=new Group(),offset=new Group();
  offset.position.set(-center.x,-bounds.min.y,-center.z);
  pivot.scale.setScalar(Math.min(2.2/size.y,1.65/size.x));
  pivot.add(offset);offset.add(scene);root=pivot;
 }
 if(rig||source.base){
  // GLTFLoader can resolve a GLB with a missing color map after a decode
  // failure. Keep the previous outfit instead of showing an unprinted skirt.
  checkTextures(gltf);
  if(rig)pruneEmptyViewTargets(scene);
 }
 const player=new CharacterAnimation(scene,gltf.animations,presentation,{strict:source.bundled,quietIdle:rig});
 return {root,player,presentation,referenceLighting,base:source.bundled?source.base:undefined,dispose(){player.dispose();releaseModel(root);}};
}

function checkTextures(gltf:GLTF){
 for(const [material,source] of gltf.parser.associations){
  if(source.materials===undefined||!gltf.parser.json.materials[source.materials].pbrMetallicRoughness?.baseColorTexture)continue;
  if(!('map' in material)||!material.map)throw new Error('Missing character fabric');
 }
}

// The shared actor owns the only live skeleton. Donor scenes are temporary.
async function attachPart(root:Object3D,url:string,name:string,rigid:boolean,signal?:AbortSignal,parent=root){
 const donor=await loadCharacterModel(url,signal);
 try{
  signal?.throwIfAborted();
  checkTextures(donor);
  const skeleton=actorSkeleton(root);
  const external=url.startsWith('/content/');
  if(external)donor.scene.traverse(n=>{if(rigid||n.type!=='Bone')n.name='';n.userData={};});
  const layer=new Group();layer.name=name;
  if(rigid){
   const bounds=new Box3().setFromObject(donor.scene,true);
   const extent=bounds.getSize(new Vector3()).length();
   if(!Number.isFinite(extent)||extent<.001||extent>2||bounds.getCenter(new Vector3()).length()>1)throw Error('Invalid headwear bounds');
   const bone=skeleton.getBoneByName('head');
   if(!bone)throw Error('Missing anchor');
   layer.add(donor.scene);bone.add(layer);
   return layer;
  }
  const meshes:SkinnedMesh[]=[];
  donor.scene.traverse(n=>{if(n instanceof SkinnedMesh)meshes.push(n);});
  const spare=meshes[0]?.skeleton;
  if(!spare||meshes.some(m=>m.skeleton!==spare||m.morphTargetInfluences?.length))throw Error('Invalid attachment rig');
  checkBindPose(skeleton,spare);
  donor.scene.updateMatrixWorld(true);
  for(const mesh of meshes){
   layer.attach(mesh);mesh.bind(skeleton,mesh.bindMatrix);
  }
  if(name==='Caelis_clothing'&&!external)root.userData.desktopPetSoftOutfit=donor.scene.userData.desktopPetSoftOutfit;
  parent.add(layer);
  spare.dispose();
  return layer;
 }finally{if(!donor.scene.parent)releaseModel(donor.scene);}
}

export async function loadCharacter(source:CharacterSource,signal?:AbortSignal,mode:'actor'|'portrait'|'costume'='actor'):Promise<LoadedCharacter> {
 const rig=source.bundled&&source.presentation.rig==='desktop-pet-v1';
 const garment=mode==='costume'&&source.bundled&&source.base==='ne10-v1'?source.clothingURL:undefined;
 const gltf=await loadCharacterModel(garment??source.baseURL??source.url,signal,rig&&mode==='actor'?'rig':mode);
 try{
  signal?.throwIfAborted();
  if(source.bundled&&source.baseURL&&source.clothingURL&&source.headURL){
   const clothing=garment?gltf.scene.getObjectByName('Ne10_clothing')
    :await attachPart(gltf.scene,source.clothingURL,'Caelis_clothing',false,signal);
   if(!clothing||clothing.parent!==gltf.scene)throw Error('Missing clothing');
   clothing.name='Caelis_clothing';
   if(source.accessoriesURL)await attachPart(gltf.scene,source.accessoriesURL,'Accessories',false,signal,clothing);
   await attachPart(gltf.scene,source.headURL,'Caelis_accessories',!!source.rigid,signal);
  }
  signal?.throwIfAborted();
  return prepareCharacter(gltf,mode!=='actor'?{...source,presentation:{rig:source.presentation.rig,idle:[]}}:source);
 }catch(error){releaseModel(gltf.scene);throw error;}
}
