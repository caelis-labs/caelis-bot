// Run after npm run build. Supply CHROME_PATH for another Chromium installation.
// Both compiled entry points run against synthetic data in a disposable profile.
import {preview} from 'vite';
import {spawn} from 'node:child_process';
import {existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {setTimeout as sleep} from 'node:timers/promises';
import {installFixture, exercise} from './chat-a2ui-scroll-fixture.mjs';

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
const profile = mkdtempSync(join(tmpdir(),'caelis-scroll-'));
const browser = spawn(chrome,['--headless=new','--disable-background-networking','--no-first-run','--no-default-browser-check',
 '--disable-component-update','--remote-debugging-port=0',`--user-data-dir=${profile}`,'about:blank'],{stdio:['ignore','ignore','pipe']});
let stderr = '', socket;
browser.stderr.on('data', bytes => stderr += bytes);
browser.on('error', error => stderr += error.message);
try {
 const portFile = join(profile,'DevToolsActivePort');
 for (let i=0; i<100 && !existsSync(portFile) && browser.exitCode === null; i++) await sleep(100);
 if (!existsSync(portFile)) throw Error('Chrome did not start. '+stderr.slice(0,450));
 const port = Number(readFileSync(portFile,'utf8').split('\n')[0]);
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
 const results = [];
 for(const [surface,path] of [['desktop','/?surface=context'],['web','/web.html#/chat']]) {
  await call('Page.navigate',{url:origin+path});
  for(let i=0;i<100 && !(await evaluate(`location.href===${JSON.stringify(origin+path)} && !!document.querySelector('.chat-scroll')`));i++)await sleep(100);
  if(!(await evaluate(`!!document.querySelector('.chat-scroll')`))) throw Error('Missing History on '+surface+' '+errors.join('\n'));
  for(const count of [20,100]) {
   const result=await evaluate(`(${exercise})(${count},${JSON.stringify(surface)})`);
   console.log(JSON.stringify(result.summary));
   results.push(result);
   writeFileSync(join(output,'frames.json'),JSON.stringify(results,null,2));
   const {data}=await call('Page.captureScreenshot',{format:'png'});
   writeFileSync(join(output,`${surface}-${count}.png`),Buffer.from(data,'base64'));
  }
 }
 if(errors.length) throw Error(errors.join('\n'));
 const failures=results.flatMap(({summary})=>summary.failures.map(issue=>`${summary.surface}/${summary.count} ${issue}`));
 if(failures.length) throw Error(failures.join('\n'));
 console.log('PASS',output);
} finally {
 if(socket?.readyState===WebSocket.OPEN)socket.send(JSON.stringify({id:0,method:'Browser.close'}));
 socket?.close();
 await server.close();
 for(let i=0;i<60 && browser.exitCode===null;i++)await sleep(100);
 if(browser.exitCode===null)browser.kill();
 rmSync(profile,{force:true,recursive:true,maxRetries:10,retryDelay:250});
}
