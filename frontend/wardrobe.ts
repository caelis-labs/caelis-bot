// Build-time only. Preserve the complete GLB byte stream, including JSON order,
// sparse morphs, duplicate views and padding. No glTF parser in the HTTP path.
import {createHash} from 'node:crypto';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
import pack from '../resources/character-pack.json' with {type:'json'};

const digest=(data:Buffer)=>createHash('sha256').update(data).digest();
const candidates=pack.characters.filter(c=>c.id==='caelis')
  .flatMap(c=>c.variants.filter(v=>v.capabilities.includes('body-v1')).map(v=>v.model));

export const costumes=new Set(candidates);
if(costumes.size<2)costumes.clear();

// Static development servers have no Go handler. Keep their allowlist and
// SHA check identical to the build and never write whole GLBs into dist.
export function previewCostume(url:string){
  const path='frontend/public'+url.split('?')[0];
  return costumes.has(path)?pinnedBytes(path):undefined;
}

type View={byteOffset?:number;byteLength:number;buffer:number};
function pinnedBytes(path:string){
  const bytes=readFileSync(path);
  if(digest(bytes).toString('hex')!==pack.files.find(f=>f.path===path)?.sha256)
    throw Error('Unpinned costume: '+path);
  return bytes;
}

function model(path:string){
  const bytes=pinnedBytes(path);
  if(bytes.toString('ascii',0,4)!=='glTF'||bytes.readUInt32LE(4)!==2||bytes.readUInt32LE(8)!==bytes.length)
    throw Error('Invalid GLB: '+path);
  const end=20+bytes.readUInt32LE(12);
  const glb=JSON.parse(bytes.toString('utf8',20,end));
  const views:View[]=glb.bufferViews;
  const ranges=views.map(view=>{
    const start=end+8+(view.byteOffset??0),stop=start+view.byteLength;
    if(view.buffer!==0||!Number.isSafeInteger(start)||!Number.isSafeInteger(stop)||
       start<end+8||stop<=start||stop>bytes.length)throw Error('Invalid costume view: '+path);
    const id=digest(bytes.subarray(start,stop)).toString('hex');
    return {start,stop,id};
  });
  return {path,bytes,ranges};
}

// CW01, reconstructed length, SHA-256 of shared storage, then a sequence
// of (offset, length) pairs. Offset 0xffffffff introduces inline bytes.
function pair(offset:number,length:number){
  const header=Buffer.alloc(8);
  header.writeUInt32LE(offset);
  header.writeUInt32LE(length,4);
  return header;
}

export function buildWardrobe(output:string){
  const models=Array.from(costumes,model);
  if(!models.length)return;
  const others=models.slice(1).map(m=>new Set(m.ranges.map(r=>r.id)));
  const offsets=new Map<string,number>();
  const chunks:Buffer[]=[];
  let size=0;
  for(const {start,stop,id} of models[0].ranges){
    if(offsets.has(id)||!others.every(set=>set.has(id)))continue;
    offsets.set(id,size);
    chunks.push(models[0].bytes.subarray(start,stop));
    size+=stop-start;
  }
  if(!size)throw Error('Missing shared Caelis data');
  const common=Buffer.concat(chunks);
  const hash=digest(common);
  writeFileSync(resolve(output,'models/caelis.base'),common);
  for(const {path,bytes,ranges} of models){
    const header=pair(0,bytes.length);
    header.write('CW01');
    const parts=[header,hash];
    let cursor=0;
    function literal(end:number){
      if(end>cursor)parts.push(pair(0xffffffff,end-cursor),bytes.subarray(cursor,end));
    }
    for(const {start,stop,id} of ranges.sort((a,b)=>a.start-b.start)){
      const offset=offsets.get(id);
      if(offset===undefined||start<cursor)continue;
      literal(start);
      parts.push(pair(offset,stop-start));
      cursor=stop;
    }
    literal(bytes.length);
    writeFileSync(resolve(output,path.slice('frontend/public/'.length)+'.delta'),Buffer.concat(parts));
  }
}
