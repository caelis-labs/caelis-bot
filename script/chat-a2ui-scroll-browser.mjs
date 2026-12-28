// Run after npm run build. Supply CHROME_PATH for another Chromium installation.
// Both compiled entry points run against synthetic data in a disposable profile.
import {preview} from 'vite';
import {exerciseDiagnostics, exerciseRecovery} from './chat-a2ui-recovery-fixture.mjs';
import {execFileSync, spawn} from 'node:child_process';
import {mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {setTimeout as sleep} from 'node:timers/promises';
import {installFixture, exercise, exerciseReceipts, exerciseUpward} from './chat-a2ui-scroll-fixture.mjs';

const chrome = process.env.CHROME_PATH || (process.platform === 'win32' ? 'C:/Program Files/Google/Chrome/Application/chrome.exe' :
 process.platform === 'darwin' ? '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' : 'google-chrome');
const output = resolve('.cache/a2ui-scroll');
mkdirSync(output, {recursive:true});
const server = await preview({configFile:false, root:resolve('frontend'), preview:{host:'127.0.0.1', port:0}, plugins:[{
 name:'synthetic-history', configurePreviewServer(server) {
  server.middlewares.use('/wails/runtime.js', (_, res) => {
   res.setHeader('Content-Type','text/javascript');
   res.end(`export const Call={ByName:(name,...args)=>window.fixtureCall(name.split('.').pop(),args)}, Events={On:()=>()=>{},Emit:()=>{}}, Window={}, System={};`);
  });
 },
}]});
const origin = `http://127.0.0.1:${server.httpServer.address().port}`;
// Each measurement starts a new process and profile so that history, caches,
// drafts and outstanding callbacks from a smaller case cannot affect it.
async function runCase(surface, scenario, count) {
const path = surface === 'desktop' ? '/?surface=context' : '/web.html#/chat';
const profile = mkdtempSync(join(tmpdir(),'caelis-scroll-'));
const browser = spawn(chrome,['--headless=new','--disable-background-networking','--no-first-run','--no-default-browser-check',
 ...(process.platform === 'darwin' ? ['--use-mock-keychain','--password-store=basic'] : []),
 '--disable-component-update','--remote-debugging-port=0',`--user-data-dir=${profile}`,'about:blank'],{stdio:['ignore','ignore','pipe']});
let stderr = '', socket;
browser.stderr.on('data', bytes => stderr += bytes);
browser.on('error', error => stderr += error.message);
try {
 const portFile = join(profile,'DevToolsActivePort');
 // On Windows the file is visible before Chrome releases its write handle.
 let port;
 for (let i=0; i<100 && browser.exitCode === null; i++) {
  try {
   const [number, path] = readFileSync(portFile,'utf8').split('\n');
   if (Number(number) && path) { port=Number(number); break; }
  } catch (error) {
   if (!['ENOENT','EBUSY'].includes(error.code)) throw error;
  }
  await sleep(100);
 }
 if (!port) throw Error('Chrome did not start. '+stderr.slice(0,450));
 const pages = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
 socket = new WebSocket(pages.find(p=>p.type==='page').webSocketDebuggerUrl);
 await new Promise((ok,fail)=>{socket.onopen=ok;socket.onerror=fail;});
 let id = 0;
 const calls = new Map(), errors = [];
 socket.onmessage = ({data}) => {
  const msg = JSON.parse(data);
  if (msg.method==='Runtime.exceptionThrown') errors.push(msg.params.exceptionDetails.exception?.description);
  calls.get(msg.id)?.(msg);
 };
 const call = (method,params={}) => new Promise((ok,fail)=>{
  const key = ++id;
  const timer=setTimeout(()=>fail(Error('Timeout '+method)),45000);
  calls.set(key,msg=>{clearTimeout(timer);calls.delete(key);if(msg.error)fail(Error(msg.error.message));else ok(msg.result);});
  socket.send(JSON.stringify({id:key,method,params}));
 });
 const evaluate = async expression => {
  const r = await call('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true});
  if(r.exceptionDetails)throw Error(r.exceptionDetails.exception?.description ?? r.exceptionDetails.text);
  return r.result.value;
 };
 await call('Page.enable');
 await call('Runtime.enable');
 // Headless pages may set activeElement without dispatching focus events.
 await call('Emulation.setFocusEmulationEnabled',{enabled:true});
 await call('Page.addScriptToEvaluateOnNewDocument',{source:`(${installFixture})()`});
 await call('Emulation.setDeviceMetricsOverride',{width:970,height:780,deviceScaleFactor:1,mobile:false});
 await call('Page.navigate',{url:origin+path});
 for(let i=0;i<100 && !(await evaluate(`location.href===${JSON.stringify(origin+path)} && !!document.querySelector('.chat-scroll')`));i++)await sleep(100);
 if(!(await evaluate(`!!document.querySelector('.chat-scroll')`))) throw Error('Missing History on '+surface+' '+errors.join('\n'));
 const result=await evaluate(`(${scenario})(${JSON.stringify(count)},${JSON.stringify(surface)})`);
 if(errors.length) throw Error(errors.join('\n'));
 if(count) {
  const {data}=await call('Page.captureScreenshot',{format:'png'});
  writeFileSync(join(output,`${surface}-${scenario === exerciseRecovery ? "recovery" : count}.png`),Buffer.from(data,'base64'));
 }
 if (scenario === exerciseRecovery && surface === 'desktop') {
  await call('Page.navigate',{url:origin+'/a2ui-authoring/a2ui-preview.html'});
  for(let i=0;i<100 && !(await evaluate(`!!document.querySelector('input[accept=".a2ui"]')`));i++)await sleep(50);
  await evaluate(`(${exerciseDiagnostics})()`);
  const {data}=await call('Page.captureScreenshot',{format:'png'});
  writeFileSync(join(output,'author-diagnostic.png'),Buffer.from(data,'base64'));
 }
 return result;
} finally {
 if(socket?.readyState===WebSocket.OPEN)socket.send(JSON.stringify({id:0,method:'Browser.close'}));
 socket?.close();
 for(let i=0;i<60 && browser.exitCode===null;i++)await sleep(100);
 if(browser.exitCode===null)browser.kill();
 rmSync(profile,{force:true,recursive:true,maxRetries:10,retryDelay:250});
}
}

try {
 if (process.argv.includes('--recovery')) {
  const file = 'script/fixtures/a2ui/list-detail.a2ui';
  const {fragment} = JSON.parse(execFileSync(process.execPath,['frontend/dist/a2ui-authoring/a2ui-check.mjs',file]));
  const sample = {source:readFileSync(file,'utf8'),fragment};
  for (const surface of ['desktop','web']) console.log(await runCase(surface,exerciseRecovery,sample));
 } else {
  const results = [];
  for(const surface of ['desktop','web']) {
   console.log(surface, 'upward:',await runCase(surface,exerciseUpward));
   for(const count of [20,100]) {
    const result = await runCase(surface, exercise, count);
    console.log(JSON.stringify(result.summary));
    results.push(result);
    writeFileSync(join(output,'frames.json'),JSON.stringify(results,null,2));
   }
  }
  const failures=results.flatMap(({summary})=>summary.failures.map(issue=>`${summary.surface}/${summary.count} ${issue}`));
  if(failures.length) throw Error(failures.join('\n'));
  console.log('Form replay:',await runCase('desktop',exerciseReceipts));
 }
 console.log('PASS',output);
} finally {
 await server.close();
}
