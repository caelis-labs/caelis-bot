// Offline WebGL proofs of the candidate GLB. Write only to the review folder.
import {mkdirSync, writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {build} from 'vite';

const [output,model='frontend/public/models/whale-girl-maid-v1.glb']=process.argv.slice(2);
if(!output)throw Error('Usage: render.mjs OUTPUT [MODEL.glb]');
const {chromium}=await import(process.env.PLAYWRIGHT_MODULE||'playwright');
const bundle=await build({configFile:false,publicDir:false,logLevel:'error',build:{
 write:false,lib:{entry:'art/whale-girl/plates.js',name:'Plates',formats:['iife']},
}});
mkdirSync(output,{recursive:true});
const browser=await chromium.launch({headless:true,channel:process.env.CHROME_CHANNEL,
 args:['--use-angle=swiftshader','--enable-unsafe-swiftshader']});
try{
 const page=await browser.newPage();
 await page.route('**/*',route=>{
  const url=route.request().url();
  if(url==='https://review.invalid/')return route.fulfill({contentType:'text/html',body:'<!doctype html>'});
  if(url==='https://review.invalid/model.glb')return route.fulfill({path:model,contentType:'model/gltf-binary'});
  return route.abort();
 });
 await page.goto('https://review.invalid/');
 await page.addScriptTag({content:bundle[0].output.find(file=>file.isEntry).code});
 const images=await page.evaluate(()=>Plates.render());
 for(const [name,url] of Object.entries(images)){
  if(!/^[a-z0-9-]+$/.test(name))throw Error('Unexpected proof name');
  writeFileSync(join(output,name+'.png'),Buffer.from(url.split(',')[1],'base64'));
 }
}finally{await browser.close();}
