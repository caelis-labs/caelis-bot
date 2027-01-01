import {createHash} from 'node:crypto';
// Compact a Blender export into independently loadable GLBs. Keep node indices
// stable for animation tracks and skin joints, but strip unrelated mesh data.
const ne10Layers={Ne10_clothing:'clothing',Ne10_headwear:'headwear',Ne10_accessories:'accessories'};
const caelisLayers={Caelis_clothing:'clothing',Caelis_accessories:'headwear'};

function ne10Parts(bytes){
 const doc=JSON.parse(bytes.toString('utf8',20,20+bytes.readUInt32LE(12)));
 const required=['Ne10_hair','EarPair','Ne10_body','Attitude','Gaze','Lids.L','Lids.R','Ne10_clothing','Ne10_headwear'];
 const meshes=doc.nodes.filter(n=>n.mesh!==undefined);
 const names=new Set(meshes.map(n=>n.name));
 const accessories=names.has('Ne10_accessories');
 if(meshes.length!==required.length+Number(accessories)||meshes.some(n=>n.skin!==0)||
    required.some(name=>!names.has(name))||doc.skins.length!==1||doc.skins[0].joints.length!==95)
  throw Error('Incomplete or unexpected Ne10 layers');
 return accessories?['clothing','headwear','accessories']:['clothing','headwear'];
}

function split(bytes,part,id,version,base,layers){
 // An accessory pack travels with clothing, without adding a third selection slot.
 const slot=part==='accessories'?'clothing':part;
 const end=20+bytes.readUInt32LE(12);
 const doc=JSON.parse(bytes.toString('utf8',20,end));
 const scene=doc.scenes[doc.scene??0];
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
  if((layers[node.name]??'base')!==part){
   scene.nodes=scene.nodes.filter(i=>doc.nodes[i]!==node);
   delete node.mesh;delete node.skin;delete node.name;
  }else node.mesh=take('meshes',node.mesh);
 }
 if(!values('meshes').length)throw Error('Missing '+part);
 // The Ne10 exporter appends garment nodes after all animated nodes.
 // Trim empty suffixes so omitting an accessory leaves the same stock GLB.
 if(base==='ne10-v1'){
  while(!Object.keys(doc.nodes.at(-1)).length)doc.nodes.pop();
 }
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
  if(scene.extras)scene.extras=slot==='clothing'?{desktopPetSoftOutfit:scene.extras.desktopPetSoftOutfit}:{};
 }else if(scene.extras)delete scene.extras.desktopPetSoftOutfit;
 doc.extras={caelis:{schema:1,id,version,name:id,license:'LicenseRef-MITNC-1.0',author:'Caelis Bot contributors',type:slot==='base'?'base':'skinned',slot,base,anchor:'root'}};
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
 let ne10Stock,star;
 for(const c of pack.characters)for(const v of c.variants){
  const path=v.model,bytes=inputs.get(path);
  if(!bytes)continue;
  const primary=c.id===pack.defaultCharacter;
  if(!primary&&c.id!=='ne10')throw Error('Unregistered wardrobe actor');
  const slots=primary?['clothing','headwear']:ne10Parts(bytes);
  const key='builtin:'+c.id+(primary&&v.id===pack.defaultVariant?'':'/'+v.id);
  const base=primary?'caelis-v1':'ne10-v1';
  const layers=primary?caelisLayers:ne10Layers;
  // Keep schema 1's default rig and community import boundary intact.
  const actor=primary?catalog:((catalog.actors??={})[base]??={});
  function publish(file,slot,id){
   // Compare with the published clip's ID so only byte-identical headwear
   // shares a file. A new design still gets the variant's own binding.
   const clip=!primary&&slot==='headwear';
   if(clip&&star&&split(bytes,slot,star.item.id,pack.version,base,layers).equals(star.data))return star.item;
   const data=split(bytes,slot,id,pack.version,base,layers);
   if(slot==='base'&&!primary){
    if(ne10Stock){
     if(!ne10Stock.equals(data))throw Error('Inconsistent shared actor');
     return actor.base;
    }
    ne10Stock=data;
   }
   emit('frontend/public/models/'+file,data);
   const end=20+data.readUInt32LE(12);
   const {extras,nodes,skins,accessors,bufferViews}=JSON.parse(data.toString('utf8',20,end));
   const skin=skins[0],a=accessors[skin.inverseBindMatrices],view=bufferViews[a.bufferView];
   if(view.byteStride||a.type!=='MAT4'||a.count!==skin.joints.length)throw Error('Expected packed bind matrices');
   const start=end+8+(view.byteOffset??0)+(a.byteOffset??0);
   const rig=createHash('sha256');
   for(const i of skin.joints)rig.update(nodes[i].name+'\0');
   const signature=rig.update(data.subarray(start,start+64*a.count)).digest('hex');
   if(actor.rig&&signature!==actor.rig)throw Error('Incompatible costume skeleton');
   actor.rig=signature;
   const item={...extras.caelis,model:'/models/'+file};
   if(clip&&!star)star={item,data};
   return item;
  }
  if(!primary||v.id===pack.defaultVariant)actor.base=publish(base+'.glb','base',c.id+'.base');
  const set=catalog.sets[key]={...v.wardrobe};
  const stem=primary?v.id:c.id+'-'+v.id;
  for(const slot of slots){
   set[slot]=publish(stem+'-'+slot+'.glb',slot,c.id+'.'+v.id+'-'+slot);
  }
 }
 return catalog;
}
