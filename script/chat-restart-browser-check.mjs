// Run against script/input-menu-preview.mjs in a fresh Playwright context.
// Production WebApp, transport and mounted chat; only HTTP/SSE are synthetic.
export default async function verifyChatRestart(page){
 const base=new URL(page.url()).origin,errors=[];
 page.on('pageerror',error=>errors.push(error.message));
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const names=Object.fromEntries(Object.entries(routes).map(([name,route])=>[route.path,name.split('.').at(-1)]));
 const item=(id,text,kind='assistant')=>({id,kind,text,status:'completed',artifacts:[]});
 const history=item('history','Retained history');
 let state={connection:'ready',phase:'idle',canSend:true,canInterrupt:false,canSteer:false,items:[history],approvals:[],reviews:[],references:[],lastReceipt:{id:'',outcome:'',message:''},hasEarlier:false,botStatus:'',message:'',revision:120,processEpoch:'before-restart'};
 let draft={revision:1,text:'',referenceIds:[]},submits=0;
 const reads=[],failedSaves=[],receiptChecks=[];
 const marker='SYNTHETIC_BAD_BODY';
 let malformedSave=false;
 await page.addInitScript({content:source.replace('export const Call=','window.fixtureCall=')+`
 window.fixtureStreams=[];
 window.EventSource=class extends EventTarget{
  constructor(){super();window.fixtureStreams.push(this)}close(){}
  emit(type,value){this.dispatchEvent(new MessageEvent(type,{data:JSON.stringify(value)}))}
 };
 `});
 await page.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname,method=names[path];
  const json=value=>route.fulfill({json:{value}});
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-restart',capabilities:{}}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/tasks/worker-list')return json([]);
  if(malformedSave&&path.startsWith('/api/v1/operations/')){
   receiptChecks.push(path.split('/').at(-1));
   return route.fulfill({status:503,json:{error:'operation_unconfirmed'}});
  }
  const args=route.request().postDataJSON()?.args??[];
  if(method==='ChatSnapshot'){
   reads.push(args);
   return json(args[0]===state.revision&&args[1]===state.botStatus&&args[2]===state.processEpoch?{changed:false}:{changed:true,snapshot:state});
  }
  if(method==='Draft')return json(draft);
  if(method==='DraftFiles')return json([]);
  if(method==='SaveDraft'&&malformedSave){
   failedSaves.push(route.request().postDataJSON().id);
   return route.fulfill({status:502,contentType:'text/html',body:marker});
  }
  if(method==='SaveDraft'){draft={...draft,...args[0],revision:draft.revision+1};return json(draft);}
  if(method==='Submit'){
   submits++;const input=args[0];
   state={...state,revision:9,items:[history,item('input',input.text,'user'),item('first-reply','First reply after restart')],lastReceipt:{id:input.id,outcome:'accepted',message:''}};
   draft={...draft,text:'',revision:draft.revision+1};
   return json(state.lastReceipt);
  }
  if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
  return json(await page.evaluate(async({method,args})=>window.fixtureCall.ByName(method,...args),{method,args}));
 });
 await page.goto(base+'/web.html#/chat');
 await page.getByText(history.text,{exact:true}).waitFor();
 await page.waitForFunction(()=>document.querySelector('.composer-editor')?.contentEditable==='true');
 await page.evaluate(()=>{window.retainedEditor=document.querySelector('.composer-editor');});
 const emit=()=>page.evaluate(value=>window.fixtureStreams.at(-1).emit('snapshot',{changed:true,snapshot:value}),state);
 // Offline restart: no reset event. Even an equal revision is a new snapshot.
 state={...state,processEpoch:'equal-restart',items:[history,item('equal','Reply at equal revision')]};
 await emit();await page.getByText('Reply at equal revision',{exact:true}).waitFor();
 // A second process starts below the old high-water mark, then handles input.
 state={...state,revision:8,processEpoch:'lower-restart',items:[history,item('lower','Ready after restart')]};
 await emit();await page.getByText('Ready after restart',{exact:true}).waitFor();
 // In-process Runtime replacement uses the same mounted observer. A delayed
 // outgoing epoch can arrive through a fresh cached read after replacement.
 const outgoing={...state,revision:121,items:[history,item('late','Stale outgoing Runtime reply')]};
 state={...state,revision:2,processEpoch:'runtime-replacement',items:[history,item('replacement','Reply from replacement Runtime')]};
 await emit();await page.getByText('Reply from replacement Runtime',{exact:true}).waitFor();
 await page.evaluate(value=>window.fixtureStreams.at(-1).emit('snapshot',{changed:true,snapshot:value}),outgoing);
 await page.waitForTimeout(650);
 if(await page.getByText('Stale outgoing Runtime reply',{exact:true}).count())throw Error('Retired Runtime replaced the current snapshot');
 await page.getByText('Reply from replacement Runtime',{exact:true}).waitFor();
 await emit();
 // Switch from cached SSE delivery to HTTP observation after a transport failure.
 await page.evaluate(()=>window.fixtureStreams.at(-1).onerror?.());
 await page.getByRole('textbox').fill('First message after restart');
 await page.locator('button.send').click();
 await page.getByText('First reply after restart',{exact:true}).waitFor();
 if(submits!==1)throw Error('Input was replayed');
 // Legacy/missing epoch metadata: reset must reach the already mounted observer.
 delete state.processEpoch;state={...state,revision:3,items:[history,item('fallback','Reply after stream reset')]};
 await page.evaluate(()=>window.fixtureStreams.at(-1).emit('reset',{}));
 await page.getByText('Reply after stream reset',{exact:true}).waitFor();
 if(!reads.some(args=>args[0]===0&&args[2]===''))throw Error('Reset did not clear the observation baseline');
 if(!await page.evaluate(()=>window.retainedEditor===document.querySelector('.composer-editor')))throw Error('Chat remounted during restart');
 const feedback=page.locator('[data-transient-feedback] [role=status]');
 const localized=key=>page.evaluate(async key=>(await import('/src/i18n/core.ts')).formatMessage(document.documentElement.lang,key),key);
 // A native drag may fail after some files were added. A bridge exception
 // must not become feedback or change which attachments the host selected.
 await page.evaluate(error=>window.dispatchEvent(new CustomEvent('files-changed',{detail:{error,added:0}})),marker);
 await feedback.waitFor();
 if(await feedback.textContent()!==await localized('chat.attachmentUpdateFailed'))throw Error('Attachment feedback leaked the bridge error');
 await page.evaluate(()=>window.dispatchEvent(new Event('files-changed')));
 await feedback.waitFor({state:'hidden'});
 // A proxy can return a non-JSON body while the original write is uncertain.
 // Never show response excerpts, lose the draft or replay that write.
 malformedSave=true;
 const text='Unsent text after restart',editor=page.getByRole('textbox');
 await editor.fill(text);
 await feedback.waitFor();
 const expected=await localized('chat.draftSaveFailed');
 if(await feedback.textContent()!==expected||await page.getByText(marker,{exact:false}).count())throw Error('Draft feedback exposed an exception or response excerpt');
 if(await editor.textContent()!==text||submits!==1)throw Error('Draft failure lost or sent the edit');
 if(failedSaves.length!==1||!failedSaves[0]||receiptChecks.length!==3||!receiptChecks.every(id=>id===failedSaves[0]))
  throw Error('Draft failure replayed the write or lost its original receipt');
 if(errors.length)throw Error(errors.join('\n'));
 return {fixture:true,submits,equalRevision:true,lowerRevision:true,resetFallback:true,chatRetained:true,runtimeReplacement:true,retiredEpochRejected:true,
  malformedDraftSaves:failedSaves.length,originalReceiptChecks:receiptChecks.length};
}
