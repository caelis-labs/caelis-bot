// Actual React controls with an isolated, synthetic settings transport.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdir,readFile,writeFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {createServer} from 'vite';
import {fixtureRuntime} from './desktop-settings-fixture.mjs';

const {chromium}=await import(pathToFileURL(process.env.WORKER_PEER_PLAYWRIGHT_MODULE).href);
const labels=JSON.parse(await readFile('internal/i18n/locales/zh-CN/settings.json','utf8'));
const out=resolve('output/playwright/remote-next-'+Date.now());
await mkdir(out,{recursive:true});
const server=await createServer({cacheDir:'.cache/remote-next-ui',server:{port:0,hmr:false},plugins:[{name:'fixture',configureServer(s){
  s.middlewares.use((q,r,n)=>{
    if(q.url?.split('?')[0]!=='/wails/runtime.js')return n();
    r.setHeader('Content-Type','application/javascript');
    r.end(fixtureRuntime);
  });
}}]});
const evidence={
  source:execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim(),
  dirty:!!execFileSync('git',['status','--porcelain','--untracked-files=no'],{encoding:'utf8'}).trim(),
  level:'actual React/Chromium, synthetic settings transport',images:[],assertions:[],result:'pending'
};
const errors=[];
async function page(browser,options){
  const p=await browser.newPage(options);
  p.on('pageerror',e=>errors.push(e.message));
  return p;
}
const button=(p,name)=>p.getByRole('button',{name,exact:true});
const dialog=p=>p.getByRole('dialog');
const incoming=p=>p.getByRole('button',{name:/请求使用本机.*待你确认/});
const calls=(p,name)=>p.evaluate(key=>fixtureCalls.filter(v=>v===key).length,name);
const message=(p,key)=>p.getByText(labels[key],{exact:true});
async function visit(p,machines='empty',extra={}){
  const params=new URLSearchParams({surface:'settings',section:'machines',machines,...extra});
  await p.goto(server.resolvedUrls.local[0]+'desktop-settings-preview.html?'+params);
  await p.locator('.remote-add').waitFor();
}
async function openSSH(p){
  await p.locator('.remote-add').click();
  await button(p,'SSH').click();
}
async function selectAlias(p,query,expected){
  await button(p,'SSH 连接').click();
  const search=p.getByRole('textbox',{name:'搜索或输入 Host 别名'});
  await search.fill(query);
  await search.press('Enter');
  assert.ok((await button(p,'SSH 连接').innerText()).includes(expected));
}
async function machineAction(p,name){
  await p.locator('.machine-more').first().click();
  await p.getByRole('menuitem',{name,exact:true}).click();
}

