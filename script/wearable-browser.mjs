// Use only an explicitly supplied headless shell. The bridge data and bytes
// come from TestWearableDistribution, not from a synthetic browser catalog.
import {build} from 'vite';
import {readFileSync} from 'node:fs';
import {join} from 'node:path';
import assert from 'node:assert/strict';
const dir=process.env.CAELIS_TEST_WEARABLE_DIR;
const executablePath=process.env.BOT_HEADLESS_SHELL;
assert.ok(dir&&executablePath?.endsWith('chrome-headless-shell'));
const {chromium}=await import(process.env.PLAYWRIGHT_MODULE||'playwright');
const [appearance,rigid]=JSON.parse(readFileSync(join(dir,'appearance.json')));
const inputs=new Map([appearance.clothing,appearance.headwear].map(c=>[c.model,readFileSync(join(dir,c.slot+'.glb'))]));
inputs.set(rigid.headwear.model,readFileSync(join(dir,'rigid.glb')));
const [bundle]=await build({configFile:false,publicDir:false,logLevel:'error',build:{write:false,lib:{entry:'script/wearable-fixture.ts',name:'fixture',formats:['iife']}}});
const browser=await chromium.launch({executablePath,headless:true,args:['--use-mock-keychain','--password-store=basic','--disable-background-networking']});
try{
 const page=await browser.newPage();
 await page.route('**/*',route=>{
  const url=new URL(route.request().url());
  if(url.protocol==='blob:')return route.continue();
  if(url.origin!=='https://test.invalid')return route.abort();
  const path=url.pathname;
  if(path==='/')return route.fulfill({contentType:'text/html',body:'<script src="/test.js"></script>'});
  if(path==='/test.js')return route.fulfill({contentType:'text/javascript',body:bundle.output[0].code});
  if(inputs.has(path))return route.fulfill({body:inputs.get(path)});
  if(!/^\/models\/[\w.-]+\.glb$/.test(path))return route.abort();
  return route.fulfill({body:readFileSync('frontend/dist'+path)});
 });
 await page.goto('https://test.invalid');
 const results=await page.evaluate(a=>window.fixture.draw(...a),[appearance,rigid]);
 const {sets}=JSON.parse(readFileSync('resources/wardrobe.json','utf8'));
 const looks=Object.values(sets);
 const pairs=looks.reduce((count,body)=>count+looks.filter(head=>head.headwear.base===body.clothing.base).length,0);
 // All same-actor mixes plus Whale Girl and two imported looks.
 assert.equal(results.length,pairs+3);
 assert.ok(results.every(n=>n>25));
 console.log('WebGL visible pixel counts',results);
}finally{await browser.close();}
