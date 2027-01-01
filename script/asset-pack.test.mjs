import {test} from 'node:test';
import {buildWardrobe} from './split-wardrobe.mjs';
import {execFileSync} from 'node:child_process';
import assert from 'node:assert/strict';
import {mkdtempSync,mkdirSync,copyFileSync,writeFileSync,rmSync,readFileSync,readdirSync,statSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,dirname} from 'node:path';
import {readManifest,validateManifest,verifyPack,distribution,importPack,manifestPath,sha256} from './asset-pack.mjs';

test('chat rendering notices match the locked packages and their full license texts', () => {
 const text = file => readFileSync(file, 'utf8').replaceAll('\r\n', '\n').trimEnd();
 const notices = text('ASSET-LICENSE.md');
 const {packages} = JSON.parse(text('package-lock.json'));
 for (const [title, file] of [['highlight.js', 'LICENSE'], ['lowlight', 'license'], ['Pele', 'LICENSE'], ['KaTeX', 'LICENSE']]) {
  const dir = `node_modules/${title.toLowerCase()}`;
  const {version, license} = JSON.parse(text(`${dir}/package.json`));
  assert.equal(version, packages[dir].version);
  assert.equal(license, packages[dir].license);
  const expected = [`### ${title} ${version} (${license})`, '', '```text', text(`${dir}/${file}`), '```'];
  assert.ok(notices.includes(expected.join('\n')), title);
  if (title === 'highlight.js') {
   const core = 'node_modules/lowlight/node_modules/highlight.js';
   assert.equal(text(`${core}/LICENSE`), text(`${dir}/LICENSE`));
   assert.ok(notices.includes(`uses highlight.js ${packages[core].version} under the same license`));
  }
 }
});

