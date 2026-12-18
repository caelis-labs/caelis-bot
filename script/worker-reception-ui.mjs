// Real settings controls, synthetic native transport, ephemeral browser profile.
import assert from 'node:assert/strict';
import {createServer} from 'vite';
import {pathToFileURL} from 'node:url';
import {fixtureRuntime} from './desktop-settings-fixture.mjs';
const {chromium}=await import(pathToFileURL(process.env.WORKER_PEER_PLAYWRIGHT_MODULE).href);
const server=await createServer({server:{port:0,hmr:false},plugins:[{name:'fixture',configureServer(s){
 s.middlewares.use((q,r,n)=>{
  if(q.url?.split('?')[0]!=='/wails/runtime.js')return n();
  r.setHeader('Content-Type','application/javascript');
  r.end(fixtureRuntime);
 });
}}]});
let browser;
try {
 await server.listen();
 browser=await chromium.launch({executablePath:process.env.WORKER_PEER_CHROME||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true});
 for(const width of [620,1040]){
  const probe=await browser.newPage({viewport:{width,height:720}});
  const errors=[];
  probe.on('pageerror',err=>errors.push(err.message));
  // Give Vite's first dependency build its own navigation budget. Keep
  // the shorter timeout for control changes after the page is mounted.
  await probe.goto(server.resolvedUrls.local[0]+'desktop-settings-preview.html?surface=settings&section=machines&machines=empty');
  const reception=probe.getByRole('switch',{name:'接收远程 Worker 请求'});
  await reception.waitFor();
  probe.setDefaultTimeout(8000);
  assert.equal(await reception.isChecked(),false);
  await reception.check();
  await probe.locator('#worker-reception:checked:enabled').waitFor();
  await probe.evaluate(()=>window.fixtureReceptionFailure=true);
  await reception.click();
  await probe.getByText('未能确认更改，请刷新后核对开关状态。').waitFor();
  assert.ok(await reception.isChecked());
  assert.equal(await probe.getByText('fixture private details').count(),0);
  await probe.evaluate(()=>window.fixtureReceptionFailure=false);
  await reception.click();
  await probe.locator('#worker-reception:not(:checked):enabled').waitFor();
  assert.equal(await probe.getByRole('alert').count(),0);
  assert.equal(await probe.evaluate(()=>fixtureCalls.filter(x=>x==='SetWorkerReception').length),3);
  assert.ok(await probe.locator('.remote-add').isEnabled());
  assert.ok(await reception.evaluate(el=>el.getBoundingClientRect().right<=innerWidth));
  assert.deepEqual(errors,[]);
  await probe.close();
  console.log('Worker reception passed at',width);
 }
}finally{await browser?.close();await server.close()}
