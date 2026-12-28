import {build} from 'vite';
import {tmpdir} from 'node:os';
import {mkdtempDisposableSync,readFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {createServer} from 'node:http';
import {spawn,execFileSync} from 'node:child_process';
import {once} from 'node:events';
const [mode,engine,query='',runs='1']=process.argv.slice(2);
if(!['base','probe'].includes(mode)||!['native','chrome','webkit'].includes(engine))throw Error('Expected base|probe and native|chrome|webkit');
const bundle=await build({configFile:false,resolve:{alias:mode==='base'?[]:[{find:/^\.\/PortraitAvatar$/,replacement:resolve('frontend/src/ModelPortraitAvatar.tsx')}]},publicDir:false,logLevel:'error',define:{'process.env.NODE_ENV':'"production"'},oxc:{jsx:{runtime:'automatic'}},build:{write:false,lib:{entry:'script/portrait-fixture.jsx',name:'Portrait',formats:['es']}}});
const files=bundle[0].output;
const js=files.find(f=>f.isEntry).code,css=files.find(f=>f.fileName.endsWith('.css')).source;
const server=createServer((req,res)=>{
 const path=new URL(req.url,'http://localhost').pathname;
 const send=(type,body)=>{res.setHeader('content-type',type);res.end(body)};
 res.setHeader('Content-Security-Policy',"default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'");
 if(path==='/')return send('text/html','<!doctype html><meta charset=utf-8><style>'+css+' section{height:240px;overflow:auto}</style><body><script type=module src="/app.js"></script><script type=module src="/measure.js"></script>');
 if(path==='/favicon.ico'){res.writeHead(204);return res.end();}
 if(path==='/measure.js')return send('text/javascript',readFileSync('script/portrait-timing.js'));
 if(path==='/app.js')return send('text/javascript',js);
 if(path==='/wails/runtime.js')return send('text/javascript','export const Call={ByName:async()=>{throw Error()}}');
 const asset=files.find(f=>'/'+f.fileName===path);
 if(asset)return send('text/javascript',asset.source??asset.code);
 if(/^\/(models|portraits)\/[a-z0-9/-]+\.(glb|png|webp)$/.test(path)){
  if(path.endsWith('glb'))console.log('model',path);
  return send(path.endsWith('glb')?'model/gltf-binary':'image/'+path.split('.').pop(),readFileSync('frontend/public'+path));
 }
 res.writeHead(404);res.end();
});
server.listen(0,'127.0.0.1');await once(server,'listening');
const url='http://127.0.0.1:'+server.address().port+'/?'+query;
const profile=mkdtempDisposableSync(resolve(tmpdir(),"portrait-"));
try{
 for(let i=0;i<Number(runs);i++){
  if(engine==='native'){
   const child=spawn(process.env.PORTRAIT_NATIVE,[url],{stdio:'inherit'});
   const [code]=await once(child,'exit');if(code!==0)throw Error('native '+code);
  }else{
   const {chromium,webkit}=await import(process.env.PLAYWRIGHT_MODULE||'playwright');
   const browser=engine==='chrome'?await chromium.launchPersistentContext(profile.path,{channel:'chrome'}):await webkit.launchPersistentContext(profile.path,{});
   try{
    const page=await browser.newPage();page.on('pageerror',e=>console.error(e.message));
    page.on('console',m=>console.log(m.text().slice(0,400)));
    const done=page.waitForEvent('console',{predicate:m=>m.text()==='done',timeout:120000});
    await page.goto(url);await done;
   }finally{await browser.close()}
   if(engine==='chrome'&&process.platform==='darwin'&&url.includes('memory')&&!url.includes('nocache')){
    const dir=resolve(profile.path,'Default/IndexedDB');
    console.log('Profile IndexedDB KiB',execFileSync('du',['-sk',dir]).toString().split('\t')[0]);
   }
  }
 }
}finally{server.close();profile.remove()}
