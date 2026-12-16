import {build} from 'vite';
import {createServer} from 'node:http';
import {readFileSync, mkdirSync} from 'node:fs';
import assert from 'node:assert/strict';
const {chromium,webkit}=await import(process.env.WORKER_PEER_PLAYWRIGHT_MODULE || 'playwright');
const output='output/playwright/mermaid';
mkdirSync(output,{recursive:true});
const {output:files}=await build({configFile:false,base:'./',logLevel:'error',build:{write:false,rollupOptions:{input:'script/mermaid-fixture.tsx'}}});
const entry=files.find(f=>f.isEntry);
const css=[...entry.viteMetadata.importedCss][0];
const csp=readFileSync('internal/websurface/server.go','utf8').match(/"Content-Security-Policy", "([^"]+)"/)[1];
const server=createServer((req,res)=>{
 const file=files.find(f=>'/'+f.fileName===req.url);
 if(req.url==='/' || req.url==='/web'){
  if (req.url==='/web') res.setHeader('Content-Security-Policy',csp);
  res.end(`<!doctype html><link rel="stylesheet" href="/${css}"><main style="padding:16px;background:var(--caelis-chat)"></main><script type="module" src="/${entry.fileName}"></script>`);
 } else if(file){
  res.setHeader('Content-Type',req.url.endsWith('.css')?'text/css':'text/javascript');
  res.end(file.code??file.source);
 } else res.writeHead(404).end();
});
await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
const fence=s=>'~~~mermaid\n'+s+'\n~~~';
const sequence=fence('sequenceDiagram\nparticipant A as 用户\nparticipant B as Bot\nparticipant C as Worker\nA->>B: 分析日志\nB->>C: 分派任务\nloop 逐段处理\nC-->>B: 进度\nend\nB-->>A: 汇总结果');
const architecture=fence('architecture-beta\ngroup api(cloud)[Services]\nservice db(database)[Store] in api\nservice app(server)[Bot] in api\nservice disk(disk)[Files] in api\ndb:R -- L:app\napp:R -- L:disk');
const flow=fence('flowchart LR\nA[接收] --> B{有效？}\nB -->|是| C[处理]\nB -->|否| D[修订]\nD --> B\nC --> E{完成？}\nE -->|否| C\nE -->|是| F[归档]');
try {
 for(const [engine,path] of [[chromium,'/web'],[webkit,'/'],[webkit,'/web']]){
  const browser=await engine.launch();
  try {
   const page=await browser.newPage({viewport:{width:800,height:820}});
   page.setDefaultTimeout(9500);
   const requests=[];
   page.on('request',r=>requests.push(r.url()));
   page.on('console',m=>{if(m.type()==='error')console.log(m.text().slice(0,200))});
   page.on('pageerror',e=>console.log(e.message.slice(0,200)));
   await page.goto('http://127.0.0.1:'+server.address().port+path);
   const show=text=>page.evaluate(text=>window.show(text),text);
   const image=page.locator('.mermaid-scroll img');
   const ready=()=>page.evaluate(async()=>{
    const find=()=>document.querySelector('.mermaid-scroll img');
    const img=find()??await new Promise((resolve,reject)=>{
     const timer=setTimeout(()=>reject(Error('image unavailable')),8500);
     const observer=new MutationObserver(()=>{
      if(!find())return;
      clearTimeout(timer);
      observer.disconnect();
      resolve(find());
     });
     observer.observe(document.body,{childList:true,subtree:true});
    });
    await img.decode();
    return performance.now();
   });
   const shot=name=>page.locator('main').screenshot({path:output+'/'+engine.name()+'-'+name+'.png'});
   await show('Hello\n\n~~~js\nconst x=1\n~~~\n\n'+sequence.slice(0,-3));
   await page.locator('pre').nth(1).waitFor();
   assert(!requests.some(url=>/mermaid(?!-fixture)/i.test(url)));
   console.log(engine.name(),path,'initial ms',await page.evaluate(()=>performance.now()));
   if(engine===webkit && path==='/web'){
    // WebKit inherits script-src self in srcdoc with an opaque origin.
    await show(sequence);
    await page.locator('iframe').waitFor({state:'attached'});
    await page.waitForFunction(()=>!document.querySelector('iframe')||document.querySelector('.mermaid-scroll img'));
    if(!await image.count()){
     assert.equal(await page.locator('pre').textContent(),sequence.slice(11,-3));
     console.log('WebKit web CSP fallback verified');
     continue;
    }
   }
   for(const [name,text] of Object.entries({first:sequence,repeat:sequence,architecture,flow,history:sequence})){
    await show('Hello');
    await image.waitFor({state:'detached'});
    const start=await page.evaluate(text=>{const start=performance.now();window.show(text);return start},text);
    console.log(name,Math.round(await ready()-start));
    if(name==='repeat'||name==='history')continue;
    await shot(name);
    const previous=await image.getAttribute('src');
    await page.setViewportSize({width:340,height:820});
    await page.evaluate(()=>document.documentElement.dataset.mode='dark');
    await page.waitForFunction(prev=>document.querySelector('.mermaid-scroll img')?.src!==prev,previous);
    await ready();
    await shot(name+'-dark');
    await page.locator('header button').click();
    await page.locator('[data-actual=true]').waitFor();
    await shot(name+'-actual');
    await page.locator('summary').click();
    assert.equal(await page.locator('pre').textContent(),text.slice(11,-3));
    await page.setViewportSize({width:800,height:820});
    await page.evaluate(()=>document.documentElement.dataset.mode='light');
   }
   const long=fence('flowchart TD\n'+Array.from({length:24},(_,i)=>'A'+i+' --> A'+(i+1)).join('\n'));
   await show('Hello');
   await image.waitFor({state:'detached'});
   await show(long);
   await ready();
   const scroll=page.locator('.mermaid-scroll');
   assert(await scroll.evaluate(el=>el.scrollHeight<=el.clientHeight));
   await shot('long');
   await page.locator('header button').click();
   assert(await scroll.evaluate(el=>el.scrollHeight>el.clientHeight));
   await shot('long-actual');
   const invalid=fence('flowchart TD\nA[broken');
   await page.evaluate(()=>window.addEventListener('message',e=>{if(e.data?.id && !e.data.svg)window.renderRejected=true}));
   await show(invalid);
   await page.waitForFunction(()=>window.renderRejected);
   assert.equal(await page.locator('main').textContent().then(value=>value.trim()),'flowchart TD\nA[broken');
   assert(requests.every(url=>url.startsWith('http://127.0.0.1:')||url.startsWith('data:')));
  } finally {await browser.close()}
 }
} finally {server.close()}
