import {buildWardrobe} from '../script/split-wardrobe.mjs';
export {buildWardrobe};
import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';
import pack from '../resources/character-pack.json' with {type:'json'};

const digest=(data:Buffer)=>createHash('sha256').update(data).digest();
export function costumePaths(manifest:typeof pack){
  return new Set(manifest.characters.filter(c=>c.id===manifest.defaultCharacter)
    .flatMap(c=>c.variants.filter(v=>'wardrobe' in v&&v.capabilities.includes('body-v1')).map(v=>v.model)));
}
const costumes=costumePaths(pack);
let preview:Map<string,Buffer>|undefined;

// Static development servers have no Go handler. Keep their allowlist and
// SHA check identical to the build and never write whole GLBs into dist.
export function previewCostume(url:string){
  const path='frontend/public'+url.split('?')[0];
  if(!path.startsWith('frontend/public/models/')||!path.endsWith('.glb'))return;
  if(!preview){
    const outputs=new Map<string,Buffer>();
    buildWardrobe(new Map(Array.from(costumes,p=>[p,pinnedBytes(p)])),(p,b)=>outputs.set(p,b),pack);
    preview=outputs;
  }
  return preview.get(path);
}


function pinnedBytes(path:string){
  const bytes=readFileSync(path);
  if(digest(bytes).toString('hex')!==pack.files.find(f=>f.path===path)?.sha256)
    throw Error('Unpinned costume: '+path);
  return bytes;
}
