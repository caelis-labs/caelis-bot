// Real desktop/web renderers with synthetic drafts, snapshots and file handles.
// Usage: AMBIENT_PLAYWRIGHT_MODULE=/path/to/playwright/index.mjs node script/ambient-placeholder-browser.mjs
import assert from 'node:assert/strict';
import { mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { createServer } from 'vite';

const modulePath = process.env.AMBIENT_PLAYWRIGHT_MODULE;
if (!modulePath) throw Error('Set AMBIENT_PLAYWRIGHT_MODULE to a local Playwright index.mjs');
const playwright = await import(pathToFileURL(modulePath).href);
const directory = 'output/playwright/ambient-placeholder';
mkdirSync(directory, { recursive:true });
const runtime = `
export const Call = { ByName: (name, ...args) => window.fixtureCall(name.split('.').pop(),args) };
export const Events = { On: () => () => {}, Emit: () => {} };
export const Window = {};
export const System = {};
`;
const server = await createServer({
 root: resolve('frontend'), configFile: resolve('vite.config.ts'),
 cacheDir: resolve('.cache/ambient-placeholder-vite'),
 server: { host:'127.0.0.1',port:0,hmr:false },
 plugins: [{ name:'ambient-placeholder-fixture',
  resolveId(id) { if (id==='ambient-fixture-root') return '\0'+id; },
  load(id) { if (id==='\0ambient-fixture-root') return "export {createRoot} from 'react-dom/client'; export {createElement,StrictMode} from 'react';"; },
  configureServer(server) {
  server.middlewares.use((req,res,next) => {
   if (req.url?.split('?')[0] !== '/wails/runtime.js') return next();
   res.setHeader('Content-Type','text/javascript'); res.end(runtime);
  });
 } }],
});
await server.listen();
const origin = `http://127.0.0.1:${server.httpServer.address().port}`;

async function verify(engine, web) {
 const browser = await playwright[engine].launch();
 const page = await browser.newPage({ viewport:{width: 760,height: 640}, timezoneId:'Asia/Shanghai', colorScheme:web?'dark':'light' });
 const label = `${engine}-${web?'web':'desktop-renderer'}`;
 page.setDefaultTimeout(10_000);
 const errors = [];
 page.on('pageerror', error => errors.push(error.message));
 let draft = { revision:1, text:'', referenceIds:[], referencePositions:[], notice:'' };
 let files = [];
 const removeFile = id => {
  files=files.filter(file=>file.id!==id);
  return files;
 };
 const submitted = [];
 let state = { revision:1, processEpoch:'fixture',connection:'ready',phase:'idle',currentTurn:'',
  canSend:true,canSteer:false,canInterrupt:false,maintenance:'',items:[],approvals:[],reviews:[],references:[],
  botStatus:'',message:'',lastReceipt:{id:'',outcome:'',message:''} };
 const snapshot = () => ({ changed:true, snapshot:structuredClone(state) });
 const save = value => { draft={ ...value, revision:draft.revision+1, notice:'' }; return draft; };
 const submit = value => {
  submitted.push(value);
  draft={ revision:draft.revision+1, text:'', referenceIds:[], referencePositions:[], notice:'' };
  files=[];
  const receipt={id:value.id,outcome:'accepted',message:''};
  state={...state,revision:state.revision+1,lastReceipt:receipt};
  return receipt;
 };
 const language={preference:'zh-CN',locale:'zh-CN',revision:1};
 const appearance={revision:1,selection:{character:'builtin:caelis',avatar:'follow'},model:'',avatar:'',key:'builtin:caelis'};
 const display={mode:web?'dark':'light',theme:'default',revision:1};
 await page.addInitScript(() => {
  const RealDate=Date, realTimeout=window.setTimeout.bind(window), realClear=window.clearTimeout.bind(window);
  const realIntl=Intl.DateTimeFormat;
  let next=-1, date='2025-01-28T00:00:00Z', zone='Asia/Shanghai', hidden=false, random=0;
  window.EventSource=class extends EventTarget { close() {} };
  window.Date=class extends RealDate { constructor(...args){super(...(args.length?args:[date]));} };
  Intl.DateTimeFormat=new Proxy(realIntl,{apply(Target, self, args) {
   return args.length?Reflect.apply(Target,self,args):new Target('en',{timeZone:zone});
  }});
  Math.random=()=>random;
  Object.defineProperty(document,'hidden',{get:()=>hidden});
  const timers=new Map();
  window.setTimeout=(callback,ms,...args)=>{
   if(ms<8000||ms>12000)return realTimeout(callback,ms,...args);
   const id=next--;timers.set(id,{callback,ms,args});return id;
  };
  window.clearTimeout=id=>id<0?timers.delete(id):realClear(id);
  window.ambientFixture={
   timers:()=>Array.from(timers.values(),item=>item.ms),
   fire:()=>{const [id,{callback,args}]=timers.entries().next().value;timers.delete(id);callback(...args);},
   clock:(value,timeZone,choice=0)=>{date=value;zone=timeZone;random=choice;},
   hidden:value=>{hidden=value;document.dispatchEvent(new Event('visibilitychange'));},
  };
 });
 if (web) {
  await page.route('**/api/v1/**', async route => {
   const path=new URL(route.request().url()).pathname;
   const json=value=>route.fulfill({json:{value}});
   const args=()=>route.request().postDataJSON().args;
   switch(path) {
    case '/api/v1/bootstrap': return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-ambient',capabilities:{}}});
    case '/api/v1/composer/claim': return route.fulfill({json:{editing:true,epoch:'fixture'}});
    case '/api/v1/connections/setup-overview': return json({hasRuntimeChoice:true});
    case '/api/v1/preferences/language-preferences': return json(language);
    case '/api/v1/preferences/appearance': return json(appearance);
    case '/api/v1/preferences/display-preferences': return json(display);
    case '/api/v1/conversation/draft': return json(draft);
    case '/api/v1/conversation/save-draft': return json(save(args()[0]));
    case '/api/v1/conversation/submit': return json(submit(args()[0]));
    case '/api/v1/conversation/chat-snapshot': return json(snapshot());
    case '/api/v1/conversation/composer-snapshot': return json(state);
    case '/api/v1/files/draft-files': return json(files);
    case '/api/v1/files/remove-file': return json(removeFile(args()[0]));
    case '/api/v1/plugins/plugins': return json({items:[]});
    case '/api/v1/tasks/worker-list': return json([]);
    default:return json({});
   }
  });
 } else {
  await page.exposeFunction('fixtureCall',(method,args)=>{
   switch(method) {
    case 'HistoryVisible': return true;
    case 'LanguagePreferences': return language;
    case 'Appearance': return appearance;
    case 'DisplayPreferences': return display;
    case 'Draft': return draft;
    case 'SaveDraft': return save(args[0]);
    case 'Submit': return submit(args[0]);
    case 'LocalChatSnapshot': return snapshot();
    case 'Snapshot': return state;
    case 'DraftFiles': return files;
    case 'RemoveFile': return removeFile(args[0]);
    case 'Plugins': return {items:[]};
    case 'NativePlugins': case 'WorkerList': return [];
    default:return null;
   }
  });
 }
 try {
  await page.goto(web?`${origin}/web.html#/chat`:`${origin}/?surface=history`);
  const editor=page.locator('.composer-editor'), placeholder=page.locator('.composer-placeholder');
  await editor.locator('xpath=self::*[@contenteditable="true"]').waitFor();
  const timers=()=>page.evaluate(()=>ambientFixture.timers());
  const waitTimers=count=>page.waitForFunction(n=>ambientFixture.timers().length===n,count);
  const blur=()=>editor.evaluate(el=>el.blur());
  const caption=()=>placeholder.textContent();
  const fire=()=>page.evaluate(()=>ambientFixture.fire());
  const textIs=async text=>{
   try { await page.waitForFunction(value=>document.querySelector('.composer-placeholder')?.textContent===value,text); }
   catch (error) {
    const observed=await page.evaluate(()=>({text:document.querySelector('.composer-placeholder')?.textContent,
     focused:document.activeElement?.className,timers:ambientFixture.timers(),hidden:document.hidden}));
    throw new Error(`${label} expected ${text}: ${JSON.stringify(observed)}`,{cause:error});
   }
  };
  const noHint=()=>placeholder.waitFor({state:'detached'});
  const capture=name=>page.screenshot({path:`${directory}/${label}-${name}.png`,animations:'disabled'});
  await blur();
  await textIs('除夕快乐，今天就少忙一点吧。');
  assert.deepEqual(await timers(),[8000]);
  const name=await editor.getAttribute('aria-label');
  const geometry=()=>page.evaluate(()=>Object.fromEntries(['.composer-editor','.compose-area .send','.compose-area .add','.composer-placeholder'].map(selector=>{
   const {x,y,width,height}=document.querySelector(selector).getBoundingClientRect();
   return [selector,[x,y,width,height]];
  })));
  await page.waitForFunction(()=>{
   for(let parent=document.querySelector('.compose-area');parent;parent=parent.parentElement)
    if(parent.getAnimations().some(animation=>animation.playState==='running'))return false;
   return true;
  });
  const before=await geometry();
  assert.deepEqual(before['.composer-editor'],before['.composer-placeholder'],'overlay aligns to the editor');
  assert.equal(await placeholder.getAttribute('aria-hidden'),'true');
  await capture('idle-first');
  await fire();
  await textIs('早上好，今天有什么计划？');
  const transition=await placeholder.locator('span').evaluate(el=>getComputedStyle(el).animationDuration);
  assert.equal(transition,'0.225s');
  await page.waitForFunction(()=>document.querySelector('.composer-placeholder span').getAnimations().length===0);
  assert.deepEqual(await geometry(),before,'rotation must not change editor or control geometry');
  assert.equal(await editor.getAttribute('aria-label'),name);
  await capture('idle-rotated');
  await editor.click({position:{x:120,y:12}});
  await waitTimers(0);
  assert.equal(await caption(),'早上好，今天有什么计划？');
  assert.equal(await editor.evaluate(el=>el.contains(document.querySelector('.composer-placeholder'))),false);
  assert.equal(await editor.evaluate(el=>el.textContent),'');
  await capture('focused');
  await page.keyboard.insertText('合成草稿');
  await noHint();
  await editor.press('Shift+Enter');
  await page.keyboard.insertText('第二行');
  assert.equal(await editor.evaluate(async el=>(await import('/src/composer-document.ts')).readComposer(el).text),'合成草稿\n第二行');
  await blur(); await waitTimers(0);
  await editor.fill('');
  await waitTimers(0);
  await editor.evaluate(el=>el.dispatchEvent(new CompositionEvent('compositionstart',{bubbles:true})));
  await noHint();
  const retained=await editor.evaluate(el=>{
   el.textContent='ni';
   const marked=el.firstChild;
   el.dispatchEvent(new InputEvent('input',{bubbles:true,isComposing:true,inputType:'insertCompositionText'}));
   return el.firstChild===marked;
  });
  assert.equal(retained,true,'IME preedit survives React placeholder updates');
  await editor.evaluate(el=>{
   el.textContent='';
   el.dispatchEvent(new CompositionEvent('compositionend',{bubbles:true}));
  });
  await placeholder.waitFor();
  await blur(); await waitTimers(1);
  // Observe the fixture revision through the visible chat before advancing.
  const observe=async (id, terms)=>{
   state={...state,...terms,revision:state.revision+1,
    items:[{id,kind:'assistant',status:'completed',text:'Synthetic runtime observation',artifacts:[]}]};
   await page.locator(`[data-message-id="${id}"]`).waitFor();
  };
  const attach=async()=>{
   files=[{id:'docs',name:'Synthetic.txt',size:21,type:'text/plain',image:false,unavailable:false}];
   await page.evaluate(()=>dispatchEvent(new CustomEvent('files-changed',{detail:{added:1}})));
   await page.locator('.composer-context .attachments').waitFor();
  };
  const removeAttachment=async()=>{
   await page.getByRole('button',{name:'移除 Synthetic.txt'}).click();
   await page.locator('.composer-context .attachments').waitFor({state:'detached'});
  };
  const quote=async()=>{
   await page.locator('[data-message-id="source"] .message').click({button:'right'});
   await page.getByRole('menuitem',{name:'引用'}).click();
   await page.locator('.composer-quote').waitFor();
  };
  const removeQuote=async()=>{
   await page.getByRole('button',{name:'取消引用'}).click();
   await page.locator('.composer-quote').waitFor({state:'detached'});
  };
  const editorName=web?'发给 Caelis':'写下想法';
  const checkBlank=async (scenario,canSend)=>{
   assert.deepEqual(await placeholder.allTextContents(),[],`${label} ${scenario}`);
   await editor.fill('合成草稿');
   await editor.fill('');
   await page.locator('.composer-editor[data-empty="true"]').waitFor();
   assert.deepEqual(await placeholder.allTextContents(),[],`${label} ${scenario} after clearing`);
   await blur();
   await capture(scenario);
   assert.deepEqual(await placeholder.allTextContents(),[],`${label} ${scenario} after blur`);
   assert.equal(await page.locator('.compose-area .send').isEnabled(),canSend);
   assert.equal(await editor.getAttribute('aria-label'),editorName);
   assert.deepEqual(await timers(),[]);
  };
  await page.setViewportSize({width:460,height:520});
  await page.getByRole('textbox',{name:editorName,exact:true}).waitFor();
  await observe('source',{});
  const previousHint=await caption();
  await attach();
  await capture('attachment');
  await checkBlank('attachment-cleared',true);
  await quote();
  await checkBlank('attachment-and-quote',true);
  await removeAttachment();
  await checkBlank('quote',false);
  await removeQuote();
  await textIs(previousHint);
  await blur(); await waitTimers(1);
  await quote();
  await noHint();
  await attach();
  await removeQuote();
  await checkBlank('quote-removed',true);
  await observe('steering',{phase:'working',canSend:false,canSteer:true});
  await textIs('补充说明…');
  await capture('steering');
  await observe('idle',{phase:'idle',canSend:true,canSteer:false});
  await noHint();
  await removeAttachment();
  await textIs(previousHint);
  await blur(); await waitTimers(1);
  await capture('context-removed');
  await attach();
  await editor.fill('发送测试');
  await editor.press('Enter');
  await page.waitForFunction(()=>!document.querySelector('.attachments') &&
   document.querySelector('.composer-editor[contenteditable=true]')?.textContent==='');
  assert.equal(submitted.length,1);
  assert.equal(submitted[0].text,'发送测试');
  assert.deepEqual(submitted[0].fileIds,['docs']);
  await blur(); await waitTimers(1);
  const visible=await caption();
  await page.evaluate(()=>ambientFixture.hidden(true));
  await waitTimers(0); assert.equal(await caption(),visible);
  await page.evaluate(()=>{ambientFixture.clock('2025-01-28T16:01:00Z','Asia/Shanghai');ambientFixture.hidden(false);});
  await textIs('新春快乐，新的一年也请多指教。');
  await waitTimers(1);
  await page.evaluate(()=>dispatchEvent(new PageTransitionEvent('pagehide')));
  await waitTimers(0);
  await page.evaluate(()=>dispatchEvent(new PageTransitionEvent('pageshow',{persisted:true})));
  await waitTimers(1);
  await page.evaluate(()=>dispatchEvent(new CustomEvent('language-changed',{detail:{preference:'en',locale:'en',revision:2}})));
  await textIs('Still up at this hour?');
  assert.notEqual(await editor.getAttribute('aria-label'),name);
  await page.evaluate(()=>{ambientFixture.clock('2025-01-28T17:01:00Z','America/Los_Angeles');dispatchEvent(new Event('focus'));});
  await textIs('What can I help with?');
  await page.emulateMedia({ reducedMotion:'reduce' });
  await fire();
  await textIs('Where should we start today?');
  assert.equal(await placeholder.locator('span').evaluate(el=>getComputedStyle(el).animationName),'none');
  await page.setViewportSize({width:320,height:620});
  const clip=await placeholder.locator('span').evaluate(el=>({overflow:getComputedStyle(el).textOverflow,whiteSpace:getComputedStyle(el).whiteSpace,
   documentWidth:document.documentElement.scrollWidth,viewport:innerWidth,hit:document.elementFromPoint(el.getBoundingClientRect().x+1,el.getBoundingClientRect().y+7)?.className}));
  assert.equal(clip.overflow,'ellipsis'); assert.equal(clip.whiteSpace,'nowrap');
  assert.equal(clip.documentWidth,clip.viewport); assert.equal(clip.hit,'composer-editor');
  await capture('narrow');

  await page.evaluate(()=>ambientFixture.clock('2025-01-28T17:01:00Z','America/Los_Angeles',.6));
  await observe('running-worker',{workerStatuses:{one:'running'}});
  await fire();
  await textIs('I’m still working. You can send me something new.');
  await observe('missing-worker',{workerStatuses:{}});
  assert.notEqual(await caption(),'I’m still working. You can send me something new.');

  await page.evaluate(()=>{ambientFixture.clock('2025-01-28T16:01:00Z','Invalid/time-zone');dispatchEvent(new Event('focus'));});
  await textIs(web?'Message Caelis':'Write a message…');
  await page.evaluate(()=>dispatchEvent(new Event('history-close')));
  await waitTimers(0);
  await page.evaluate(async()=>{
   const [{createRoot,createElement,StrictMode},{ComposerPlaceholder}]=await Promise.all([
    import('/@id/__x00__ambient-fixture-root'),import('/src/ComposerPlaceholder.tsx'),
   ]);
   ambientFixture.clock('2025-01-28T17:01:00Z','America/Los_Angeles');
   const root=createRoot(document.createElement('div'));
   root.render(createElement(StrictMode,null,createElement(ComposerPlaceholder,{active:true,visible:true,rotate:true,
    focused:false,fallback:'Synthetic fallback',task:{active:false,completedUntil:0}})));
   window.unmountAmbient=()=>root.unmount();
  });
  await waitTimers(1);
  await page.evaluate(()=>window.unmountAmbient());
  await waitTimers(0);
  draft={...draft,pendingSend:true,receiptPending:true};
  state={...state,workerStatuses:{one:'running'},revision:state.revision+1};
  await page.reload();
  await editor.locator('xpath=self::*[@contenteditable="true"]').waitFor();
  await blur();
  await textIs(web?'发给 Caelis':'写下想法…');
  assert.deepEqual(await timers(),[],'pending original receipt must keep the placeholder static');
  assert.deepEqual(errors,[]);
  return label;
 } finally { await browser.close(); }
}

try {
 const testCases = (process.env.AMBIENT_BROWSERS ?? 'chromium,webkit').split(',').flatMap(engine=>[true,false].map(web=>[engine,web]));
 const results=await Promise.allSettled(testCases.map(args=>verify(...args)));
 for(const result of results) console.log(result.status==='fulfilled'?`PASS ${result.value}`:result.reason);
 if(results.some(result=>result.status==='rejected')) process.exitCode=1;
} finally { await server.close(); }
