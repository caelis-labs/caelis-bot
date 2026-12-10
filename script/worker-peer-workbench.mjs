// Real Web routes and paired Apps, with synthetic native model turns.
import assert from 'node:assert/strict';
import {host} from './worker-peer-url-contract.mjs';

export async function workbenchJourney({a,A,B,context,send,nativeStates,until,shot,evidence}){
 const title='Verify the report format';
 const initial='Check the report format and prepare a sample CSV.';
 const followup='Use UTC in the report and keep the original columns.';
 const observed=async id=>(await host(a,'/api/v1/tasks/worker-observation',[id])).body.value;
 const list=async()=>(await host(a,'/api/v1/tasks/worker-list')).body.value;
 const toggle=a.locator('.desktop-split-toggle');
 const pane=a.locator('.desktop-worker-pane');
 const botDraft=a.locator('.history-surface .composer-editor');
 const workerDraft=pane.locator('textarea.composer-editor');
 const editor=async page=>{
  const takeover=page.getByRole('button',{name:'在此继续编辑',exact:true});
  if(await takeover.count())await takeover.click();
  await page.locator('.history-surface .compose-area:not([inert])').waitFor({state:'attached'});
 };

 await editor(a);
 await send(a,{action:'delegate',environment:'local',title:'Review the release notes',prompt:'Review the release notes.',scenario:'csv',wait:true});
 await send(a,{action:'delegate',environment:'B synthetic',title,prompt:initial,scenario:'csv',wait:true});
 const task=await until('original remote task ready',async()=>{
  const match=(await list()).find(task=>task.title===title);
  return match?.status==='completed'&&match;
 });
 const id=task.id;
 assert.equal(task.machineName,'B synthetic');
 await botDraft.fill('Draft for Caelis Bot only');
 const card=a.locator('.task-message-action').filter({hasText:title}).last();
 await card.click();
 await a.waitForURL('**/#/task/'+id);
 await pane.getByRole('heading',{name:title,exact:true}).waitFor();
 await until('original remote continuation capability',async()=>(await observed(id))?.canContinue);
 await workerDraft.fill(followup);
 const divider=a.getByRole('separator');
 const before=await divider.boundingBox();
 await a.mouse.move(before.x+before.width/2,before.y+before.height/2);
 await a.mouse.down();await a.mouse.move(before.x-150,before.y+before.height/2,{steps:8});await a.mouse.up();
 const after=await divider.boundingBox();
 assert.ok(after.x<before.x-100,'wide splitter did not resize');
 const newTab=pane.locator('.worker-tab-add');
 assert.equal(await pane.locator('[title*="终端"],[title*="Terminal"]').count(),0);
 assert.ok(await a.evaluate(()=>['.desktop-chat-toolbar','.history-surface .compose-area','.worker-compose'].every(selector=>{
  const {top,bottom}=document.querySelector(selector).getBoundingClientRect();
  return top>=0&&bottom<=innerHeight;
 })), 'editor banner or split crops the toolbar or composer');
 await shot(a,'workbench-web-wide-detail');
 await newTab.click();
 await a.waitForURL('**/#/tasks');
 await until('both existing tasks render in the new tab',async()=>await pane.locator('.desktop-worker-row').count()===2);
 assert.match(await pane.locator('.desktop-worker-row[data-open]').innerText(),/B synthetic/);
 await shot(a,'workbench-web-wide-list');
 const localRow=pane.locator('.desktop-worker-row').filter({hasText:'Review the release notes'});
 await localRow.click();
 await pane.getByRole('heading',{name:'Review the release notes',exact:true}).waitFor();
 await workerDraft.fill('Draft for the local task only');
 await a.goBack();
 await a.waitForURL('**/#/tasks');
 await pane.locator('.desktop-worker-row').filter({hasText:title}).click();
 await a.waitForURL('**/#/task/'+id);
 await workerDraft.waitFor();
 assert.equal(await workerDraft.inputValue(),followup);
 await a.setViewportSize({width:430,height:820});
 await until('narrow retains the Worker and hides chat',async()=>!await botDraft.isVisible()&&await pane.isVisible());
 assert.equal(await toggle.getAttribute('aria-label'),'返回聊天');
 await shot(a,'workbench-web-narrow-detail');
 await toggle.click();
 await a.waitForURL('**/#/chat');
 await pane.waitFor({state:'hidden'});
 assert.equal(await toggle.getAttribute('aria-expanded'),'false');
 assert.equal(await botDraft.innerText(),'Draft for Caelis Bot only');
 assert.ok(await toggle.evaluate(node=>node===document.activeElement));
 await toggle.press('Enter');
 await a.waitForURL('**/#/task/'+id);
 await workerDraft.waitFor();
 assert.equal(await workerDraft.inputValue(),followup);
 await a.setViewportSize({width:1280,height:1000});
 assert.ok(Math.abs((await divider.boundingBox()).x-after.x)<2,'narrow transition lost split ratio');
 await a.getByRole('button',{name:'设置',exact:true}).click();
 await a.locator('[data-settings-panel]').waitFor();
 await a.getByRole('button',{name:'关闭设置',exact:true}).click();
 await a.waitForURL('**/#/task/'+id);
 assert.equal(await workerDraft.inputValue(),followup);

 const sent=a.waitForResponse(r=>new URL(r.url()).pathname==='/api/v1/tasks/worker-continue');
 await workerDraft.press('Enter');
 const response=await sent;
 assert.equal(response.status(),200);
 const args=response.request().postDataJSON().args;
 assert.deepEqual(args,[id,args[1],followup]);
 assert.deepEqual((await response.json()).value,{id:args[1],outcome:'accepted',message:''});
 await pane.getByText(followup,{exact:true}).waitFor();
 await until('one original remote native input',async()=>(await nativeStates(B.data)).reduce((n,v)=>n+(v.clientInputCounts[args[1]]||0),0)===1);
 assert.equal(await botDraft.innerText(),'Draft for Caelis Bot only');
 assert.equal((await nativeStates(A.data)).reduce((n,v)=>n+(v.clientInputCounts[args[1]]||0),0),0);
 assert.equal((await host(a,'/api/v1/tasks/worker-list')).body.value.find(task=>task.id===id).machine,task.machine);

 const second=await context.newPage();
 await second.goto(A.url+'/#/task/'+id);
 await second.getByRole('button',{name:'在此继续编辑',exact:true}).click();
 const oldHeaders=await response.request().allHeaders();
 const refused=await a.evaluate(async({headers,id})=>{
  const r=await fetch('/api/v1/tasks/worker-continue',{method:'POST',headers,body:JSON.stringify({args:[id,'stale-workbench-editor','This input must never reach the Worker']})});
  return {status:r.status,body:await r.json()};
 },{headers:Object.fromEntries(Object.entries(oldHeaders).filter(([name])=>name.startsWith('x-')||name==='content-type')),id});
 assert.deepEqual(refused,{status:409,body:{error:'composer_owned_elsewhere'}});
 assert.equal((await nativeStates(B.data)).reduce((n,v)=>n+(v.clientInputCounts['stale-workbench-editor']||0),0),0);
 await second.close();
 await a.reload();
 await a.waitForURL('**/#/task/'+id);
 await pane.getByText(followup,{exact:true}).waitFor();
 assert.ok(Math.abs((await divider.boundingBox()).x-after.x)<2,'reload lost split ratio');
 evidence.workbench={task:id,request:args[1],leaseRejected:refused.status,remoteNativeInputs:1,localNativeInputs:0,splitBefore:before.x,splitAfter:after.x};
 evidence.result='Web workbench journey passed';
}
