// Make one double-clickable page. All code and GLBs come from this checkout.
import {readFile,writeFile} from 'node:fs/promises';
import {fileURLToPath} from 'node:url';
import {gzipSync} from 'node:zlib';
import {build} from 'vite';
import {readManifest,sha256} from '../../../../script/asset-pack.mjs';

const target=process.argv[2];
if(!target?.endsWith('.html'))throw Error('Expected an output .html path');
const local=path=>new URL(path,import.meta.url);
const root=fileURLToPath(local('../../../../'));
const pack=readManifest(root);
const variants=pack.characters.find(c=>c.id==='caelis').variants;
async function embedded(path){
 const bytes=await readFile(root+path);
 if(sha256(bytes)!==pack.files.find(file=>file.path===path)?.sha256)throw Error('Unverified model '+path);
 return gzipSync(bytes,{level:9}).toString('base64');
}
const source=await build({configFile:false,publicDir:false,logLevel:'error',build:{
 write:false,minify:true,lib:{entry:fileURLToPath(local('stage.js')),name:'StarWitch',formats:['iife']},
}});
const script=source[0].output.find(item=>item.isEntry).code;
const notices=await Promise.all(['ASSET-LICENSE.md','LICENSE','node_modules/three/LICENSE'].map(name=>readFile(root+name,'utf8')));
const escape=s=>s.replaceAll('&','&amp;').replaceAll('<','&lt;');
const assets={};
for(const id of ['star-witch','sage-dress'])assets[id]=await embedded(variants.find(v=>v.id===id).model);
assets.plane=await embedded(pack.props.paperPlane);
const style=await readFile(local('style.css'),'utf8');
const paper=await readFile(local('page.html'),'utf8');
const page=paper.replace('/* STYLE */',()=>style)
 .replace('NOTICES',()=>escape(notices.join('\n\n')))
 .replace('PAYLOAD',()=>JSON.stringify(assets))
 .replace('/* SCRIPT */',()=>script.replace(/<\/script/gi,'<\\/script'));
await writeFile(target,page);
