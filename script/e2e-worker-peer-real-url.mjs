// Actual A/B Apps, HTTP, React and installed Codex. Only model/MCP are controlled.
import assert from 'node:assert/strict';
import {spawn,execFileSync} from 'node:child_process';
import {mkdtemp,mkdir,writeFile,readFile,readdir,rm,realpath,stat,symlink,readlink,unlink} from 'node:fs/promises';
import {resolve,join,dirname} from 'node:path';
import {pathToFileURL} from 'node:url';
import {createHash} from 'node:crypto';
import {host} from './worker-peer-url-contract.mjs';
import {faultRelay} from './worker-peer-e2e-relay.mjs';
const repo=resolve(import.meta.dirname,'..'),binary=await realpath(process.env.CAELIS_BOT_TEST_CODEX);
assert.ok(['darwin','linux'].includes(process.platform),'real URL acceptance currently supports macOS/Linux headless hosts; no Windows GUI claim');
const {chromium}=await import(pathToFileURL(resolve(process.env.WORKER_PEER_PLAYWRIGHT_MODULE)).href);
// macOS TMPDIR plus CODEX_HOME/app-server-control/app-server-control.sock
// can exceed sockaddr_un. mkdtemp still gives this run its own 0700 root.
const root=await realpath(await mkdtemp('/tmp/bot-url-')),artifacts=resolve(repo,'output/playwright','worker-peer-real-url-'+Date.now());await mkdir(artifacts,{recursive:true});
const helperEnv={PATH:process.env.PATH,HOME:root,CODEX_HOME:root,TMPDIR:root,LANG:'en_US.UTF-8'};
const version=execFileSync(binary,['--version'],{env:helperEnv,encoding:'utf8'}).trim();assert.match(version,/^codex-cli /,'real Codex required');
const evidence={sha:execFileSync('git',['rev-parse','HEAD'],{cwd:repo,encoding:'utf8'}).trim(),sourceTree:process.env.WORKER_PEER_SOURCE_TREE||execFileSync('git',['rev-parse','HEAD^{tree}'],{cwd:repo,encoding:'utf8'}).trim(),worktreeDirty:!!execFileSync('git',['status','--porcelain','--untracked-files=normal'],{cwd:repo,encoding:'utf8'}).trim(),platform:process.platform,arch:process.arch,level:'actual isolated A/B App + HTTP/React + real installed Codex; mock model/MCP, no user account or third-party OAuth',native:{version,sha256:createHash('sha256').update(await readFile(binary)).digest('hex')},steps:[],cases:{}};
const children=[],apps=[],ownedSockets=new Set();let mock,browser,relay,a,b;
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
async function until(label,fn,ms=30000){const end=Date.now()+ms;let last;while(Date.now()<end){try{const v=await fn();if(v)return v}catch(e){last=e}await sleep(100)}throw new Error(label+': '+(last?.message??'timed out'))}
async function stop(p){if(p.exitCode!==null||p.signalCode!==null)return;p.kill('SIGTERM');await until('owned process exit',()=>p.exitCode!==null||p.signalCode!==null,10000).catch(async()=>{p.kill('SIGKILL');await until('owned forced process exit',()=>p.exitCode!==null||p.signalCode!==null,5000)})}
async function state(){return await (await fetch(mock.url+'/state')).json()}
async function control(path,data){const r=await fetch(mock.url+path,{method:'POST',body:JSON.stringify(data)});assert.equal(r.status,200);return r.json()}
async function launch(name){
 const data=join(root,name),home=join(data,'home'),codexHome=join(data,'codex-home');await mkdir(codexHome,{recursive:true,mode:0o700});await mkdir(home,{mode:0o700});
 const json=(n,v)=>writeFile(join(data,n),JSON.stringify(v),{mode:0o600});
 await json('runtime.json',{version:1,runtime:'codex',cliPath:binary});await mkdir(join(data,'runtime-profiles'),{mode:0o700});
 await writeFile(join(data,'runtime-profiles/caelis.json'),JSON.stringify({version:1,runtime:'caelis',cliPath:join(data,'absent-caelis'),caelisStore:join(data,'empty-caelis-store')}),{mode:0o600});
 await json('execution.json',{model:'mock-url-model',effort:'medium',serviceTier:'',approvalMode:name==='A'?'ask':'auto'});
 const catalog=join(codexHome,'mock-models.json');
 // Native custom-provider catalog metadata, consumed by the real model/list.
 // This is not a mock of any Bot or Codex product API.
 await writeFile(catalog,JSON.stringify({models:[{slug:'mock-url-model',display_name:'Isolated URL model',description:'Controlled local responses',default_reasoning_level:'medium',supported_reasoning_levels:[{effort:'medium',description:'Synthetic'}],shell_type:'disabled',visibility:'list',supported_in_api:true,priority:0,support_verbosity:false,truncation_policy:{mode:'tokens',limit:10000},experimental_supported_tools:[],base_instructions:'Use the provided isolated MCP tool. This is a synthetic account-free acceptance test.'}]}),{mode:0o600});
 let config=`model_catalog_json = "${catalog}"\nmodel = "mock-url-model"\nmodel_provider = "isolated_url_model"\n[model_providers.isolated_url_model]\nname = "Isolated model"\nbase_url = "${mock.url}/${name}/v1"\nwire_api = "responses"\nrequires_openai_auth = false\nrequest_max_retries = 0\nstream_max_retries = 0\nsupports_websockets = false\n`;
 if(name==='B')config+=`[mcp_servers.isolated_url_mock]\ncommand = "${process.env.WORKER_PEER_PYTHON||'/usr/bin/python3'}"\nargs = ${JSON.stringify(['-u',join(repo,'internal/workerurl/testdata/native_url_mcp.py'),'--mcp',mock.url])}\nstartup_timeout_sec = 10\ntool_timeout_sec = 60\ndefault_tools_approval_mode = "approve"\n`;
 await writeFile(join(codexHome,'config.toml'),config,{mode:0o600});
 // Deliberate allowlist: never inherit user tokens, login/MCP configuration or auth env.
 const env={...helperEnv,HOME:home,CODEX_HOME:codexHome,CODEX_BIN:binary,CAELIS_CODEX_SOCKET:''};
 const child=spawn(join(repo,'.cache/worker-peer-e2e/bin/real-url-bot'),['serve','--data-dir',data,'--listen','127.0.0.1:0'],{cwd:data,env,stdio:['ignore','pipe','pipe']});children.push(child);
 let log='';child.stdout.on('data',v=>log+=v);child.stderr.on('data',v=>log+=v);
 const app={name,data,child,env,log:()=>log};apps.push(app);
 app.url=await until('App '+name+' listener',()=>{assert.equal(child.exitCode,null,log);return log.match(/CaelisBot: (http:\/\/[^\s]+)/)?.[1]});
 return app;
}
async function startCatalog(app){
 // The model picker and pairing gate inspect the standard Codex endpoint.
 // The resident was already connected to its own private process.
 const socket=join(app.env.CODEX_HOME,'app-server-control','app-server-control.sock');
 await mkdir(dirname(socket),{recursive:true,mode:0o700});
 const listener=join(app.data,'catalog.sock');
 const server=spawn(binary,['app-server','--listen','unix://'+listener],{cwd:app.data,env:app.env,stdio:'ignore'});
 children.push(server);
 await until(app.name+' isolated Codex catalog',async()=>server.exitCode===null&&(await stat(listener)).isSocket());
 // Publish only a link we own. Removing it after discovery keeps the
 // established setup connection live. Stopping the server here would let
 // the next catalog read start a managed daemon just as a Worker connects.
 await symlink(listener,socket);
 return async()=>{
  assert.equal(server.exitCode,null);
  assert.equal(await readlink(socket),listener);
  await unlink(socket);
 };
}
async function processCWD(pid){
 if(process.platform==='linux')return await realpath('/proc/'+pid+'/cwd');
 return execFileSync('lsof',['-a','-p',String(pid),'-d','cwd','-Fn'],{encoding:'utf8'}).split('\n').find(v=>v.startsWith('n'))?.slice(1);
}
// Model discovery can start a managed daemon and a detached updater. New
// Codex versions install both under this run's CODEX_HOME, outside the child
// process tree. The public stop command leaves the updater running.
function managedCommand(command,app){
 const releases=join(app.env.CODEX_HOME,'packages/app-server-daemon/releases')+'/';
 return command.startsWith(releases)&&/^([^/]+)\/bin\/codex app-server (daemon pid-update-loop|--listen unix:\/\/ .*--managed-daemon)$/.test(command.slice(releases.length));
}
function processList(){
 return execFileSync('ps',['-axo','pid=,command='],{encoding:'utf8'}).split('\n').flatMap(line=>{
  const match=line.trim().match(/^(\d+)\s+(.+)$/);
  return match?[{pid:Number(match[1]),command:match[2]}]:[];
 });
}
async function stopManaged(app){
 assert.equal(app.env.CODEX_HOME,join(root,app.name,'codex-home'));
 assert.equal(await realpath(app.env.CODEX_HOME),app.env.CODEX_HOME);
 const owned=()=>processList().filter(v=>managedCommand(v.command,app));
 if(owned().some(v=>v.command.endsWith('--managed-daemon'))){
  try{
   execFileSync(binary,['app-server','daemon','stop'],{cwd:app.data,env:app.env,stdio:'ignore',timeout:15000});
  }catch(error){
   if(error.code!=='ETIMEDOUT')throw error;
   // A timed-out stop is not proof of exit. Re-read the private records
   // below, never restart the daemon or guess ownership from a socket.
   evidence.steps.push(app.name+' isolated daemon stop timed out; checking original processes');
  }
 }
 for(const {pid,command} of owned()){
  const daemon=command.endsWith('--managed-daemon');
  const path=join(app.env.CODEX_HOME,'app-server-daemon',daemon?'daemon.pid':'daemon-updater.pid');
  if(!processField(pid,'pid'))continue;
  const record=JSON.parse(await readFile(path,'utf8'));
  assert.equal(record.pid,pid);
  if(process.platform==='darwin')assert.equal(record.processStartTime,processField(pid,'lstart'));
  else assert.equal(await realpath('/proc/'+pid+'/exe'),command.split(' app-server ')[0]);
  await stopVerified(pid,command);
 }
 assert.equal(owned().length,0,'isolated managed Codex process still running');
}
function processField(pid,name){
 try{return execFileSync('ps',['-p',String(pid),'-o',name+'='],{encoding:'utf8'}).trim()}
 catch(error){if(error.status===1)return '';throw error}
}
async function stopVerified(pid,command){
 const birth=processField(pid,'lstart');
 const exited=()=>!processField(pid,'pid');
 for(const signal of ['SIGTERM','SIGKILL']){
  if(exited())return;
  assert.ok(birth&&pid>1);assert.equal(processField(pid,'lstart'),birth,'refuse reused PID');
  assert.equal(processField(pid,'command'),command,'refuse changed command');
  process.kill(pid,signal);
  if(await until('owned native exit',exited,5000).then(()=>true,()=>false))return;
 }
 throw new Error('owned native process did not exit');
}
async function bindings(B){
 const found=[];async function walk(dir){for(const d of await readdir(dir,{withFileTypes:true}).catch(()=>[])){if(d.isDirectory())await walk(join(dir,d.name));else if(d.name==='worker-bindings.json')found.push({path:join(dir,d.name),value:JSON.parse(await readFile(join(dir,d.name),'utf8'))})}}await walk(join(B.data,'WorkerPeers','sources'));return found;
}
async function send(text){
 // Completion callbacks are real native turns. Never steer an unobserved turn.
 let settled=0;await until('resident accepts a new explicit turn',async()=>{
  const v=(await host(a,'/api/v1/conversation/snapshot')).body.value;
  settled=v.canSend&&!v.canInterrupt&&!v.canSteer&&!v.currentTurn?settled+1:0;
  return settled>=2;
 });
 const input=a.locator('.history-surface .composer-editor[contenteditable=true]');
 const send=a.locator('.history-surface').getByRole('button',{name:'发送',exact:true});
 await until('owned composer and native draft ready',async()=>{
  const takeover=a.getByRole('button',{name:'在此继续编辑',exact:true});if(await takeover.isVisible())await takeover.click();
  if(!await input.isVisible()||await input.evaluate(node=>!!node.closest('[inert]')))return false;
  if(await input.innerText()!==text)await input.fill(text); // Reversible draft only.
  return send.isEnabled();
 });
 await send.click();
}
// The A resident runs with native ask policy. Allow only one invocation of the
// expected built-in tool. Neither this review nor a form POST decides a Worker.
async function withResidentReviews(kind,tools,ready){
 const reviewed=new Set();
 const deadline=Date.now()+30000;
 while(Date.now()<deadline){
  const view=await state();
  const failure=view.models.find(event=>event.error);
  assert.ok(!failure,'isolated model check failed '+JSON.stringify(failure));
  const value=ready(view.cases[kind]);if(value)return value;
  const snapshot=(await host(a,'/api/v1/conversation/snapshot')).body.value;
  const original=snapshot.approvals.find(v=>v.status==='pending'&&v.owner==='conversation'&&!reviewed.has(v.id));
  if(!original){await sleep(100);continue}
  assert.equal(original.title,'caelis_bot');
  const tool=tools.find(name=>original.description.includes('"'+name+'"'));
  assert.ok(tool,'unexpected resident tool review');
  assert.ok(original.choices.some(v=>v.id==='accept'&&v.scope==='once'));
  const dock=a.locator('[data-interaction-drawer] .interaction-trigger');
  if(await dock.isVisible()&&await dock.getAttribute('aria-expanded')==='false')await dock.click();
  const choice=a.locator(`[data-approval-id="${original.id}"]:visible .approval-choices .primary-decision`);
  if(!await choice.isVisible()){await sleep(100);continue}
  const [response]=await Promise.all([
   a.waitForResponse(r=>r.url().endsWith('/api/v1/conversation/decide')&&r.request().postDataJSON().args?.[0]?.id===original.id),
   choice.click()
  ]);
  assert.equal(response.request().postDataJSON().args[0].choice,'accept');
  assert.equal(response.status(),200);reviewed.add(original.id);
  evidence.steps.push(`${kind} A user approved one resident ${tool} call through React`);
 }
 throw new Error(kind+' resident tool result missing');
}
async function create(A,B,kind){
 await until('previous original task reports delivered',async()=>{
  let d;try{d=JSON.parse(await readFile(join(A.data,'tasks.json'),'utf8'))}catch(error){if(error.code==='ENOENT')return true;throw error}
  return Object.values(d.records).every(v=>['completed','failed','interrupted','cancelled'].includes(v.view.status)&&['delivered','observed'].includes(v.reportState));
 });
 if(new URL(a.url()).hash!=='#/chat')await a.evaluate(()=>{location.hash='#/chat'});
 await send('URL_CASE='+kind+' Please delegate this isolated URL challenge to the paired B environment.');
 const native=await withResidentReviews(kind,['delegate','interactions'],v=>v?.review?.reads===1&&v);
 assert.deepEqual(native.decisions,[]);
 assert.equal(native.webEffects,0);assert.equal(native.nativeEffects,0);
 const title='Real URL '+kind;
 const records=JSON.parse(await readFile(join(A.data,'tasks.json'),'utf8')).records;
 const record=records[native.review.task];
 assert.equal(record.view.title,title);
 const approval={id:native.review.approval};
 const original=await until('B original native binding',async()=>{for(const x of await bindings(B)){const task=x.value.tasks?.[record.view.id];if(task?.approvalEvidence?.length)return x.value}});
 assert.ok(original.ownerProcess?.pid>1,'Worker must use a private owner before the first browser action');
 const binding=original.tasks[record.view.id];
 const scoped=JSON.parse(Buffer.from(approval.id.slice('worker-approval:'.length),'base64url').toString());
 assert.equal(scoped.Task,record.view.id);assert.equal(scoped.Native,binding.approvalEvidence[0].view.id);assert.equal(binding.view.id,record.view.id);
 evidence.cases[kind]={task:record.view.id,thread:binding.thread,turn:binding.run,owner:binding.owner,nativeRequest:binding.approvalEvidence[0].nativeId,elicitationID:native.elicitationID,sourceScopedRequest:approval.id};
 await a.getByText(`Should I accept or decline the original verification request for ${title}?`,{exact:true}).waitFor();
 await a.locator('.task-message-action').filter({hasText:title}).click();
 await a.waitForURL('**/#/task/'+record.view.id);
 const pane=a.locator('.desktop-worker-pane');
 await pane.getByRole('tab',{name:title,exact:true,selected:true}).waitFor();
 const projected=await until(kind+' original website projection',async()=>{
  const observation=(await host(a,'/api/v1/tasks/worker-observation',[record.view.id])).body.value;
  return observation.approvals?.find(v=>v.id===approval.id);
 });
 evidence.cases[kind].projection=Object.keys(projected);
 assert.deepEqual(projected,{id:approval.id,status:'pending',urlChallenge:true});
 const full=(await host(a,'/api/v1/conversation/snapshot')).body.value;
 const chat=(await host(a,'/api/v1/conversation/chat-snapshot',[0,'',''])).body.value.snapshot;
 for(const view of [full,chat])assert.ok(!view.approvals.some(v=>v.owner==='task'||v.id===approval.id));
 const button=pane.locator(`[data-worker-url-challenge="${approval.id}"]`);
 await button.waitFor();
 assert.equal(await a.locator(`[data-approval-id="${approval.id}"]`).count(),0,'Worker decision leaked into user UI');
 return {kind,record,approval,button,binding};
}
async function openPage(c){
 await c.button.click();
 const dialog=a.getByRole('dialog',{name:'网站验证',exact:true});
 await dialog.waitFor();return dialog;
}
async function closePage(dialog){await dialog.locator('button.runtime-close').click();await dialog.waitFor({state:'hidden'})}
async function consent(c,choice){
 const {kind,approval,record}=c;
 const before=(await state()).cases[kind];
 assert.deepEqual(before.decisions,[],'page or notice sent native decision before the user replied');
 assert.equal(before.nativeEffects,0);
 assert.equal(before.review.reads,1);
 assert.equal(before.review.choice,undefined);
 await send(`Please ${choice} the original verification request for ${record.view.title} once.`);
 const after=await withResidentReviews(kind,['interactions'],v=>v.review.receipt&&v);
 assert.equal(after.review.approval,approval.id);assert.equal(after.review.task,record.view.id);
 assert.equal(after.review.reads,2);assert.equal(after.review.choice,choice);
 assert.ok(['sent','resolved'].includes(after.review.receipt));
 await until(kind+' actual B native decision',async()=>(await state()).cases[kind].decisions.length>0);
 assert.deepEqual((await state()).cases[kind].decisions,[choice]);
 await c.button.waitFor({state:'hidden'});
 evidence.steps.push(kind+' original decision via resident read, ordinary user reply, recheck and native '+choice);
}
try{
 const provider=spawn(process.env.WORKER_PEER_PYTHON||'/usr/bin/python3',['-u',join(repo,'internal/workerurl/testdata/native_url_mcp.py')],{env:helperEnv,stdio:['ignore','pipe','pipe']});children.push(provider);let first='',err='';provider.stdout.on('data',v=>first+=v);provider.stderr.on('data',v=>err+=v);
 mock=await until('temporary MCP/model listener',()=>{assert.equal(provider.exitCode,null,err);try{return JSON.parse(first.split('\n')[0])}catch{}});
 const A=await launch('A'),B=await launch('B');
 browser=await chromium.launch({executablePath:process.env.WORKER_PEER_CHROME||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true});
 const ac=await browser.newContext({viewport:{width:1280,height:1000}}),bc=await browser.newContext({viewport:{width:1280,height:1000}});a=await ac.newPage();b=await bc.newPage();
 const pageErrors=[];for(const p of [a,b])p.on('pageerror',v=>pageErrors.push(v.message));
 await a.goto(A.url);await b.goto(B.url);
 for(const page of [a,b]){
  assert.equal((await host(page,'/api/v1/machines/worker-sharing')).body.value.listening,false);
 }
 for(const page of [a,b])await until('actual Codex resident ready',async()=>{const r=await host(page,'/api/v1/conversation/snapshot');return r.body.value.connection==='ready'});
 // Opening Settings can itself discover models. Have the isolated catalog
 // listening before that first read so discovery cannot race its startup.
 const unpublishCatalog=await startCatalog(B);
 await a.goto(A.url+'/#/settings/machines');await b.goto(B.url+'/#/settings/machines');
 for(const page of [a,b]){
  const toggle=page.locator('#worker-reception:enabled');
  await toggle.waitFor();assert.equal(await toggle.isChecked(),false);
  await toggle.click();await page.locator('#worker-reception:checked:enabled').waitFor();
  assert.equal((await host(page,'/api/v1/machines/worker-sharing')).body.value.listening,true);
 }
 const ready=await host(b,'/api/v1/connections/inspect-saved-setup',['codex']);
 assert.equal(ready.body.value?.state,'ready');
 assert.ok(ready.body.value.models.some(m=>m.value==='mock-url-model'));
 // Pairing and recheck can already connect the Worker. Hide the catalog
 // before the peer is reachable, while retaining the live setup client.
 await unpublishCatalog();
 relay=await faultRelay(B.url);
 // The toolbar and the empty state both offer Add. A pending request now
 // remains in the list and needs an independent decision on the receiving App.
 await a.locator('.remote-list-toolbar').getByRole('button',{name:'添加机器',exact:true}).click();
 const add=a.getByRole('dialog',{name:'添加机器',exact:true});
 await add.getByLabel('机器地址',{exact:true}).fill(relay.url);
 await add.getByRole('button',{name:'连接',exact:true}).click();
 await add.getByText('等待对方批准',{exact:true}).waitFor();
 await closePage(add);
 const profiles=async()=>(await host(a,'/api/v1/machines/machines')).body.value;
 const original=(await profiles()).find(v=>v.address===relay.url);
 assert.equal(original?.pairingStatus,'pending');
 await b.locator('.remote-list-toolbar').getByRole('button',{name:'重新检查',exact:true}).click();
 await b.locator('.machine-row').filter({hasText:'待你确认'}).click();
 const request=b.getByRole('dialog',{name:'配对请求',exact:true});
 await request.getByRole('button',{name:'允许使用本机',exact:true}).click();
 await request.getByText('已授权',{exact:true}).waitFor();
 assert.equal(await request.locator('.remote-request-list li').count(),0);
 await closePage(request);
 const row=a.locator('.machine-list li').filter({has:a.getByTitle(new URL(relay.url).host,{exact:true})});
 await row.locator('.machine-more').click();
 await a.getByRole('menuitem',{name:'重新检查',exact:true}).click();
 await row.locator('.machine-status.ready').waitFor();
 await row.locator('.machine-row').click();
 const edit=a.getByRole('dialog',{name:'编辑机器',exact:true});
 await edit.getByLabel('机器标识',{exact:true}).fill('B real Codex');
 await edit.getByRole('button',{name:'保存',exact:true}).click();
 await edit.waitFor({state:'hidden'});
 await row.filter({hasText:'B real Codex'}).locator('.machine-status.ready').waitFor();
 const profile=(await profiles()).find(v=>v.id===original.id);
 assert.equal(profile?.name,'B real Codex');assert.equal(profile.address,relay.url);assert.equal(profile.pairingStatus,'approved');
 await control('/environment',{id:profile.id});
 evidence.steps.push('Actual A/B Apps and real Codex ready; paired via real React; model output calls actual delegate');
 const success=await create(A,B,'SUCCESS');const dialog=await openPage(success);await dialog.getByLabel('Mock confirmation').fill('synthetic-confirmation');await dialog.getByRole('button',{name:'Complete original challenge',exact:true}).click();await dialog.getByText(/^网站已接收此提交/).waitFor();
 assert.equal((await state()).cases.SUCCESS.nativeEffects,0,'web receipt must not approve native');
 const opID=await a.evaluate(id=>sessionStorage.getItem('caelisbot.url-submit:'+id),success.approval.id);assert.ok(opID);
 const offered=(await host(a,'/api/v1/conversation/approval-page',[success.approval.id])).body.value;
 const duplicate=await host(a,'/api/v1/conversation/approval-page-submit',[success.approval.id,opID,offered.revision,{answer:'synthetic-confirmation'}]);assert.equal(duplicate.body.value.outcome,'accepted');assert.equal((await state()).cases.SUCCESS.webEffects,1);
 const conflict=await host(a,'/api/v1/conversation/approval-page-submit',[success.approval.id,opID,offered.revision,{answer:'changed-intent'}]);assert.equal(conflict.status,503);assert.equal((await state()).cases.SUCCESS.webEffects,1);
 evidence.steps.push('Actual authenticated A handler and peer receive duplicate original URL op once; same ID/different values refused without another POST');

 await a.screenshot({path:join(artifacts,'A-web-submitted-native-pending.png'),fullPage:true});await closePage(dialog);
 await consent(success,'accept');await until('real B native continuation exactly once',async()=>{const v=(await state()).cases.SUCCESS;return v.nativeEffects===1&&v.continuations===1});
 await until('A completed original task',async()=>{const d=JSON.parse(await readFile(join(A.data,'tasks.json'),'utf8'));return d.records[success.record.view.id].view.status==='completed'});
 evidence.steps.push('B-loopback form completed only through A React; original native accept/tool result/continuation once; A task completed');
 const rejected=await create(A,B,'DECLINE');await consent(rejected,'decline');await until('native decline confirmed',async()=>(await state()).cases.DECLINE.decisions.length===1);assert.equal((await state()).cases.DECLINE.nativeEffects,0);assert.equal((await state()).cases.DECLINE.webEffects,0);
 const lost=await create(A,B,'PEER_LOSS');const lostDialog=await openPage(lost);await lostDialog.getByLabel('Mock confirmation').fill('synthetic-confirmation');relay.drop('url-submit');await lostDialog.getByRole('button',{name:'Complete original challenge',exact:true}).click();await lostDialog.getByRole('button',{name:'核对原提交',exact:true}).waitFor();
 const lostOp=await a.evaluate(id=>sessionStorage.getItem('caelisbot.url-submit:'+id),lost.approval.id);assert.ok(lostOp);
 assert.equal(relay.effects.filter(v=>v.action==='url-submit'&&v.responseLost).length,1);
 await lostDialog.getByRole('button',{name:'核对原提交',exact:true}).click();await lostDialog.getByText(/^网站已接收此提交/).waitFor();assert.equal((await state()).cases.PEER_LOSS.webEffects,1);
 assert.equal(await a.evaluate(id=>sessionStorage.getItem('caelisbot.url-submit:'+id),lost.approval.id),lostOp);
 await closePage(lostDialog);await consent(lost,'accept');await until('lost-response original native continuation',async()=>(await state()).cases.PEER_LOSS.continuations===1);
 evidence.steps.push('Drop actual peer submit response after B effect; A checks original receipt, no POST replay; native continues once');
 const webLost=await create(A,B,'WEB_LOSS');const webLostDialog=await openPage(webLost);await webLostDialog.getByLabel('Mock confirmation').fill('synthetic-confirmation');await webLostDialog.getByRole('button',{name:'Complete original challenge',exact:true}).click();await webLostDialog.getByRole('button',{name:'核对原提交',exact:true}).waitFor();
 const originalWebOp=await a.evaluate(id=>sessionStorage.getItem('caelisbot.url-submit:'+id),webLost.approval.id);assert.ok(originalWebOp);
 await a.reload();
 await webLost.button.waitFor();
 assert.equal(new URL(a.url()).hash,'#/task/'+webLost.record.view.id);
 assert.equal(await a.evaluate(id=>sessionStorage.getItem('caelisbot.url-submit:'+id),webLost.approval.id),originalWebOp);
 // A reload has a new edit epoch. Only the visible product control can
 // re-acquire the lease before the original verification is reopened.
 const resume=a.getByRole('button',{name:'在此继续编辑',exact:true});
 await until('restored original Worker or visible editing lease',async()=>await resume.isVisible()||await webLost.button.isEnabled());
 if(await resume.isVisible()){
  assert.equal(await webLost.button.isEnabled(),false);
  await resume.click();
  await resume.waitFor({state:'hidden'});
 }
 const resumedDialog=await openPage(webLost);await resumedDialog.getByRole('button',{name:'核对原提交',exact:true}).click();assert.equal((await state()).cases.WEB_LOSS.webEffects,1);assert.equal(await resumedDialog.getByRole('button',{name:'Complete original challenge',exact:true}).count(),0,'unknown submission offered replay');
 await closePage(resumedDialog);await consent(webLost,'accept');await until('native can confirm while prior web effect remains unknown',async()=>(await state()).cases.WEB_LOSS.continuations===1);
 const originalReceipt=await host(a,'/api/v1/conversation/approval-page-operation',[webLost.approval.id,originalWebOp]);assert.equal(originalReceipt.body.value.outcome,'unknown');assert.equal(originalReceipt.body.value.requestId,originalWebOp);
 evidence.steps.push('Lose provider HTTP response after effect; A reload restores original request/op, only checks unknown; no replay; native consent/continuation independently once');
 const expired=await create(A,B,'EXPIRED');await control('/expire',{case:'EXPIRED'});const expiredDialog=await openPage(expired);await expiredDialog.getByText('原网页暂不可用，尚未发送授权决定。',{exact:true}).waitFor();assert.equal((await state()).cases.EXPIRED.webEffects,0);await closePage(expiredDialog);await consent(expired,'decline');
 const gone=await create(A,B,'OWNER_LOSS');const goneDialog=await openPage(gone);await goneDialog.getByLabel('Mock confirmation').waitFor();
 const originalOwner=(await bindings(B)).find(x=>x.value.tasks?.[gone.record.view.id]);assert.ok(originalOwner?.value.ownerProcess?.pid>1);
 const ownerPID=originalOwner.value.ownerProcess.pid,endpoint=originalOwner.value.ownerEndpoint;evidence.cases.OWNER_LOSS.originalEndpoint=endpoint;evidence.cases.OWNER_LOSS.originalProcess=originalOwner.value.ownerProcess;
 const command=execFileSync('ps',['-p',String(ownerPID),'-o','command='],{encoding:'utf8'}).trim();
 const cwd=await processCWD(ownerPID);
 assert.ok(command.startsWith(binary+' app-server ')&&command.includes(endpoint));assert.ok(cwd?.startsWith(join(B.data,'WorkerPeers','sources')+'/'));
 assert.ok(endpoint.startsWith('unix://'));ownedSockets.add(dirname(endpoint.slice(7)));
 // Hold the real browser submission in transit. A later observation can
 // legitimately disable a stale form, but cannot recall an in-flight POST.
 await goneDialog.getByLabel('Mock confirmation').fill('synthetic-confirmation');
 const submitPath='**/api/v1/conversation/approval-page-submit';
 let blocked;
 await a.route(submitPath,route=>{blocked=route},{times:1});
 await goneDialog.getByRole('button',{name:'Complete original challenge',exact:true}).click();
 const submission=await until('original submission in transit',()=>blocked,5000);
 assert.equal(submission.request().postDataJSON().args[0],gone.approval.id);
 assert.equal(processField(ownerPID,'command'),command);
 assert.equal(await processCWD(ownerPID),cwd);
 process.kill(ownerPID,'SIGKILL');await until('confirmed original private native exit',()=>!processField(ownerPID,'pid'));
 await submission.continue();
 await goneDialog.getByRole('button',{name:'核对原提交',exact:true}).waitFor();
 assert.equal((await state()).cases.OWNER_LOSS.webEffects,0);assert.equal((await state()).cases.OWNER_LOSS.nativeEffects,0);
 const preserved=JSON.parse(await readFile(originalOwner.path,'utf8'));assert.equal(preserved.ownerEndpoint,endpoint);assert.equal(preserved.tasks[gone.record.view.id].thread,gone.binding.thread);assert.equal(preserved.tasks[gone.record.view.id].owner,gone.binding.owner);
 await closePage(goneDialog);evidence.steps.push('Verified private B native PID/endpoint/cwd, injected owner exit; stale original URL submission produced zero web/native effects, old owner/thread route preserved without replacement');
 const native=await state();
 const expected={SUCCESS:'accept',DECLINE:'decline',PEER_LOSS:'accept',WEB_LOSS:'accept',EXPIRED:'decline',OWNER_LOSS:null};
 assert.deepEqual(Object.keys(native.cases),Object.keys(expected));
 for(const [kind,v] of Object.entries(native.cases)){
  const {webEffects,nativeEffects,decisions,continuations,review}=v;
  evidence.cases[kind]={...evidence.cases[kind],webEffects,nativeEffects,decisions,continuations,review};
  const choice=expected[kind],count=Number(choice==='accept');
  assert.deepEqual(decisions,choice?[choice]:[],kind+' native decision');
  assert.deepEqual([webEffects,nativeEffects,continuations],[count,count,count],kind+' original effects');
  const actions=native.models.filter(event=>event.owner==='A'&&event.case===kind&&event.action).map(event=>event.action);
  const checks=Array.from({length:review.checks??0},(_,index)=>'check'+(index+1));
  assert.deepEqual(actions,['delegate','read','ask',...(choice?['recheck','decide',...checks,'receipt']:[])],kind+' model calls');
 }
 const bTasks=await host(b,'/api/v1/tasks/list');assert.equal(bTasks.status,200);assert.ok(Array.isArray(bTasks.body.value));assert.equal(JSON.stringify(bTasks.body).includes(success.record.view.id),false,'B resident listed foreign work');
 const secret='synthetic-confirmation';for(const record of await bindings(B))assert.equal(JSON.stringify(record.value).includes(secret),false,'form values persisted in native binding');
 assert.deepEqual(pageErrors,[]);evidence.result='real Codex A/B/React HTTP-form journey passed';
}catch(error){evidence.result='failed';evidence.error=error.stack;if(b)await writeFile(join(artifacts,'B-visible-alerts.json'),JSON.stringify(await b.locator('[role=alert],.inline-error').allTextContents()));if(a){await a.screenshot({path:join(artifacts,'failure.png'),fullPage:true}).catch(()=>{});await writeFile(join(artifacts,'failure-dom.txt'),await a.locator('body').innerText().catch(()=>''));const x=await host(a,'/api/v1/conversation/snapshot').catch(()=>null);await writeFile(join(artifacts,'failure-snapshot.json'),JSON.stringify(x,null,2));}throw error}
finally{
 if(mock)try{const v=await state();evidence.mockCounts=Object.fromEntries(Object.entries(v.cases).map(([k,x])=>[k,{webEffects:x.webEffects,nativeEffects:x.nativeEffects,decisions:x.decisions,continuations:x.continuations}]));evidence.modelSteps=v.models}catch{}
 await writeFile(join(artifacts,'evidence.json'),JSON.stringify(evidence,null,2));
 if(browser)await browser.close();if(relay)await relay.close();
 for(const app of apps)await writeFile(join(artifacts,app.name+'-app.log'),app.log());
 for(const child of children.slice().reverse())await stop(child);
 const managed=await Promise.allSettled(apps.map(stopManaged));
 // Private native owners can intentionally survive App detach. Kill only real
 // Codex PIDs whose executable, exact endpoint and cwd prove this test's ownership.
 for(const {pid,command:original} of processList()){
  if(!original.startsWith(binary+' app-server '))continue;
  let cwd;try{cwd=await processCWD(pid)}catch{continue}
  if(!cwd?.startsWith(root+'/'))continue;
  await stopVerified(pid,original);
  const socket=original.match(/--listen unix:\/\/(\/[^ ]+\/runtime\.sock)$/)?.[1];
  if(socket&&/^caelis-bot-[0-9]+$/.test(dirname(socket).split('/').at(-1)))await rm(dirname(socket),{recursive:true,force:true});}
 for(const dir of ownedSockets)if(/^caelis-bot-[0-9]+$/.test(dir.split('/').at(-1)))await rm(dir,{recursive:true,force:true});
 for(const result of managed)if(result.status==='rejected')throw result.reason;
 await rm(root,{recursive:true,force:true});
 evidence.cleanup='own apps/browser/mock/native processes stopped; isolated HOME/CODEX_HOME removed; daily configuration untouched';
 await writeFile(join(artifacts,'evidence.json'),JSON.stringify(evidence,null,2));console.log('Real URL evidence:',artifacts);
}
