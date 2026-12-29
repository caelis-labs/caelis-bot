import {createHash} from 'node:crypto';
// Compact a Blender export into independently loadable GLBs. Keep node indices
// stable for animation tracks and skin joints, but strip unrelated mesh data.
function split(bytes,slot,id,version){
 const end=20+bytes.readUInt32LE(12);
 const doc=JSON.parse(bytes.toString('utf8',20,end));
 const scene=doc.scenes[doc.scene??0];
 const layers={Caelis_clothing:'clothing',Caelis_accessories:'headwear'};
 const tables=new Map();
 function take(table,index){
  if(index===undefined)return;
  if(!tables.has(table))tables.set(table,new Map());
  const used=tables.get(table);
  if(!doc[table]?.[index])throw Error('Invalid '+table+' reference');
  if(!used.has(index))used.set(index,used.size);
  return used.get(index);
 }
 function values(table){return [...(tables.get(table)?.keys()??[])].map(i=>doc[table][i]);}
 for(const node of doc.nodes){
  if(node.mesh===undefined)continue;
  if((layers[node.name]??'base')!==slot){
   scene.nodes=scene.nodes.filter(i=>doc.nodes[i]!==node);
   delete node.mesh;delete node.skin;delete node.name;
  }else node.mesh=take('meshes',node.mesh);
 }
 if(!values('meshes').length)throw Error('Missing '+slot);
 if(slot!=='base'){
  delete doc.animations;
  for(const mesh of values('meshes')){
   for(const p of mesh.primitives){
    for(const target of p.targets??[])for(const index of Object.values(target)){
     const a=doc.accessors[index];
     if(a.bufferView!==undefined||a.sparse)throw Error('Unexpected garment morph');
    }
    delete p.targets;
   }
   delete mesh.weights;delete mesh.extras;
  }
  scene.extras=slot==='clothing'?{desktopPetSoftOutfit:scene.extras.desktopPetSoftOutfit}:{};
 }else delete scene.extras.desktopPetSoftOutfit;
 doc.extras={caelis:{schema:1,id,version,name:id,license:'LicenseRef-MITNC-1.0',author:'Caelis Bot contributors',type:slot==='base'?'base':'skinned',slot,base:'caelis-v1',anchor:'root'}};
 for(const mesh of values('meshes'))for(const p of mesh.primitives){
  for(const attrs of [p.attributes,...p.targets??[]])for(const key in attrs)attrs[key]=take('accessors',attrs[key]);
  p.indices=take('accessors',p.indices);
  p.material=take('materials',p.material);
 }
 for(const skin of doc.skins)skin.inverseBindMatrices=take('accessors',skin.inverseBindMatrices);
 for(const a of doc.animations??[])for(const s of a.samplers){
  s.input=take('accessors',s.input);s.output=take('accessors',s.output);
 }
 function textures(obj){
  for(const [key,value] of Object.entries(obj)){
   if(key.endsWith('Texture'))value.index=take('textures',value.index);
   else if(value&&typeof value==='object')textures(value);
  }
 }
 for(const m of values('materials'))textures(m);
 for(const t of values('textures')){
  t.source=take('images',t.source);t.sampler=take('samplers',t.sampler);
 }
 for(const a of [...values('images'),...values('accessors')]){
  for(const x of [a,a.sparse?.indices,a.sparse?.values])if(x)x.bufferView=take('bufferViews',x.bufferView);
 }
 const chunks=[];let size=0;
 for(const view of values('bufferViews')){
  const start=end+8+(view.byteOffset??0);
  view.byteOffset=size;
  const padding=(-view.byteLength)&3;
  chunks.push(bytes.subarray(start,start+view.byteLength),Buffer.alloc(padding));
  size+=view.byteLength+padding;
 }
 for(const table of ['meshes','materials','textures','images','samplers','accessors','bufferViews']){
  const items=values(table);
  if(items.length)doc[table]=items;else delete doc[table];
 }
 doc.buffers=[{byteLength:size}];
 const json=Buffer.from(JSON.stringify(doc)),pad=Buffer.alloc((-json.length)&3,32);
 const header=Buffer.from(bytes.subarray(0,20)),bin=Buffer.alloc(8);
 header.writeUInt32LE(28+json.length+pad.length+size,8);
 header.writeUInt32LE(json.length+pad.length,12);
 bin.writeUInt32LE(size);bin.write('BIN',4);
 return Buffer.concat([header,json,pad,bin,...chunks]);
}

export function buildWardrobe(inputs,emit,pack){
 const catalog={schema:1,sets:{}};
 for(const c of pack.characters)for(const v of c.variants){
  const path=v.model,bytes=inputs.get(path);
  if(!bytes)continue;
  const key='builtin:'+c.id+(v.id===pack.defaultVariant?'':'/'+v.id);
  function publish(file,slot,id){
   const data=split(bytes,slot,id,pack.version);
   emit('frontend/public/models/'+file,data);
   const end=20+data.readUInt32LE(12);
   const {extras,nodes,skins,accessors,bufferViews}=JSON.parse(data.toString('utf8',20,end));
   const skin=skins[0],a=accessors[skin.inverseBindMatrices],view=bufferViews[a.bufferView];
   if(view.byteStride||a.type!=='MAT4'||a.count!==skin.joints.length)throw Error('Expected packed bind matrices');
   const start=end+8+(view.byteOffset??0)+(a.byteOffset??0);
   const rig=createHash('sha256');
   for(const i of skin.joints)rig.update(nodes[i].name+'\0');
   const signature=rig.update(data.subarray(start,start+64*a.count)).digest('hex');
   if(catalog.rig&&signature!==catalog.rig)throw Error('Incompatible costume skeleton');
   catalog.rig=signature;
   return {...extras.caelis,model:'/models/'+file};
  }
  if(v.id===pack.defaultVariant){
   catalog.base=publish('caelis-v1.glb','base','caelis.base');
  }
  const set=catalog.sets[key]={...v.wardrobe};
  for(const slot of ['clothing','headwear']){
   set[slot]=publish(v.id+'-'+slot+'.glb',slot,c.id+'.'+v.id+'-'+slot);
  }
 }
 return catalog;
}