test('KaTeX font notices preserve the embedded copyrights, reserved names and SIL OFL 1.1', () => {
 const notices = readFileSync('ASSET-LICENSE.md', 'utf8').replaceAll('\r\n', '\n');
 const fonts = notices.match(/### KaTeX fonts and glyphs \(OFL-1\.1\)\n\n```text\n([\s\S]*?)\n```/)?.[1];
 assert.ok(fonts, 'missing KaTeX font notice');
 const [header] = fonts.split('\n\n');
 const ofl = fonts.slice(fonts.indexOf('This Font Software is licensed'));
 // https://openfontlicense.org/documents/OFL.txt without the example copyright header or trailing newline.
 assert.equal(sha256(ofl), 'b78167acd159f58d6c0adb7ee0c0e476e20911356aeab76c91babb227eef8b31');
 const dir = 'node_modules/katex/dist/fonts';
 const names = new Set();
 for (const file of readdirSync(dir).filter(file => file.endsWith('.ttf'))) {
  const family = file.split('-')[0];
  names.add(family);
  // Each TrueType name ID 13 records a single reserved name, encoded as UTF-16BE.
  const single = header.replace(/with Reserved Font Names [^.]*/, `with Reserved Font Name ${family}`);
  const metadata = Buffer.from(`${single}\n\n${ofl.split('\n')[0]}`, 'utf16le').swap16();
  assert.ok(readFileSync(join(dir, file)).includes(metadata), file);
 }
 assert.ok(names.size > 0);
 assert.deepEqual(new Set(header.match(/KaTeX_\w+/g)), names);
});

test('the embedded frontend carries the same notices as desktop and headless packages', () => {
 assert.deepEqual(readFileSync('frontend/dist/ASSET-LICENSE.md'), readFileSync('ASSET-LICENSE.md'));
});

test('every byte-pinned finished asset disables checkout newline conversion',()=>{
 const files=readManifest().files.map(f=>f.path);
 const attrs=execFileSync('git',['check-attr','-z','--stdin','text'],{input:files.join('\0')+'\0',encoding:'utf8'}).split('\0');
 for(let i=0;i<attrs.length-1;i+=3) assert.equal(attrs[i+2],'unset',attrs[i]);
});

test('untrusted pack cannot overwrite code, select missing resources or change contract silently',()=>{
 const mutate=f=>{const m=readManifest();f(m);return()=>validateManifest(m);};
 assert.throws(mutate(m=>m.files[0].path='../../package.json'));
 assert.throws(mutate(m=>m.files[0].path='.github/workflows/ci.yml'));
 assert.throws(mutate(m=>m.contractVersion=99));
 assert.throws(mutate(m=>m.defaultVariant='missing'));
 assert.throws(mutate(m=>m.files.push(m.files[0])));
 assert.throws(mutate(m=>m.sourcePath='/private/authoring.blend'));
});
test('verified import is exact, rejects extra source files and corruption before modifying product',async()=>{
 const dir=mkdtempSync(join(tmpdir(),'caelis-pack-')),source=join(dir,'release'),dest=join(dir,'product');
 try{
  const m=readManifest();mkdirSync(dest,{recursive:true});
  for(const p of [manifestPath,...m.files.map(f=>f.path)]){mkdirSync(dirname(join(source,p)),{recursive:true});copyFileSync(p,join(source,p));}
  await verifyPack(source,{strict:true});await importPack(source,dest);assert.deepEqual(readManifest(dest),m);
  const invalid=structuredClone(m);
  invalid.characters[1].variants[0].presentation.feedback.touch='not-in-the-glb';
  writeFileSync(join(source,manifestPath),JSON.stringify(invalid));
  await assert.rejects(verifyPack(source),/missing or ambiguous mapped clip/);
  const missingLift=structuredClone(m);
  missingLift.characters[1].variants[0].presentation.lift='absent';
  writeFileSync(join(source,manifestPath),JSON.stringify(missingLift));
  await assert.rejects(verifyPack(source),/missing or ambiguous mapped clip/);
  const broken=structuredClone(m);
  broken.characters[1].variants[0].presentation.pointer.tail[2]='tail.missing';
  writeFileSync(join(source,manifestPath),JSON.stringify(broken));
  await assert.rejects(verifyPack(source),/missing or ambiguous pointer node/);
  writeFileSync(join(source,manifestPath),JSON.stringify(m));
  const original=readFileSync(join(dest,m.files[0].path));
  writeFileSync(join(source,'authoring.blend'),'private');await assert.rejects(importPack(source,dest),/unlisted/);rmSync(join(source,'authoring.blend'));
  const file=join(source,m.files[0].path);rmSync(file);
  writeFileSync(file,'bad');await assert.rejects(importPack(source,dest),/hash mismatch/);
  assert.deepEqual(readFileSync(join(dest,m.files[0].path)),original);
 }finally{rmSync(dir,{recursive:true,force:true});}
});

test('basic built-in variants require a licensed local avatar and distribution notice',()=>{
 const invalid=edit=>{
  const pack=readManifest();
  const variant=pack.characters.find(c=>c.id==='whale-girl').variants[0];
  edit(pack,variant);
  return ()=>validateManifest(pack);
 };
 assert.throws(invalid((_,v)=>{delete v.notice;}));
 assert.throws(invalid((_,v)=>{v.avatar='https://example.invalid/avatar.png';}));
 assert.throws(invalid((m,v)=>{m.files.find(f=>f.path===v.avatar).license='Apache-2.0';}));
 assert.throws(invalid((m,v)=>{m.files.find(f=>f.path===v.avatar).license='LicenseRef-MITNC-1.0';}));
 assert.throws(invalid((_,v)=>{v.capabilities.push('hands-v1');}));
});

test('shipped project-owned assets use MITNC-1.0 while Whale Girl stays CC-BY-NC-SA-4.0 and legacy licenses remain readable',()=>{
 const shipped=readManifest();
 const [major,minor,patch]=shipped.version.split('.').map(Number);
 assert.ok(
  major>0||minor>7||(minor===7&&patch>=1),
  `expected character pack version past 0.7.0 after MITNC-1.0 transition, got ${shipped.version}`,
 );
 for(const f of shipped.files){
  if(f.path.includes('whale-girl')) assert.equal(f.license,'CC-BY-NC-SA-4.0',f.path);
  else assert.equal(f.license,'LicenseRef-MITNC-1.0',f.path);
 }
 const legacy=readManifest();
 for(const f of legacy.files){
  if(f.path.endsWith('stick.glb')||f.path.endsWith('xiaoai-paper-plane.glb')) f.license='Apache-2.0';
  else if(!f.path.includes('whale-girl')) f.license='LicenseRef-Caelis-Character-2.0';
 }
 assert.equal(validateManifest(legacy),legacy);
});

test('v5 validates presentation and visibility while v4 manifests retain their original contract',()=>{
 const reject=edit=>{const m=readManifest();edit(m);assert.throws(()=>validateManifest(m));};
 reject(m=>{m.characters[0].hidden=true;});
 for(const value of [0,-1,"1.3",null])reject(m=>{m.characters[0].petScale=value;});
 reject(m=>{m.characters[1].hidden='yes';});
 reject(m=>{m.characters[1].variants[0].presentation.feedback.click='nod';});
 reject(m=>{m.characters[1].variants[0].presentation.turn=2;});
 reject(m=>{m.characters[1].variants[0].presentation.pointer.tail=['tail'];});
 reject(m=>{m.characters[1].variants[0].presentation.pointer.chest='head';});
 reject(m=>{m.characters[0].variants[0].presentation.pointer=m.characters[1].variants[0].presentation.pointer;});
 reject(m=>{m.characters[1].variants[0].presentation.idle.push('idle');});
 reject(m=>{m.characters[1].variants[0].presentation.rig='desktop-pet-v1';});
 const legacy=readManifest();
 legacy.contractVersion=4;
 for(const character of legacy.characters){
  delete character.hidden;
  for(const variant of character.variants){delete variant.presentation;delete variant.portrait;}
 }
 assert.equal(validateManifest(legacy),legacy);
});

test('v6 validates optional motion settings and keeps shipped v5 mappings readable',()=>{
 const edit=fn=>{
  const pack=readManifest(),p=pack.characters[1].variants[0].presentation;
  delete p.lift;
  p.run={clip:'skip',yaw:1.04,strideHz:[1.05,1.97]};
  fn(p);
  return ()=>validateManifest(pack);
 };
 for(const invalid of [
  p=>p.lift='hang',p=>{delete p.run;p.lift=p.idle[0]},p=>{delete p.run;p.lift='../hang'},
  p=>p.run.yaw=3,p=>p.run.strideHz=[2,1],p=>p.run.strideHz=[1,NaN],p=>p.run.clip=p.idle[0],
  p=>p.pointer.origin=[0,1.5],p=>p.pointer.inertia=-1,p=>p.pointer.hair=['h.ead'],p=>p.run.path='foo.glb',
 ])assert.throws(edit(invalid));
 assert.doesNotThrow(edit(p=>{p.pointer={head:'crown',chest:'trunk'};}));
 const old=readManifest();old.contractVersion=5;
 for(const character of old.characters)for(const variant of character.variants){
  delete variant.portrait;const p=variant.presentation;
  delete p.intervals;delete p.run;delete p.lift;delete p.feedback.greet;
  if(p.pointer){delete p.pointer.origin;delete p.pointer.inertia;}
 }
 assert.equal(validateManifest(old),old);
});

test('timed motion requires dedicated clips and valid quiet intervals; v6 stays untimed',()=>{
 const pack=readManifest(),p=pack.characters[1].variants[0].presentation;
 for(const change of [
  v=>v.intervals.peek=[30,15],v=>v.intervals.sway=[0,10],v=>delete v.intervals.working,
  v=>v.feedback.touch='peek',v=>v.intervals.idle=[1,2],
 ]){
  const copy=structuredClone(pack);change(copy.characters[1].variants[0].presentation);
  assert.throws(()=>validateManifest(copy));
 }
 for(const v of pack.characters[0].variants)delete v.portrait;
 pack.contractVersion=6;assert.throws(()=>validateManifest(pack));
 delete p.intervals;assert.equal(validateManifest(pack),pack);
});

test('built-in distribution charges actual emitted parts and preserves full-file checks',async t=>{
 const root=mkdtempSync(join(tmpdir(),'caelis-budget-'));
 t.after(()=>rmSync(root,{recursive:true,force:true}));
 const output=join(root,'dist'),m=readManifest();
 for(const p of [manifestPath,...m.files.map(f=>f.path)]){
  mkdirSync(dirname(join(root,p)),{recursive:true});
  copyFileSync(p,join(root,p));
 }
 const save=()=>writeFileSync(join(root,manifestPath),JSON.stringify(m));
 const shipped=join(root,'shipped');
 const original=await distribution(root,{output:shipped});
 // Independently inventory emitted files and the native/inline branding inputs.
 const paths=readdirSync(shipped,{recursive:true}).map(p=>join(shipped,p)).filter(p=>statSync(p).isFile());
 for(const f of m.files)if(!f.path.startsWith('frontend/public/'))paths.push(join(root,f.path));
 assert.deepEqual(original,{count:paths.length,total:paths.reduce((n,p)=>n+statSync(p).size,0)});
 assert.deepEqual(await distribution('.',{output:'frontend/dist',reuse:true}),original);
 // Keep all real actors and garments in the synthetic budget fixture.
 // Leave room for the extra pair and boundary probes by omitting mix tiles.
 const tiles=m.files.filter(f=>f.path.includes('/with-'));
 m.files=m.files.filter(f=>!tiles.includes(f));
 const count=original.count-tiles.length;
 const total=original.total-tiles.reduce((n,f)=>n+statSync(join(root,f.path)).size,0);
 const c=m.characters.find(c=>c.id==='caelis'),v=c.variants[0];
 const extra='frontend/public/models/caelis-extra.glb';
 copyFileSync(v.model,join(root,extra));
 m.files.push({...m.files.find(f=>f.path===v.model),path:extra});
 c.variants.push({...v,id:'extra',model:extra});
 // v8 removed the atlases. Cross the raw limit by one byte even with smaller outfits.
 const padding=Math.max(0,64*1024*1024+1-m.files.reduce((n,f)=>n+statSync(join(root,f.path)).size,0));
 if(padding)addNotice(padding);
 save();
 assert.ok(m.files.reduce((n,f)=>n+statSync(join(root,f.path)).size,0)>64*1024*1024);
 await verifyPack(root);
 const actual=await distribution(root,{output});
 const delta=join(output,'models/extra-clothing.glb');
 assert.deepEqual(actual,{count:count+2+Number(padding>0),total:total+padding+statSync(delta).size+statSync(delta.replace('clothing','headwear')).size});
 assert.deepEqual(await distribution(root,{output,reuse:true}),actual);
 const stale=join(output,'models/caelis-extra.glb');
 copyFileSync(v.model,stale);
 await assert.rejects(distribution(root,{output,reuse:true}),/unexpected distribution asset/);
 rmSync(stale);
 writeFileSync(delta,'bad');
 await assert.rejects(distribution(root,{output,reuse:true}),/stale distribution asset/);

 // No eligible group: every complete GLB counts.
 const previous=c.variants;
 c.variants=previous.map(({wardrobe,...complete})=>complete);save();
 await assert.rejects(distribution(root),/distribution byte budget/);
 c.variants=previous;
 function addNotice(size){
  const path='frontend/public/models/extra-'+m.files.length+'-SOURCES.md';
  const bytes=Buffer.alloc(size,65);
  writeFileSync(join(root,path),bytes);
  m.files.push({path,sha256:sha256(bytes),license:m.files[0].license});
  save();
 }
 const beforePadding=m.files.length;
 for(let remaining=64*1024*1024-actual.total;remaining>0;remaining-=16*1024*1024){
  addNotice(Math.min(remaining,16*1024*1024));
 }
 assert.equal((await distribution(root)).total,64*1024*1024);
 addNotice(1);
 await assert.rejects(distribution(root),/distribution byte budget/);
 m.files.splice(beforePadding);
 // Charge each additional actor's base and each accessory part, too.
 for(let n=actual.count;n<64;n++)addNotice(1);
 assert.equal((await distribution(root)).count,64);
 addNotice(1);
 await assert.rejects(distribution(root),/distribution file count/);
 m.files.pop();save();
 writeFileSync(join(root,extra),Buffer.alloc(16*1024*1024+1));
 await assert.rejects(distribution(root),/asset size/);
 writeFileSync(join(root,extra),'bad');
 await assert.rejects(distribution(root),/hash mismatch/);
});

test('Ne10 variants share one actor with or without a clothing accessory',()=>{
 const pack=readManifest(),c=pack.characters.find(c=>c.id==='ne10');
 const first=c.variants.find(v=>v.id==='prism'),second={...first,id:'plain',model:'plain.glb'};
 const original=readFileSync(first.model),end=20+original.readUInt32LE(12);
 const doc=JSON.parse(original.toString('utf8',20,end));
 // Keep the binary payload. The splitter must drop all unused views.
 const removed=doc.nodes.findIndex(n=>n.name==='Ne10_accessories');
 assert.equal(removed,doc.nodes.length-1);
 doc.nodes.pop();
 const scene=doc.scenes[doc.scene??0];
 scene.nodes=scene.nodes.filter(n=>n!==removed);
 function assemble(shared=true){
  const json=Buffer.from(JSON.stringify(doc));
  const data=Buffer.concat([original.subarray(0,20),json,Buffer.alloc((-json.length)&3,32),original.subarray(end)]);
  data.writeUInt32LE(data.length,8);
  data.writeUInt32LE((json.length+3)&~3,12);
  const result=new Set();
  const inputs=new Map([[first.model,original],[second.model,data]]);
  const catalog=buildWardrobe(inputs,path=>{
   assert.ok(!result.has(path),'duplicate output '+path);
   result.add(path);
  },{...pack,characters:[{...c,variants:[first,second]}]});
  assert.equal(result.size,shared?5:6);
  assert.equal(catalog.sets['builtin:ne10/prism'].headwear.model===catalog.sets['builtin:ne10/plain'].headwear.model,shared);
  assert.ok(catalog.sets['builtin:ne10/prism'].accessories);
  assert.equal(catalog.sets['builtin:ne10/plain'].accessories,undefined);
 }
 assemble();
 doc.meshes[doc.nodes.find(n=>n.name==='Ne10_headwear').mesh].name='Another clip';
 assemble(false);
 doc.meshes[doc.nodes.find(n=>n.name==='Ne10_hair').mesh].name='Different hair';
 assert.throws(assemble,/Inconsistent shared actor/);
});

test('v8 ships checked model posters without sheets',()=>{
 const pack=readManifest();
 assert.equal(pack.contractVersion,8);
 for(const change of [
  v=>delete v.portrait,v=>v.portrait.frameSize=256,v=>v.portrait.version=1,
  v=>v.portrait.clips={},v=>v.portrait.sourceSHA256='0'.repeat(64),
  v=>v.portrait.poster='frontend/public/portraits/missing/poster.png',
 ]){
  const copy=structuredClone(pack);change(copy.characters[0].variants[0]);
  assert.throws(()=>validateManifest(copy));
 }
 pack.files.push({...pack.files[0],path:'frontend/public/portraits/old/scan.webp'});
 assert.throws(()=>validateManifest(pack));
});
