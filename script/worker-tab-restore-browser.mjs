// Run against script/input-menu-preview.mjs with the real desktop renderer.
export default async function workerTabRestore(page) {
 const base=new URL(page.url()).origin;
 const runtime=await (await page.request.get(base+'/wails/runtime.js')).text();
 const visibleTask={id:'visible-worker',title:'Visible synthetic Worker',status:'completed'};
 const missingTask='saved-worker-from-a-different-profile';
 let listRequest,releaseList,rejectList;
 const detailReads=[];
 await page.exposeFunction('readRestoreFixture',(method,id)=>{
  if(method==='WorkerTasks'){
   return new Promise((resolve,reject)=>{
    releaseList=resolve;
    rejectList=reject;
    listRequest?.();
   });
  }
  detailReads.push(id);
  if(method==='WorkerTaskHistory')return {status:'completed',messages:[]};
  return {observation:{task:visibleTask,items:[],revision:'fixture'},rows:[]};
 });
 const fixture=runtime.replace('switch(method){',`switch(method){
  case 'WorkerTasks':case 'WorkerTaskHistory':case 'WorkerTaskUpdates':return window.readRestoreFixture(method,args[0]);
  case 'LanguagePreferences':return {preference:'en',locale:'en',revision:1};`);
 await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({contentType:'text/javascript',body:fixture}));
 await page.addInitScript(()=>{
  const task=new URLSearchParams(location.search).get('restore');
  if(task)localStorage.setItem('caelis.chat.split',JSON.stringify({open:true,ratio:.5,task}));
 });
 const pane=page.locator('.desktop-worker-pane');
 const list=pane.locator('.desktop-worker-list');
 const row=list.getByRole('button',{name:/Visible synthetic Worker/});
 const assert=async(action,name)=>{try{await action()}catch(error){throw Error(name,{cause:error})}};
 const open=async task=>{
  detailReads.length=0;
  const requested=new Promise(resolve=>{listRequest=resolve});
  await page.goto(base+'/index.html?surface=context&restore='+task);
  await assert(()=>list.waitFor({timeout:2500}),'The task list must be visible while validating a saved tab');
  await requested;
  if(detailReads.length)throw Error('The renderer read Worker detail before validating the saved task');
 };
 await open(missingTask);
 releaseList([visibleTask]);
 await pane.locator('.worker-history-toggle').click();
 await row.waitFor();
 await page.waitForFunction(()=>JSON.parse(localStorage.getItem('caelis.chat.split')).task==='');
 if(detailReads.includes(missingTask))throw Error('The renderer requested an unavailable task');

 await open(visibleTask.id);
 rejectList(Error('Synthetic temporary list failure'));
 const requestedAgain=new Promise(resolve=>{listRequest=resolve});
 await requestedAgain;
 if(await page.evaluate(()=>JSON.parse(localStorage.getItem('caelis.chat.split')).task)!==visibleTask.id)
  throw Error('A failed list read discarded the saved Worker');
 releaseList([visibleTask]);
 await pane.getByRole('tab',{name:visibleTask.title,selected:true}).waitFor();
 await page.waitForFunction(()=>document.querySelector('.desktop-worker-detail:not([hidden])'));
 if(await list.isVisible())throw Error('The renderer did not restore an available task');

 await open(visibleTask.id);
 await pane.getByRole('button',{name:'New tab',exact:true}).click();
 releaseList([visibleTask]);
 await pane.locator('.worker-history-toggle').click();
 await row.waitFor();
 await page.waitForFunction(()=>JSON.parse(localStorage.getItem('caelis.chat.split')).task==='');
 if(detailReads.length)throw Error('A delayed saved-task restore overrode an explicit new tab');
 return {unavailableRestoresToList:true,availableRestoresAfterTransientFailure:true,lateRestoreDoesNotOverrideNewTab:true};
}
