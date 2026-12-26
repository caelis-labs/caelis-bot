// Exercise the real React components with controlled native replies and no live Bot.
// WORKER_PEER_PLAYWRIGHT_MODULE=/path/to/playwright/index.mjs node script/worker-approval-browser.mjs
import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
import {build} from 'vite';
import react from '@vitejs/plugin-react';

const {chromium}=await import(pathToFileURL(process.env.WORKER_PEER_PLAYWRIGHT_MODULE).href);
const bundle=await build({configFile:false,root:'frontend',logLevel:'error',plugins:[react(),{
 name:'approval-fixture',enforce:'pre',
 resolveId(id){
  if(id==='approval-fixture'||id==='./desktop'||id.endsWith('/i18n'))return '\0'+id;
 },
 load(id){
  if(id==='\0./desktop')return 'export const backend=(...args)=>window.backend(...args)';
  if(id.endsWith('/i18n'))return 'export const useI18n=()=>({t:key=>key})';
  if(id==='\0approval-fixture')return `
   import {createElement} from 'react';
   import {createRoot} from 'react-dom/client';
   import {flushSync} from 'react-dom';
   import {WorkerWebsites,ApprovalPage} from '/src/ApprovalPage.tsx';
   const root=createRoot(document.getElementById('root'));
   window.render=(enabled=true,ids=['approval'])=>flushSync(()=>root.render(
    createElement(WorkerWebsites,{enabled,ids,refresh(){}})));
   window.page=()=>flushSync(()=>root.render(createElement(ApprovalPage,{id:'approval',onClose(){}})));
  `;
 }
}],build:{write:false,rollupOptions:{input:'approval-fixture',output:{format:'iife'}}}});
const browser=await chromium.launch({executablePath:process.env.WORKER_PEER_CHROME||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true});
const errors=[];
try{
 for(const mode of ['double','blur','disabled','removed','open','reload','inspect','other','newer','conflict','foreign-page']){
  const probe=await browser.newPage();
  probe.setDefaultTimeout(5000);
  probe.on('pageerror',err=>errors.push(mode+' '+err.message));
  await probe.route('**/*',route=>route.fulfill({contentType:'text/html',body:'<div id="root"></div>'}));
  await probe.goto('https://fixture.invalid/');
  await probe.addScriptTag({content:bundle.output[0].code});
  await probe.evaluate(mode=>{
   const key='caelisbot.url-submit:approval';
   window.calls=0;
   window.waiters=[];
   window.backend=async method=>{
    if(method==='ApprovalPage')return {revision:'original',fields:[],submitLabel:'submit',
     operation:mode==='foreign-page'?{requestId:'different',fingerprint:'other',outcome:'rejected'}:
      mode==='conflict'?{requestId:'old',fingerprint:'original',outcome:'unknown'}:undefined};
    if(method==='ApprovalPageOperation'){
     if(mode==='inspect'&&++window.calls===1)return {requestId:'old',outcome:'unknown',fingerprint:'digest'};
     await new Promise(resolve=>waiters.push(resolve));
     return {requestId:['foreign-page','other'].includes(mode)?'other':'old',outcome:'rejected',fingerprint:'digest'};
    }
    if(method!=='OpenApprovalURL')throw Error('unexpected submission');
    if(++window.calls===1&&mode==='double')document.querySelector('button').dispatchEvent(new MouseEvent('click',{bubbles:true}));
    await new Promise(resolve=>waiters.push(resolve));
    throw Error('remote_native_url_not_reachable');
   };
   if(['reload','inspect','other','newer','conflict','foreign-page'].includes(mode)){
    sessionStorage.setItem(key,'old');window.page();return;
   }
   window.render();
   document.querySelector('button').click();
   if(mode==='blur')window.dispatchEvent(new Event('blur'));
   if(mode==='disabled'){window.render(false);window.render()}
   if(mode==='removed'){window.render(true,[]);window.render()}
  },mode);
  if(mode==='inspect')await probe.getByText('chat.urlPageCheck').click();
  if(mode==='conflict')await probe.getByText('chat.urlPageUnknown').waitFor();
  await probe.waitForFunction(()=>waiters.length>0);
  await probe.evaluate(mode=>{
   if(mode==='newer')sessionStorage.setItem('caelisbot.url-submit:approval','newer');
   for(const release of waiters)release();
  },mode);
  if(['double','blur','disabled','removed','open'].includes(mode)){
   await probe.locator('[data-worker-url-challenge]:enabled').waitFor();
  }else if(['reload','inspect','newer'].includes(mode)){
   await probe.getByText('chat.urlPageRejected').waitFor();
  }else{
   await probe.getByText('chat.urlPageUnknown').waitFor();
  }
  const result=await probe.evaluate(()=>({
   calls,stored:sessionStorage.getItem('caelisbot.url-submit:approval'),dialog:!!document.querySelector('dialog[open]')
  }));
  if(mode==='double'&&result.calls!==1)errors.push('opened twice');
  if(['blur','disabled','removed'].includes(mode)&&result.dialog)errors.push('late dialog after '+mode);
  if(mode==='open'&&!result.dialog)errors.push('missing current dialog');
  const expected=mode==='newer'?'newer':['other','conflict','foreign-page'].includes(mode)?'old':null;
  if(result.stored!==expected)errors.push(mode+' stored '+result.stored);
  await probe.close();
 }
 assert.deepEqual(errors,[]);
 console.log('Worker website admission and receipt recovery passed');
}finally{await browser.close()}