async function layout(browser,theme,size,width,height){
  const p=await page(browser,{viewport:{width,height}});
  const shot=async name=>{
    const metrics=await p.evaluate(()=>{
      const header=document.querySelector('.settings-toolbar');
      const r=(document.querySelector('[role=dialog]')||header).getBoundingClientRect();
      const list=document.querySelector('.remote-machine-list,.remote-empty');
      return {
        listAxis:list?.getBoundingClientRect().x,
        headerAxis:header.getBoundingClientRect().x+parseFloat(getComputedStyle(header).paddingLeft),
        duplicateTitle:document.querySelectorAll('.machine-section h1,.machine-section h2').length,
        x:r.x,y:r.y,w:r.width,h:r.height,overflow:document.documentElement.scrollWidth>innerWidth
      };
    });
    const {x,y,w,h,overflow,listAxis,headerAxis}=metrics;
    assert.ok(!overflow&&x>=0&&y>=0&&x+w<=width+1&&y+h<=height+1,JSON.stringify(metrics));
    assert.equal(metrics.duplicateTitle,0);
    if(listAxis!==undefined)assert.ok(Math.abs(listAxis-headerAxis)<1,JSON.stringify(metrics));
    const path=[theme,size,name].join('-')+'.png';
    await p.screenshot({path:resolve(out,path)});
    evidence.images.push({path,metrics});
  };
  await visit(p,'empty',{theme});
  await message(p,'remoteEmptyTitle').waitFor();
  assert.equal(await incoming(p).count(),0);
  await shot('empty');
  await p.locator('.remote-add').click();
  assert.equal(await p.getByLabel('Bot 端口',{exact:true}).getAttribute('placeholder'),'9317');
  await shot('address');
  await button(p,'SSH').click();
  await button(p,'手动连接').click();
  assert.equal(await p.getByLabel('SSH 端口',{exact:true}).inputValue(),'22');
  assert.equal(await button(p,'密码登录').getAttribute('aria-pressed'),'true');
  await shot('manual');
  await button(p,'密钥登录').click();
  await p.locator('.remote-key-picker').waitFor();
  await shot('manual-key');
  await button(p,'已有主机').click();
  await selectAlias(p,'fed','fedora');
  assert.equal(await calls(p,'StartSSHConnection'),0);
  await shot('ssh');
  await button(p,'连接').click();
  await button(p,'信任此主机').waitFor();
  await shot('authentication');
  assert.equal(await button(p,'取消').count(),1);
  await button(p,'信任此主机').click();
  await message(p,'remoteAwaitingApproval').waitFor();
  await shot('pending');
  const n=await calls(p,'InspectMachine');
  await p.waitForTimeout(200);
  assert.equal(await calls(p,'InspectMachine'),n);
  await p.locator('.runtime-close').click();
  await visit(p,'list',{theme,inbox:'pending'});
  await incoming(p).waitFor();
  await shot('list');
  await p.locator('.machine-more').first().click();
  await shot('machine-menu');
  await p.keyboard.press('Escape');
  await incoming(p).click();
  await shot('request');
  await button(p,labels.remoteAllowRequest).click();
  await message(dialog(p),'remoteAllowed').waitFor();
  await button(p,labels.remoteDone).click();
  await incoming(p).waitFor({state:'detached'});
  assert.equal(await calls(p,'DecideWorkerPairing'),1);
  await p.close();
}

async function delayedAuthentication(p){
  const secret=p.getByLabel(labels.sshSecret);
  const begin=async ssh=>{
    await visit(p,'empty',{ssh});
    await openSSH(p);
    await button(p,'SSH 连接').click();
    await p.getByRole('menuitemradio',{name:'fedora',exact:true}).click();
    await button(p,'连接').click();
  };
  await begin('late-start');
  await p.getByRole('alert').waitFor();
  await button(p,'连接').click();
  await secret.waitFor();
  await p.evaluate(()=>fixtureSSHStartRelease());
  await p.waitForTimeout(800);
  assert.equal(await secret.count(),1);
  await secret.fill('fixture');
  await secret.press('Enter');
  await message(p,'remoteAwaitingApproval').waitFor();
  assert.equal(await calls(p,'StartSSHConnection'),2);
  assert.equal(await calls(p,'ConnectBot'),1);

  await begin('same-start');
  await secret.waitFor();
  await p.evaluate(()=>fixtureSSHStartRelease());
  await p.waitForTimeout(100);
  assert.equal(await secret.count(),1);
  for(const kind of ['late-answer','late-answer-error']){
    await begin(kind);
    await secret.fill('fixture');
    await secret.press('Enter');
    const second=p.getByText('Second key passphrase:',{exact:true});
    await second.waitFor();
    await p.evaluate(()=>fixtureSSHAnswerRelease());
    await p.waitForTimeout(100);
    assert.equal(await second.count(),1);
    assert.equal(await p.getByRole('alert').count(),0);
  }
}

