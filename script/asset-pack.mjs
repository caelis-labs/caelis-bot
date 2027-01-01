// Public handoff contract. This module never reads a private repository.
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync,lstatSync,readdirSync,mkdirSync,copyFileSync,existsSync,unlinkSync} from 'node:fs';
import {resolve,dirname,join,relative,sep} from 'node:path';
import {pathToFileURL} from 'node:url';
import {createHash} from 'node:crypto';
import {validateAvatarSVG} from './avatar-svg.mjs';

export const manifestPath='resources/character-pack.json';
export const runtimeExtras=new Set(['desktopPetMouthRest','desktopPetWristRest','desktopPetHands','desktopPetProfile','desktopPetLocomotion','desktopPetViewMorphs','desktopPetHandLocal','desktopPetHandGestures','desktopPetFingerRig','desktopPetArmPole','desktopPetArmMotion','desktopPetGestures','desktopPetForearmTwist','desktopPetRelaxedArms','desktopPetSoftOutfit','caelisLayer','targetNames']);
const fixedPaths=new Set(['frontend/public/models/caelis-SOURCES.md','frontend/public/icons/caelis-avatar.png','internal/desktop/assets/app-icon.png','internal/desktop/assets/status-icon.png','resources/macos/CaelisBot.icns']);
const animatedAvatar='frontend/assets/caelis-avatar-v1.svg';
const portraitPath=p=>/^frontend\/public\/portraits\/[a-z0-9]+(?:-[a-z0-9]+)*\/[a-z0-9]+(?:-[a-z0-9]+)*\.(?:webp|png)$/.test(p);
const noticePath=p=>/^frontend\/public\/models\/[a-z0-9]+(?:-[a-z0-9]+)*-SOURCES\.md$/.test(p);
const modelPath=p=>/^frontend\/public\/models\/[a-z0-9]+(?:-[a-z0-9]+)*\.glb$/.test(p);
const id=s=>typeof s==='string'&&/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(s);
export const sha256=bytes=>createHash('sha256').update(bytes).digest('hex');
function file(root,path){
 assert.ok(!path.startsWith('/')&&!path.split('/').some(p=>p==='..'||p==='.'||!p),'unsafe asset path');
 let current=resolve(root);
 assert.ok(!lstatSync(current).isSymbolicLink(),'symlink root');
 for(const part of path.split('/')){current=join(current,part);assert.ok(!lstatSync(current).isSymbolicLink(),`symlink: ${path}`);}
 assert.ok(lstatSync(current).isFile(),`not a file: ${path}`);
 return current;
}
function exactKeys(object,keys){assert.deepEqual(Object.keys(object).sort(),keys.sort(),'unsupported manifest fields');}
function validatePresentation(p,basic,version){
 const motion=version>=6;
 const activities=['working','waiting','dreaming'],feedback=['touch','waiting','attention','nod','celebrate',...(motion&&basic?['greet']:[])];
 exactKeys(p,['idle',...['activities','feedback','rig','turn','pointer',...(motion?['run','lift']:[]),...(version>=7&&basic?['intervals']:[])].filter(key=>key in p)]);
 assert.ok(Array.isArray(p.idle)&&p.idle.length>=1&&p.idle.length<=32&&new Set(p.idle).size===p.idle.length);
 assert.ok(!('rig' in p)||(!basic&&p.rig==='desktop-pet-v1'),'invalid desktop rig');
 assert.ok(!('turn' in p)||(!p.rig&&Number.isFinite(p.turn)&&p.turn>0&&p.turn<=1),'invalid character turn');
 if('lift' in p)assert.ok(basic&&!('run' in p)&&id(p.lift)&&!baseClips(p).includes(p.lift),'lift requires a dedicated basic character clip and excludes run');
 if('run' in p){
  exactKeys(p.run,['yaw','strideHz',...(basic?['clip']:[])]);
  const {clip,yaw,strideHz}=p.run;
  assert.ok(basic?id(clip)&&!baseClips(p).includes(clip):p.rig,'run requires a separate stride or a desktop adapter');
  assert.ok(Number.isFinite(yaw)&&yaw>0&&yaw<=Math.PI/2,'invalid run turn');
  assert.ok(Array.isArray(strideHz)&&strideHz.length===2&&strideHz.every(n=>Number.isFinite(n)&&n>=.5&&n<=4)&&strideHz[0]<=strideHz[1],'invalid stride range');
 }
 if('pointer' in p){
  assert.ok(basic&&p.turn&&p.pointer,'pointer pose requires a basic character with turn');
  const optional=['eyes','tail','hair','origin','inertia'];
  exactKeys(p.pointer,['head','chest',...optional.filter(k=>motion?k in p.pointer:k!=='origin'&&k!=='inertia')]);
  const {head,chest,eyes,tail,hair,origin,inertia}=p.pointer;
  if('tail' in p.pointer)assert.ok(Array.isArray(tail)&&tail.length===3);
  if('hair' in p.pointer)assert.ok(Array.isArray(hair)&&hair.length<=8);
  if('origin' in p.pointer)assert.ok(Array.isArray(origin)&&origin.length===2&&origin.every(n=>Number.isFinite(n)&&n>=0&&n<=1));
  if('inertia' in p.pointer)assert.ok(Number.isFinite(inertia)&&inertia>=0&&inertia<=1);
  const names=[head,chest,...('eyes' in p.pointer?[eyes]:[]),...tail??[],...hair??[]];
  assert.ok(names.every(name=>typeof name==='string'&&/^[a-zA-Z0-9_.-]{1,64}$/.test(name))&&new Set(names.map(name=>name.replaceAll('.',''))).size===names.length,'invalid pointer pose nodes');
 }
 for(const [field,keys]of [['activities',activities],['feedback',feedback]])if(field in p){
  const map=p[field];
  assert.ok(map&&typeof map==='object'&&!Array.isArray(map)&&Object.keys(map).every(key=>keys.includes(key)),'unsupported presentation event');
 }
 if('intervals' in p){
  const names=p.idle.slice(1);
  if(p.activities?.working)names.push(p.activities.working);
  exactKeys(p.intervals,names);
  const clips=baseClips(p);
  for(const name of names){
   assert.equal(clips.filter(c=>c===name).length,1,'timed clips must be dedicated');
   const range=p.intervals[name];
   assert.ok(Array.isArray(range)&&range.length===2&&range.every(n=>Number.isFinite(n)&&n>0)&&range[0]<=range[1],'invalid quiet interval');
  }
 }
 assert.ok(presentationClips(p).every(id),'invalid mapped clip name');
}
function presentationClips(p){
 const drag=p.lift??p.run?.clip;
 return drag?[...baseClips(p),drag]:baseClips(p);
}
const baseClips=p=>[...p.idle,...Object.values(p.activities??{}),...Object.values(p.feedback??{})];
export function validateManifest(m){
 exactKeys(m,['schemaVersion','packId','version','contractVersion','defaultCharacter','defaultVariant','characters','fallbackModel','props','branding','files']);
 assert.equal(m.schemaVersion,1);assert.ok([1,2,3,4,5,6,7,8].includes(m.contractVersion),'unsupported runtime contract');
 assert.ok(id(m.packId)&&/^\d+\.\d+\.\d+$/.test(m.version),'invalid pack version');
 assert.ok(Array.isArray(m.files)&&m.files.length>0&&m.files.length<=64);
 const paths=new Set();
 for(const f of m.files){
  if(m.contractVersion>=8)assert.ok(!f.path.endsWith(".webp"),"v8 does not ship portrait sheets");
  exactKeys(f,['path','sha256','license']);
  assert.ok(fixedPaths.has(f.path)||modelPath(f.path)||(m.contractVersion>=2&&f.path===animatedAvatar)||(m.contractVersion>=3&&portraitPath(f.path))||(m.contractVersion>=4&&noticePath(f.path)),`not an approved output path: ${f.path}`);
  assert.ok(!paths.has(f.path),'duplicate file');paths.add(f.path);
  assert.match(f.sha256,/^[a-f0-9]{64}$/);
  assert.ok(['Apache-2.0','LicenseRef-Caelis-Character-1.0','LicenseRef-Caelis-Character-2.0','LicenseRef-MITNC-1.0'].includes(f.license)||(m.contractVersion>=4&&f.license==='CC-BY-NC-SA-4.0'));
 }
 const use=p=>assert.ok(paths.has(p),`missing referenced file: ${p}`);
 const model=p=>{assert.ok(modelPath(p),'expected model');use(p);};
 for(const p of fixedPaths)use(p);
 assert.ok(Array.isArray(m.characters)&&m.characters.length>0);
 const characters=new Set();
 for(const c of m.characters){
  exactKeys(c,['id','variants',...(m.contractVersion>=4?['name']:[]),...(m.contractVersion>=5&&'hidden' in c?['hidden']:[]),...('petScale' in c?['petScale']:[])]);
  if('petScale' in c)assert.ok(Number.isFinite(c.petScale)&&c.petScale>0,'invalid petScale');
  if('hidden' in c)assert.ok(typeof c.hidden==='boolean'&&!(c.hidden&&c.id===m.defaultCharacter),'invalid hidden character');
  if(m.contractVersion>=4)assert.ok(typeof c.name==='string'&&c.name.trim()&&c.name.length<=64&&c.id!=='stick');
  assert.ok(id(c.id)&&!characters.has(c.id));characters.add(c.id);
  assert.ok(c.variants.length>0);const variants=new Set();
  for(const v of c.variants){
   const basic=m.contractVersion>=4&&v.capabilities?.[0]==='basic-3d-v1';
   if('wardrobe' in v){
    exactKeys(v.wardrobe,['label','frame']);
    const {label,frame}=v.wardrobe;
    const supported=basic?c.id==='ne10':c.id===m.defaultCharacter;
    assert.ok(supported&&/^settings\.[a-zA-Z]+$/.test(label)&&Array.isArray(frame)&&frame.length===3&&frame.every(Number.isFinite)&&frame[2]>0,'invalid wardrobe presentation');
   }
   exactKeys(v,['id','model','capabilities',...('wardrobe' in v?['wardrobe']:[]),...(m.contractVersion>=5?['presentation']:[]),...(basic?['avatar','notice','version']:[]),...(m.contractVersion>=3&&v.portrait?['portrait']:[])]);assert.ok(id(v.id)&&!variants.has(v.id));variants.add(v.id);model(v.model);
   if(basic){
    assert.deepEqual(v.capabilities,['basic-3d-v1']);
    assert.ok(!v.portrait&&!(c.id===m.defaultCharacter&&v.id===m.defaultVariant),'default character requires the full presentation contract');
    assert.ok(/^\d+\.\d+\.\d+$/.test(v.version)&&portraitPath(v.avatar)&&v.avatar.endsWith('.png')&&noticePath(v.notice));
    const license=m.files.find(f=>f.path===v.model).license;
    for(const path of [v.avatar,v.notice]){use(path);assert.equal(m.files.find(f=>f.path===path).license,license);}
   }else assert.deepEqual(v.capabilities,['body-v1','face-v1','hands-v1','view-v1','drag-run-v1'],'new capabilities require a reviewed app contract change');
   if(m.contractVersion>=5)validatePresentation(v.presentation,basic,m.contractVersion);
   if(m.contractVersion>=8&&!basic&&c.id===m.defaultCharacter)assert.ok(v.portrait,'missing model portrait');
   if(m.contractVersion>=8&&v.portrait){
    const p=v.portrait;
    exactKeys(p,['version','sourceSHA256','frameSize','poster']);
    assert.equal(p.version,2);
    assert.equal(p.frameSize,128);
    const source=m.files.find(f=>f.path===v.model);
    assert.equal(p.sourceSHA256,source.sha256,'portrait/model provenance mismatch');
    assert.ok(portraitPath(p.poster)&&p.poster.endsWith('/poster.png'));use(p.poster);
    assert.equal(m.files.find(f=>f.path===p.poster).license,source.license,'portrait license must follow source model');
   }else if(v.portrait){
    const p=v.portrait;exactKeys(p,['version','sourceSHA256','frameSize','columns','frameCount','fps','poster','clips']);
    assert.equal(p.version,1);assert.equal(p.sourceSHA256,m.files.find(f=>f.path===v.model).sha256,'portrait/model provenance mismatch');
    for(const [key,min,max] of [['frameSize',64,256],['columns',1,16],['frameCount',1,240],['fps',1,30]])assert.ok(Number.isInteger(p[key])&&p[key]>=min&&p[key]<=max,`portrait ${key} budget`);
    assert.ok(p.frameCount%p.columns===0&&p.frameSize*p.frameSize*p.frameCount*4<=8*1024*1024,'portrait decoded budget');
    assert.ok(portraitPath(p.poster)&&p.poster.endsWith('.png'));use(p.poster);
    assert.ok(p.clips&&typeof p.clips==='object'&&!Array.isArray(p.clips)&&Object.keys(p.clips).length<=32&&p.clips.companion,'neutral clip required');
    for(const [name,path]of Object.entries(p.clips)){assert.ok(id(name)&&portraitPath(path)&&path.endsWith('.webp'));use(path);}
    const license=m.files.find(f=>f.path===v.model).license;
    for(const path of [p.poster,...Object.values(p.clips)])assert.equal(m.files.find(f=>f.path===path).license,license,'portrait license must follow source model');
   }
  }
 }
 assert.ok(m.characters.find(c=>c.id===m.defaultCharacter)?.variants.some(v=>v.id===m.defaultVariant),'default variant missing');
 model(m.fallbackModel);exactKeys(m.props,['paperPlane']);model(m.props.paperPlane);
 const branding={avatar:'frontend/public/icons/caelis-avatar.png',appIcon:'internal/desktop/assets/app-icon.png',statusIcon:'internal/desktop/assets/status-icon.png',macIcon:'resources/macos/CaelisBot.icns'};
 if(m.contractVersion>=2){branding.animatedAvatar=animatedAvatar;use(animatedAvatar);}
 assert.deepEqual(m.branding,branding);
 return m;
}
export function readManifest(root='.'){return validateManifest(JSON.parse(readFileSync(file(root,manifestPath),'utf8')));}
// The same encoder drives verification, Vite emission and reused headless builds.
// Charge each emitted GLB, including its binding data.
export function distribution(root='.',options={}){
 return distribute(root,readManifest(root),options);
}
async function distribute(root,m,{output,reuse=false},validate){
 const {costumePaths,buildWardrobe}=await import('../frontend/wardrobe.ts');
 const costumes=costumePaths(m),inputs=new Map(),expected=new Set();
 let count=0,total=0;
 function emit(path,bytes){
  count++;total+=bytes.length;
  assert.ok(count<=64,'distribution file count exceeded');
  assert.ok(total<=64*1024*1024,'distribution byte budget exceeded');
  if(!output||!path.startsWith('frontend/public/'))return;
  const name=path.slice('frontend/public/'.length);
  expected.add(name);
  if(reuse){
   const target=file(output,name);
   assert.ok(lstatSync(target).size===bytes.length&&readFileSync(target).equals(bytes),`stale distribution asset: ${name}`);
  }else{
   const target=resolve(output,name);
   mkdirSync(dirname(target),{recursive:true});
   writeFileSync(target,bytes);
  }
 }
 for(const f of m.files){
  const bytes=verifiedBytes(root,f);
  if(validate)await validate(f,bytes);
  if(costumes.has(f.path))inputs.set(f.path,bytes);
  else emit(f.path,bytes);
 }
 const catalog=buildWardrobe(inputs,emit,m);
 if(resolve(root)===resolve('.')&&output){
  assert.deepEqual(catalog,JSON.parse(readFileSync('resources/wardrobe.json','utf8')),'Regenerate with node script/asset-pack.mjs catalog');
 }
 if(output){
  // Reject stale whole models, old atlases and unlisted storage on reuse.
  for(const dir of ['models','portraits']){
   const base=resolve(output,dir);
   if(!existsSync(base))continue;
   assert.ok(!lstatSync(base).isSymbolicLink());
   for(const entry of readdirSync(base,{recursive:true,withFileTypes:true})){
    if(entry.isDirectory())continue;
    const name=relative(output,join(entry.parentPath,entry.name)).split(sep).join('/');
    assert.ok(entry.isFile()&&expected.has(name),`unexpected distribution asset: ${name}`);
   }
  }
 }
 return {count,total};
}
function verifiedBytes(root,f){
 const path=file(root,f.path),size=lstatSync(path).size;
 assert.ok(size>0&&size<=16*1024*1024,`asset size: ${f.path}`);
 const bytes=readFileSync(path);
 assert.equal(sha256(bytes),f.sha256,`hash mismatch: ${f.path}`);
 return bytes;
}
export async function verifyPack(root='.',{strict=false}={}){
 const m=readManifest(root);
 const dimensions=new Map(), mappedClips=new Map();
 for(const c of m.characters)for(const v of c.variants)if(v.presentation){
  mappedClips.set(v.model,[...(mappedClips.get(v.model)??[]),...presentationClips(v.presentation)]);
 }
 for(const c of m.characters)for(const v of c.variants)if(v.portrait){
  const p=v.portrait;dimensions.set(p.poster,[p.frameSize,p.frameSize]);
  for(const path of Object.values(p.clips??{}))dimensions.set(path,[p.frameSize*p.columns,p.frameSize*p.frameCount/p.columns]);
 }
 await distribute(root,m,{},async(f,bytes)=>{
  if(f.path.endsWith('.glb')){
   // Metadata/public-tree checks need no installed npm dependencies. Load the
   // validator only for the full binary asset verification path.
   const {default:validator}=await import('gltf-validator');
   assert.equal(bytes.readUInt32LE(0),0x46546c67);assert.equal(bytes.readUInt32LE(4),2);assert.equal(bytes.readUInt32LE(8),bytes.length);
   const doc=JSON.parse(bytes.subarray(20,20+bytes.readUInt32LE(12)));
   function check(o){
    if(!o||typeof o!=='object')return;
    if(o.extras)for(const key of Object.keys(o.extras))assert.ok(runtimeExtras.has(key),`authoring metadata: ${key}`);
    if('uri' in o)assert.fail('self-contained GLB required; external/data URIs are not supported');
    for(const [key,value]of Object.entries(o))if(key!=='extras')check(value);
   }
   check(doc);
   for(const clip of mappedClips.get(f.path)??[]){
    assert.equal((doc.animations??[]).filter(animation=>animation.name===clip).length,1,`missing or ambiguous mapped clip ${clip}: ${f.path}`);
   }
   for(const c of m.characters)for(const v of c.variants){
    if(v.model!==f.path||!v.presentation?.pointer)continue;
    const {head,chest,eyes,tail=[],hair=[]}=v.presentation.pointer;
    const index=name=>{
     const matches=doc.nodes.flatMap((node,i)=>node.name?.replaceAll('.','')===name.replaceAll('.','')?[i]:[]);
     assert.ok(matches.length===1&&doc.nodes[matches[0]].name===name,'missing or ambiguous pointer node '+name);
     return matches[0];
    };
    const joints=[head,chest,...tail,...hair].map(index);
    assert.ok(doc.skins.some(skin=>joints.every(i=>skin.joints.includes(i))),'missing pointer joints');
    const follows=(child,ancestor)=>{
     const stack=[ancestor],seen=new Set();
     while(stack.length){
      const i=stack.pop();
      if(seen.has(i))continue;
      seen.add(i);
      if(i===child)return true;
      stack.push(...doc.nodes[i].children??[]);
     }
     return false;
    };
    if(m.contractVersion>=6)assert.ok(follows(index(head),index(chest))&&hair.every(name=>follows(index(name),index(head))),'disconnected pointer hierarchy');
    if(m.contractVersion>=6)assert.ok(tail.slice(1).every((name,i)=>follows(index(name),index(tail[i]))),'disconnected tail chain');
    if(!eyes)continue;
    const mesh=doc.meshes[doc.nodes[index(eyes)].mesh];
    for(const key of ['LookLeft','LookRight','LookUp','LookDown','Blink','Joy']){
     assert.ok(mesh?.extras?.targetNames?.includes(key),'missing gaze morph '+key);
    }
   }
   assert.ok(!/\/Users\/|\.blend\b|characters\/|sourceSHA|source_art|prompt/i.test(JSON.stringify(doc)),'private metadata in GLB');
   const result=await validator.validateBytes(new Uint8Array(bytes),{uri:f.path});
   assert.equal(result.issues.numErrors,0,JSON.stringify(result.issues.messages));
   assert.equal(result.issues.numWarnings,0,JSON.stringify(result.issues.messages));
  }else if(f.path.endsWith('.svg'))validateAvatarSVG(bytes.toString('utf8'));
  else if(f.path.endsWith('.png')){
   assert.equal(bytes.subarray(0,8).toString('hex'),'89504e470d0a1a0a');
   if(dimensions.has(f.path))assert.deepEqual([bytes.readUInt32BE(16),bytes.readUInt32BE(20)],dimensions.get(f.path),'portrait poster dimensions');
  }else if(f.path.endsWith('.webp')){
   assert.equal(bytes.subarray(0,4).toString(),'RIFF');assert.equal(bytes.subarray(8,12).toString(),'WEBP');assert.equal(bytes.readUInt32LE(4)+8,bytes.length);
   assert.equal(bytes.subarray(12,16).toString(),'VP8X');assert.equal(bytes[20]&2,0,'atlas must not be animated WebP');
   assert.ok(dimensions.has(f.path),'unreferenced portrait atlas');
   assert.deepEqual([bytes.readUIntLE(24,3)+1,bytes.readUIntLE(27,3)+1],dimensions.get(f.path),'portrait atlas dimensions');
  }
  else if(f.path.endsWith('.icns'))assert.equal(bytes.subarray(0,4).toString(),'icns');
 });
 if(strict){
  const expected=new Set([manifestPath,...m.files.map(f=>f.path)]);
  function walk(dir){for(const entry of readdirSync(dir,{withFileTypes:true})){
   const p=join(dir,entry.name);assert.ok(!entry.isSymbolicLink(),'release bundle may not contain symlinks');
   if(entry.isDirectory())walk(p);else assert.ok(expected.has(relative(resolve(root),p).split(sep).join('/')),`unlisted release file: ${p}`);
  }}
  walk(resolve(root));
 }
 return m;
}
export async function importPack(source,destination='.'){
 const m=await verifyPack(source,{strict:true});
 const old=existsSync(resolve(destination,manifestPath))?readManifest(destination):undefined;
 const removed=(old?.files??[]).filter(f=>!m.files.some(next=>next.path===f.path));
 // Validate every input before writing anything, and reject symlink destinations.
 for(const path of [...m.files.map(f=>f.path),...removed.map(f=>f.path),manifestPath]){
  let current=resolve(destination);
  for(const part of path.split('/')){current=join(current,part);try{assert.ok(!lstatSync(current).isSymbolicLink(),'symlink destination');}catch(e){if(e.code!=='ENOENT')throw e;}}
 }
 for(const f of removed)if(existsSync(resolve(destination,f.path)))unlinkSync(resolve(destination,f.path));
 for(const f of m.files){const out=resolve(destination,f.path);mkdirSync(dirname(out),{recursive:true});copyFileSync(resolve(source,f.path),out);}
 mkdirSync(resolve(destination,'resources'),{recursive:true});
 writeFileSync(resolve(destination,manifestPath),JSON.stringify(m,null,2)+'\n');
 return m;
}
if(process.argv[1]&&import.meta.url===pathToFileURL(resolve(process.argv[1])).href){
 const [command='verify',source='.',destination='.']=process.argv.slice(2);
 if(command==='catalog'){
  const m=readManifest('.');
  const {costumePaths,buildWardrobe}=await import('../frontend/wardrobe.ts');
  const inputs=new Map(m.files.filter(f=>costumePaths(m).has(f.path)).map(f=>[f.path,verifiedBytes('.',f)]));
  writeFileSync('resources/wardrobe.json',JSON.stringify(buildWardrobe(inputs,()=>{},m),null,2)+'\n');
 }else if(command==='verify-dist'){
  console.log(await distribution('.',{output:'frontend/dist',reuse:true}));
 }else{
  assert.ok(['verify','import'].includes(command),'usage: node script/asset-pack.mjs verify [root] | import <release-directory> [destination] | verify-dist');
  const pack=command==='import'?await importPack(source,destination):await verifyPack(source,{strict:process.argv.includes('--strict')});
  console.log(`${pack.packId}@${pack.version}: ${pack.files.length} finished assets verified (contract v${pack.contractVersion})`);
 }
}
