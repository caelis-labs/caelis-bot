// Offline proof renders. Only the supplied directory is written.
import {readFileSync,writeFileSync,mkdirSync} from 'node:fs';
import {join} from 'node:path';
import {build} from 'vite';

const {chromium}=await import(process.env.PLAYWRIGHT_MODULE||'playwright');
const [mode,output,...options]=process.argv.slice(2);
if(!['plates','portraits','motion','sleeves','boots'].includes(mode)||!output)
 throw Error('Usage: render.mjs <plates|portraits|motion|sleeves|boots> <out> [--preview] [--sage|--berry|--sakura-tea] [--transitions] [--cuff-control]');
const file=mode==='sleeves'||mode==='boots'?'motion':mode;
const sage=options.includes('--sage'),berry=options.includes('--berry'),tea=options.includes('--sakura-tea');
if([sage,berry,tea].filter(Boolean).length>1)throw Error('Choose one outfit');
const folder=tea&&file==='plates'?'sakura-tea':'star-witch';
const bundle=await build({configFile:false,publicDir:false,logLevel:'error',build:{
 write:false,lib:{entry:'art/caelis/'+folder+'/'+file+'.js',name:'Proof',formats:['iife']},
}});
const preview=options.includes('--preview');
const outfit=berry?(await import('../berry-winter/proof.mjs')).default:
 tea?(await import('../sakura-tea/proof.mjs')).default:undefined;
if(mode==='boots'&&!outfit?.sockHeight)throw Error('Boot audit requires --berry');
if(sage&&mode!=='portraits'&&mode!=='motion'&&mode!=='sleeves')throw Error('Unsupported Sage proof mode');
const transitions=options.includes('--transitions');
if(transitions&&file!=='motion')throw Error('Transitions require an action test');
const capped=options.includes('--cuff-control');
if(capped&&(!sage||mode!=='sleeves'))throw Error('The control applies only to the original open sleeves');
const rings=capped?JSON.parse(readFileSync(join(output,'cuff-rims.json'),'utf8')):undefined;
const glb=readFileSync('frontend/public/models/'+(outfit?.model??(sage?'caelis-garden-outfit-v4':'caelis-star-witch-v2'))+'.glb');
const plane=readFileSync('frontend/public/models/xiaoai-paper-plane.glb');
mkdirSync(output,{recursive:true});
const browser=await chromium.launch({headless:true,channel:process.env.CHROME_CHANNEL});
try{
 const page=await browser.newPage();
 // Keep spontaneous blinks repeatable in the staged action plates.
 if(file==='motion')await page.addInitScript(()=>{
  let seed=0x20261217;
  Math.random=()=>((seed=(Math.imul(seed,1664525)+1013904223)>>>0)/0x100000000);
 });
 await page.route('**/*',route=>{
  const path=new URL(route.request().url()).pathname;
  if(path==='/')return route.fulfill({contentType:'text/html',body:'<!doctype html><html lang="zh-CN"></html>'});
  if(path==='/models/xiaoai-paper-plane.glb')return route.fulfill({body:plane});
  return route.abort();
 });
 await page.goto('https://review.invalid/');
 page.on('console',msg=>{if(msg.type()==='log'||msg.type()==='error')console.log(msg.text());});
 await page.exposeFunction('save',(name,value)=>{
  if(!/^[a-z0-9_-]+\.(png|webp|json)$/.test(name))throw Error('Unexpected output name');
  writeFileSync(join(output,name),name.endsWith('.json')?value:Buffer.from(value.split(',')[1],'base64'));
 });
 await page.addScriptTag({content:bundle[0].output.find(file=>file.isEntry).code});
 const result=await page.evaluate(([bytes,preview,review])=>
  Proof.render(Uint8Array.fromBase64(bytes).buffer,preview,review),
 [glb.toString('base64'),preview,{mode,sage,rings,transitions,outfit}]);
 if(mode==='portraits'){
  console.log('Minimum margin inside circular crop in 128px frame',result);
  if(Math.min(...Object.values(result))<1)throw Error('Accessory too near portrait edge');
 }
}finally{await browser.close();}