async function connectionState(p){
  await visit(p,'empty',{connectedIssue:'bot_worker_contract_incompatible'});
  await p.locator('.remote-add').click();
  await p.getByLabel('机器地址',{exact:true}).fill('192.168.1.25');
  await button(p,'连接').click();
  await message(p,'remoteAuthorizedUnavailable').waitFor();
  assert.equal(await message(p,'remoteConnectedTitle').count(),0);
  assert.equal(await button(dialog(p),labels.machineRecheck).count(),1);
  assert.equal(await calls(p,'ConnectBot'),1);

  await visit(p,'unknown');
  await machineAction(p,'连接');
  await message(p,'remoteRequestUnknown').waitFor();
  assert.equal(await message(p,'remoteAwaitingApproval').count(),0);
  assert.equal(await button(p,'连接').count(),0);
  await p.evaluate(()=>fixtureUndispatched=true);
  await button(p,labels.remoteCheckApproval).click();
  await button(p,'连接').waitFor();
  assert.equal(await calls(p,'ConnectBot'),0);
  await visit(p,'unsent');
  await machineAction(p,'连接');
  await message(p,'remoteNotSent').waitFor();

  await visit(p,'empty',{inbox:'pending',pairingError:'worker_login_required'});
  await incoming(p).click();
  await button(p,labels.remoteAllowRequest).click();
  await button(p,labels.remoteOpenWorkerSettings).waitFor();

  await visit(p,'list');
  await p.evaluate(()=>fixtureInspectFailure=true);
  await machineAction(p,labels.machineRecheck);
  await message(p,'remoteCheckUnreadable').first().waitFor();
  await p.evaluate(()=>fixtureInspectFailure=false);
  await machineAction(p,labels.machineRecheck);
  await p.locator('.machine-status.ready').waitFor();

  await visit(p,'list');
  await p.evaluate(()=>fixtureInspectHold=true);
  await machineAction(p,labels.machineRecheck);
  await p.waitForFunction(()=>typeof fixtureInspectRelease==='function');
  await machineAction(p,labels.machineRecheck);
  await p.locator('.machine-status.ready').waitFor();
  await p.evaluate(()=>fixtureInspectRelease());
  await p.waitForTimeout(100);
  assert.equal(await message(p,'remoteCheckUnreadable').count(),0,'old failure must not replace newer read');

  await visit(p,'error');
  await message(p,'remoteListUnavailable').waitFor();
  assert.equal(await message(p,'remoteEmptyTitle').count(),0);
  await p.evaluate(()=>fixtureRemoteFailure=false);
  await button(p,labels.remoteRetry).click();
  await message(p,'remoteEmptyTitle').waitFor();
  await visit(p,'empty',{receiveIssue:'worker_peer_state_unsupported'});
  await message(p,'remoteStateVersion').waitFor();
  await visit(p);
  await openSSH(p);
  await selectAlias(p,'new-manual-host','new-manual-host');
  assert.equal(await calls(p,'StartSSHConnection'),0);
  assert.equal(await calls(p,'ConnectBot'),0);
}

let browser;
try{
  await server.listen();
  browser=await chromium.launch({executablePath:process.env.WORKER_PEER_CHROME||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true});
  for(const theme of ['light','dark']){
    for(const viewport of [['large',1280,900],['compact',900,680],['narrow',620,720]]){
      await layout(browser,theme,...viewport);
    }
  }
  const probe=await page(browser);
  await delayedAuthentication(probe);
  await connectionState(probe);
  await probe.close();
  const clock=await page(browser,{viewport:{width:900,height:680}});
  await clock.clock.install();
  await visit(clock,'list');
  await clock.locator('.machine-status.ready').waitFor();
  const checks=await calls(clock,'InspectMachine');
  await clock.clock.runFor(60100);
  assert.equal(await clock.locator('.machine-status.ready').count(),0);
  assert.equal(await calls(clock,'InspectMachine'),checks);
  await clock.close();
  assert.deepEqual(errors,[]);
  evidence.assertions.push(
    'Aligned header, list and dialogs at three sizes and two themes',
    'SSH password and key fields, alias selection and manual entry without dispatch',
    'Pending request stays in dialog without polling, incoming approval reconciles once',
    'Four delayed SSH start/answer cases preserve the current prompt and single pairing write',
    'Incompatible approved Worker stays unavailable, unknown original request cannot be resent',
    'Late failures cannot replace newer checks, read errors recover explicitly, readiness expires without polling'
  );
  evidence.result='passed';
}finally{
  await browser?.close();
  await server.close();
  await writeFile(resolve(out,'evidence.json'),JSON.stringify(evidence,null,2));
  console.log(out);
}
