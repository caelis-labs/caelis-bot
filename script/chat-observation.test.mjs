import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ConversationOrder,FileObservationOrder,SubmissionProgress,DraftQueue,acceptedDraftSettled,canRestoreDraft,composerFiles,visibleDraftFiles,finishFileBatch,readDraftAndFiles,retryRead,sameComposerSnapshot,canComposeNextSteer,observeRejection,userDelivery} from '../frontend/src/chat-observation.ts';
import {canSubmit} from '../frontend/src/chat-presentation.ts';
import {settingsDestination,settingsSections} from '../frontend/src/settings-navigation.ts';

const steerTarget={processEpoch:'host',currentTurn:'turn'};
const steerAttempt=id=>({...steerTarget,request:{id,text:'same text',fileIds:[`file-${id}`],referenceIds:[]},editRevision:3,progress:new SubmissionProgress()});
const sendingRow=id=>({id:`outgoing:${id}`,requestId:id,status:'sending',kind:'user',turnKey:'turn',text:'same text'});
const head={...steerTarget,connection:'ready',phase:'sending',canSteer:true,canSend:false,canInterrupt:true,references:[],
 lastReceipt:{id:'A',outcome:'unknown',pending:true},items:[sendingRow('A')]};

test('desktop can send C once the host queues B while A is still in flight',()=>{
 const a=steerAttempt('A'),b=steerAttempt('B'),c=steerAttempt('C');
 assert.equal(canComposeNextSteer(head,a,false),true);
 assert.equal(canComposeNextSteer(head,b,false),false,'the head receipt does not own B');
 const queued={...head,items:[...head.items,sendingRow('B')]};
 assert.equal(sameComposerSnapshot(head,queued),false,'only the host row changed');
 assert.equal(canComposeNextSteer(queued,b,false),true);
 assert.equal(canSubmit(queued),true);
 assert.equal(b.progress.outcome,'sending','handoff is not acceptance');
 assert.equal(canComposeNextSteer(queued,c,false),false);
 assert.equal(sameComposerSnapshot(queued,{...queued,items:[...queued.items,{kind:'assistant',text:'stream'}]}),true);
 assert.equal(canComposeNextSteer({...queued,lastReceipt:{id:'',outcome:''}},b,false),true);
 assert.equal(canComposeNextSteer(queued,b,true),false);
 assert.equal(canComposeNextSteer(head,a,true),false);
});

test('only a matching desktop steer in the original owner and turn releases the composer',()=>{
 const b=steerAttempt('B'),row=sendingRow('B'),queued={...head,items:[row]};
 for(const change of [{turnKey:''},{turnKey:'other'},{kind:'assistant'},{status:'accepted'},{status:'unknown'},
  {status:'rejected'},{id:'history:B'},{requestId:'A'}]){
  const other={...head,items:[{...row,...change}]};
  assert.equal(canComposeNextSteer(other,b,false),false,JSON.stringify(change));
  assert.equal(sameComposerSnapshot(queued,other),false);
 }
 for(const change of [{canSteer:false},{processEpoch:'replacement'},
  {currentTurn:'next',items:[{...row,turnKey:'next'}]},{lastReceipt:{id:'B',outcome:'unknown'}},
  {lastReceipt:{id:'B',outcome:'rejected'}}]){
  const changed={...queued,...change};
  assert.equal(canComposeNextSteer(changed,b,false),false,JSON.stringify(change));
  assert.equal(sameComposerSnapshot(queued,changed),false);
 }
 b.request.quoted={localId:'other-conversation'};
 assert.equal(canComposeNextSteer(queued,b,false),false);
 const exact={...queued,quotedReceipt:{id:'B',outcome:'unknown',pending:true}};
 assert.equal(canComposeNextSteer(exact,b,false),true);
 b.progress.observe('rejected');
 assert.equal(canComposeNextSteer(exact,b,false),false);
});

test('a steer reconciliation timeout shows not sent and preserves the original draft and file batch',()=>{
 const b=steerAttempt('B'),receipt={id:'B',outcome:'rejected',rejection:'steer_reconcile_timeout'};
 const pendingFiles=new Map([['A',['file-A']],['B',b.request.fileIds],['C',['file-C']]]);
 const files=['file-A','file-B','file-C'].map(id=>({id}));
 const result=observeRejection(b,receipt,b);
 assert.equal(result.updateEditor,true);
 assert.equal(canRestoreDraft(b.editRevision,3,false),true);
 assert.equal(b.progress.outcome,'rejected');
 assert.throws(()=>b.progress.synchronize(async()=>{}));
 finishFileBatch(pendingFiles,receipt.id,b.progress.outcome,true);
 assert.deepEqual(visibleDraftFiles(files,{},pendingFiles.values()),[files[1]]);
 for(const status of ['sending','unknown','rejected']){
  assert.deepEqual(userDelivery({...sendingRow('B'),status},result.timedOut),{status:'rejected',label:'chat.steerReconcileTimeout'});
 }
 assert.equal(userDelivery(sendingRow('A')),null);
 assert.equal(userDelivery({...sendingRow('A'),status:'unknown'}).label,'chat.statusUnknown');
 assert.equal(userDelivery({...sendingRow('A'),status:'rejected'}).label,'chat.statusNotSent');
 assert.equal(observeRejection(b,receipt,b).updateEditor,false,'a late duplicate cannot restore twice');
 assert.equal(b.progress.observe('accepted'),'rejected');
});

test('a late steer timeout keeps its own feedback without replacing a newer draft or submission',()=>{
 const receipt={id:'B',outcome:'rejected',rejection:'steer_reconcile_timeout'};
 const b=steerAttempt('B'),c=steerAttempt('C');
 assert.equal(observeRejection(c,receipt,c),null);
 const earlier=observeRejection(b,receipt,c);
 assert.deepEqual(earlier,{updateEditor:false,timedOut:true});
 assert.equal(c.progress.outcome,'sending');
 const edited=steerAttempt('B');
 assert.equal(observeRejection(edited,receipt,edited).timedOut,true);
 assert.equal(canRestoreDraft(edited.editRevision,4,false),false);
 assert.equal(canRestoreDraft(edited.editRevision,3,true),false);
 const accepted=steerAttempt('B');accepted.progress.observe('accepted');
 assert.equal(observeRejection(accepted,receipt,accepted),null);
 const rejected={...head,lastReceipt:{id:'B',outcome:'rejected'}};
 assert.equal(sameComposerSnapshot(rejected,{...rejected,lastReceipt:receipt}),false);
});

test('a late unknown desktop steer keeps its files out of newer batches until its own terminal receipt',()=>{
 const files=['a','b','c'].map(id=>({id}));
 const sending=new Map([['A',['a']],['B',['b']]]);
 const visible=()=>visibleDraftFiles(files,{},sending.values());
 finishFileBatch(sending,'A','pending',true);
 finishFileBatch(sending,'A','unknown',true);
 assert.deepEqual(visible(),[files[2]]);
 finishFileBatch(sending,'B','rejected',true);
 assert.deepEqual(visible(),[files[1],files[2]]);
 finishFileBatch(sending,'A','accepted',true);
 assert.deepEqual(visibleDraftFiles(files,{cleanupPending:true,consumedFileIds:['a']},sending.values()),[files[1],files[2]]);
 assert.equal(sending.size,0);
 sending.set('web',['c']);
 finishFileBatch(sending,'web','unknown',false);
 assert.deepEqual(visible(),files);
});

test('a picker refresh excludes every in-flight steer and only its own batch settles',()=>{
 const files=['a','b','c'].map(id=>({id}));
 const sending=new Map([['first',['a']],['second',['b']]]);
 assert.deepEqual(visibleDraftFiles(files,{},sending.values()),[files[2]]);
 sending.delete('first');
 assert.deepEqual(visibleDraftFiles(files,{cleanupPending:true,consumedFileIds:['a']},sending.values()),[files[2]]);
 assert.deepEqual(visibleDraftFiles(files,{},sending.values()),[files[0],files[2]]);
});

test('a late poll cannot replace a refreshed outbox at the same backend revision',()=>{
 const state=new ConversationOrder();state.reset();
 const poll=state.request(),refresh=state.request();
 assert.equal(state.accept(refresh,12),true);
 assert.equal(state.accept(poll,12),false);
 assert.equal(state.accept(state.request(),11),false);
 assert.equal(state.accept(state.request(),12),true);
});
test('closing and reopening creates a fresh baseline and rejects hidden-surface reads',()=>{
 const state=new ConversationOrder();const closing=state.request();state.accept(closing,25);
 state.reset();assert.equal(state.revision,0);assert.equal(state.accept(closing,30),false);
 assert.equal(state.accept(state.request(),25),true);
});
test('a retained observer accepts lower and equal revisions from a replacement service',()=>{
 const order=new ConversationOrder();
 assert.equal(order.accept(order.request(),120,'before-restart'),true);
 assert.equal(order.accept(order.request(),8,'after-restart'),true);
 assert.equal(order.revision,8);
 assert.equal(order.processEpoch,'after-restart');
 assert.equal(order.accept(order.request(),7,'after-restart'),false);
 assert.equal(order.accept(order.request(),9,'after-restart'),true);
 assert.equal(order.accept(order.request(),9,'another-restart'),true);
});
test('changing service epoch rejects all old in-flight reads without weakening request order',()=>{
 const order=new ConversationOrder();order.accept(order.request(),120,'old');
 const latePoll=order.request(),restart=order.request(),lateRefresh=order.request();
 assert.equal(order.accept(restart,8,'new'),true);
 assert.equal(order.accept(latePoll,121,'old'),false);
 assert.equal(order.accept(lateRefresh,122,'old'),false);
 const older=order.request(),newer=order.request();
 assert.equal(order.accept(newer,9,'new'),true);
 assert.equal(order.accept(older,8,'third'),false,'a stale request cannot change epoch');
 assert.equal(order.processEpoch,'new');
 order.reset();assert.equal(order.processEpoch,'');
 assert.equal(order.accept(newer,10,'third'),false,'hidden-surface reads cannot change epoch');
});
test('a delayed old epoch cannot return through a request made after Runtime replacement',()=>{
 const order=new ConversationOrder();
 assert.equal(order.accept(order.request(),120,'runtime-a'),true);
 assert.equal(order.accept(order.request(),9,'runtime-b'),true);
 assert.equal(order.accept(order.request(),121,'runtime-a'),false);
 assert.equal(order.revision,9);
 assert.equal(order.processEpoch,'runtime-b');
 assert.equal(order.accept(order.request(),10,'runtime-b'),true);
 assert.equal(order.accept(order.request(),1,'runtime-c'),true);
 assert.equal(order.accept(order.request(),11,'runtime-b'),false);
});
test('polling and direct acceptance consume the draft once, including delayed completion',async()=>{
 const state=new SubmissionProgress();let resolve,count=0;
 const read=()=>{count++;return new Promise(r=>resolve=r);};
 state.observe('accepted');const poll=state.synchronize(read);
 state.observe('accepted');const direct=state.synchronize(read);
 assert.equal(poll,direct);await Promise.resolve();assert.equal(count,1);
 resolve();await Promise.all([poll,direct]);assert.equal(state.observe('unknown'),'accepted');
});
test('accepted send remains accepted while only failed draft reads recover',async()=>{
 const state=new SubmissionProgress();let reads=0;
 assert.throws(()=>state.synchronize(async()=>{}));state.observe('accepted');
 const read=()=>{reads++;return Promise.reject(new Error('draft offline'));};
 await assert.rejects(state.synchronize(read));assert.equal(state.outcome,'accepted');
 await assert.rejects(state.synchronize(read));assert.equal(reads,2);
 await state.synchronize(async()=>{reads++;});
 await state.synchronize(read);assert.equal(reads,3);
 assert.equal(state.observe('rejected'),'accepted');
});
test('accepted image send settles from the backend journal even while selection persistence fails',()=>{
 const request={text:'',fileIds:['pasted-image'],referenceIds:[]};
 const old={revision:4,text:'',referenceIds:[]};
 assert.equal(acceptedDraftSettled(request,4,old),false);
 const failed={...old,revision:5,cleanupPending:true,consumedFileIds:['pasted-image'],notice:'cleanup not saved'};
 assert.equal(acceptedDraftSettled(request,4,failed),true);
 assert.equal(acceptedDraftSettled(request,4,{...failed,consumedFileIds:['other-image']}),false);
 assert.deepEqual(visibleDraftFiles([{id:'pasted-image'},{id:'new-dropped-image'}],failed),[{id:'new-dropped-image'}]);
 assert.equal(acceptedDraftSettled(request,4,{...old,revision:5}),true);
 const captioned={text:'describe',fileIds:['dropped-file'],referenceIds:['reference-one']};
 assert.equal(acceptedDraftSettled(captioned,7,{revision:8,text:'new draft',referenceIds:[]}),true);
});
test('a slow accepted Draft read cannot overwrite a newer files-changed selection',async()=>{
 const order=new FileObservationOrder();let releaseDraft,releaseFiles;
 const slowDraft=new Promise(resolve=>releaseDraft=resolve);
 const acceptedTicket=order.request();
 let fileReads=0;
 const acceptedRead=readDraftAndFiles(()=>slowDraft,()=>{fileReads++;return new Promise(resolve=>releaseFiles=resolve);});
 assert.equal(fileReads,0,'DraftFiles started before draft cleanup');
 releaseDraft({revision:2,text:'',referenceIds:[]});
 await Promise.resolve();
 assert.equal(fileReads,1);
 const eventTicket=order.request();
 let visible=[];
 if(order.accept(eventTicket))visible=[{id:'new-image'}];
 releaseFiles([]); // The older in-flight native read returns after the event.
 const [,oldFiles]=await acceptedRead;
 if(order.accept(acceptedTicket))visible=oldFiles;
 assert.deepEqual(visible,[{id:'new-image'}]);
 order.reset();assert.equal(order.accept(eventTicket),false);
});
test('late acceptance does not restore the submitted draft over newer text or attachments',async(t)=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const queue=new DraftQueue(),fileOrder=new FileObservationOrder(),progress=new SubmissionProgress();
 const filesStarted=Promise.withResolvers(),oldFiles=Promise.withResolvers();
 const submittedEdit=5,currentEdit=6;
 let visibleText='next text',visibleFiles=[],savedRevision=12;
 const saves=[];
 queue.enqueue(async()=>{saves.push([savedRevision,visibleText]);});
 const accepted=progress.observe('accepted');
 assert.equal(accepted,'accepted');
 const fileTicket=fileOrder.request();
 const synchronization=progress.synchronize(()=>queue.read(async()=>{
  const [draft,files]=await readDraftAndFiles(async()=>({revision:13,text:''}),()=>{
   filesStarted.resolve();
   return oldFiles.promise;
  });
  savedRevision=draft.revision;
  if(canRestoreDraft(submittedEdit,currentEdit,false))visibleText=draft.text;
  if(fileOrder.accept(fileTicket))visibleFiles=files;
 }));
 await filesStarted.promise;
 const selected=[{id:'new-file'}];
 if(fileOrder.accept(fileOrder.request()))visibleFiles=selected;
 t.mock.timers.tick(2000);
 const flush=queue.flush();
 assert.deepEqual(saves,[]);
 oldFiles.resolve([]);
 await Promise.all([synchronization,flush]);
 assert.equal(visibleText,'next text');
 assert.deepEqual(visibleFiles,selected);
 assert.deepEqual(saves,[[13,'next text']]);
 assert.equal(canRestoreDraft(5,5,true),false);
 assert.equal(canRestoreDraft(5,5,false),true);
});

test('draft reconciliation reads after an active save and before the next queued replacement',async(t)=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const queue=new DraftQueue(),firstStarted=Promise.withResolvers(),releaseFirst=Promise.withResolvers();
 const events=[];
 queue.enqueue(async()=>{
  firstStarted.resolve();
  await releaseFirst.promise;
  events.push('first save');
 });
 t.mock.timers.tick(400);
 await firstStarted.promise;
 queue.enqueue(async()=>{events.push('newest save');});
 const read=queue.read(async()=>{events.push('accepted read');});
 const flush=queue.flush();
 assert.deepEqual(events,[]);
 releaseFirst.resolve();
 await Promise.all([read,flush]);
 assert.deepEqual(events,['first save','accepted read','newest save']);
});

test('a failed reconciliation read releases the draft queue for recovery',async()=>{
 const queue=new DraftQueue(),release=Promise.withResolvers(),events=[];
 const failed=assert.rejects(queue.read(async()=>{
  await release.promise;
  throw new Error('attachment read failed');
 }),/attachment read failed/);
 queue.enqueue(async()=>{events.push('handled pending edit');});
 const flush=queue.flush();
 assert.deepEqual(events,[]);
 release.resolve();
 await Promise.all([failed,flush]);
 await queue.read(async()=>{events.push('recovered draft read');});
 assert.deepEqual(events,['handled pending edit','recovered draft read']);
});

test('a failed initial observation recovers without reopening the surface and stops after success',async(t)=>{
 t.mock.timers.enable({apis:['setTimeout']});let reads=0,failures=0;const observed=[];
 const cancel=retryRead(async()=>{if(++reads===1)throw new Error('host unavailable');return 'original draft';},v=>observed.push(v),()=>failures++);
 await Promise.resolve();await Promise.resolve();assert.equal(failures,1);
 t.mock.timers.tick(3000);await Promise.resolve();await Promise.resolve();
 assert.deepEqual(observed,['original draft']);assert.equal(reads,2);
 t.mock.timers.tick(6000);await Promise.resolve();assert.equal(reads,2);cancel();
});
test('closing a surface cancels retries and rejects a delayed original read',async(t)=>{
 t.mock.timers.enable({apis:['setTimeout']});let resolve,reads=0;const observed=[];
 const cancel=retryRead(()=>{reads++;return new Promise(r=>resolve=r);},v=>observed.push(v));
 cancel();resolve('old draft');await Promise.resolve();assert.deepEqual(observed,[]);
 const stop=retryRead(async()=>{reads++;throw new Error('offline');},v=>observed.push(v));
 await Promise.resolve();await Promise.resolve();stop();t.mock.timers.tick(6000);await Promise.resolve();
 assert.equal(reads,2);assert.deepEqual(observed,[]);
});
test('uncertain submissions stay uncertain until that exact request is confirmed',()=>{
 const state=new SubmissionProgress();assert.equal(state.observe(''),'unknown');
 assert.throws(()=>state.synchronize(async()=>{}));assert.equal(state.observe('accepted'),'accepted');
});
test('settings unify connections and models while native repair links remain valid',()=>{
 assert.deepEqual(settingsSections,['general','appearance','contentPacks','connections','chatConnections','plugins','machines','extras','permissions','updates']);
 assert.equal(settingsDestination('runtime'),'connections');assert.equal(settingsDestination('models'),'connections');assert.equal(settingsDestination('machines'),'machines');
 assert.equal(settingsDestination('connections'),'connections');assert.equal(settingsDestination('telegram'),'telegram');assert.equal(settingsDestination('chat'),'chatConnections');assert.equal(settingsDestination('capture'),'extras');
 assert.equal(settingsDestination('execution'),'connections');assert.equal(settingsDestination('setup'),'setup');
 assert.equal(settingsDestination('invalid'),null);
});

test('typing waits for a quiet period, and send flush waits for the newest replacement',async(t)=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const queue=new DraftQueue(),writes=[];let release;
 queue.enqueue(async()=>{writes.push('first');await new Promise(resolve=>release=resolve);});
 t.mock.timers.tick(399);await Promise.resolve();assert.deepEqual(writes,[]);
 t.mock.timers.tick(1);await Promise.resolve();assert.deepEqual(writes,['first']);
 queue.enqueue(async()=>{writes.push('intermediate');});
 queue.enqueue(async()=>{writes.push('newest');});
 let flushed=false;const sending=queue.flush().then(()=>flushed=true);
 await Promise.resolve();assert.equal(flushed,false);release();await sending;
 assert.deepEqual(writes,['first','newest']);assert.equal(flushed,true);
 queue.enqueue(async()=>{writes.push('after send');});
 t.mock.timers.tick(400);await queue.flush();assert.equal(writes.at(-1),'after send');
});

test('draft debounce reduces rapid input to one durable replacement and switch flushes immediately',async(t)=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const queue=new DraftQueue(),saved=[];
 for(let n=1;n<=35;n++){
  queue.enqueue(async()=>{saved.push(n);});
  t.mock.timers.tick(32);
 }
 await Promise.resolve();assert.deepEqual(saved,[]);
 await queue.flush();assert.deepEqual(saved,[35]);
 queue.enqueue(async()=>{saved.push(36);});
 t.mock.timers.tick(399);await Promise.resolve();assert.deepEqual(saved,[35]);
 t.mock.timers.tick(1);await queue.flush();assert.deepEqual(saved,[35,36]);
});

test('continuous typing persists the latest full draft at every maximum interval',async(t)=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const queue=new DraftQueue(),saved=[];
 for(let n=1;n<=65;n++){
  queue.enqueue(async()=>{saved.push(n);});
  t.mock.timers.tick(100);
  await Promise.resolve();await Promise.resolve();
 }
 assert.deepEqual(saved,[20,40,60]);
 t.mock.timers.tick(400);await queue.flush();
 assert.deepEqual(saved,[20,40,60,65]);
});

test('an expired maximum interval sends only the newest edit after an in-flight write',async(t)=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const queue=new DraftQueue(),saved=[];let release;
 queue.enqueue(async()=>{saved.push(1);await new Promise(resolve=>release=resolve);});
 t.mock.timers.tick(400);await Promise.resolve();
 for(let n=2;n<=26;n++){
  queue.enqueue(async()=>{saved.push(n);});
  t.mock.timers.tick(100);
  await Promise.resolve();
 }
 assert.deepEqual(saved,[1]);
 release();for(let n=0;n<5;n++)await Promise.resolve();
 assert.deepEqual(saved,[1,26],'the expired deadline starts the pending write without an explicit flush');
 await queue.flush();
 assert.deepEqual(saved,[1,26]);
});

test('a failed replacement stays failed across a newer edit and cannot confirm a switch',async(t)=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const queue=new DraftQueue();let release;
 let stored='remote edit',revision=1;
 const replace=async(text)=>{if(revision!==0)throw new Error('CAS conflict');stored=text;revision++;};
 queue.enqueue(async()=>{await new Promise(resolve=>release=resolve);await replace('old local edit');});
 t.mock.timers.tick(400);await Promise.resolve();
 queue.enqueue(()=>replace('new local edit'));
 const barrier=queue.flush();release();
 await assert.rejects(barrier,/CAS conflict/);
 assert.equal(stored,'remote edit');
});

test('history and streaming snapshots preserve Composer props until a control fact changes',()=>{
 const before={connection:'ready',phase:'working',maintenance:'',canSend:false,canSteer:true,canInterrupt:true,lastReceipt:{id:'original',outcome:'unknown'},references:[],items:[{id:'one',text:'first'}],revision:3};
 const stream={...before,revision:4,items:[{id:'one',text:'stream chunk'}]};
 assert.equal(sameComposerSnapshot(before,stream),true);
 assert.equal(sameComposerSnapshot(before,{...stream,predictionKey:'new'}),false);
 assert.equal(sameComposerSnapshot(before,{...stream,scheduled:!before.scheduled}),false);
 assert.equal(sameComposerSnapshot(before,{...stream,connectionIssue:'setup_required'}),false);
 assert.equal(sameComposerSnapshot(before,{...stream,lastReceipt:{id:'original',outcome:'accepted'}}),false);
 assert.equal(sameComposerSnapshot(before,{...stream,canSend:true}),false);
 assert.equal(sameComposerSnapshot(before,{...stream,references:[{id:'reference'}]}),false);
});

test('the selected runtime staying idle does not hide changes in a quoted receipt',()=>{
 const current={connection:'ready',phase:'idle',canSend:true,canSteer:false,canInterrupt:false,lastReceipt:{id:'selected-runtime',outcome:'accepted'},references:[]};
 const waiting={...current,quotedReceipt:{id:'original-quote',outcome:'unknown',pending:true}};
 const lost={...current,quotedReceipt:{id:'original-quote',outcome:'unknown'}};
 const accepted={...current,quotedReceipt:{id:'original-quote',outcome:'accepted'}};
 assert.equal(sameComposerSnapshot(current,waiting),false);
 assert.equal(sameComposerSnapshot(waiting,{...waiting}),true);
 assert.equal(sameComposerSnapshot(waiting,lost),false);
 assert.equal(sameComposerSnapshot(lost,accepted),false);
});

test('a failed draft write rejects the send and window-switch barrier',async()=>{
 const queue=new DraftQueue();
 queue.enqueue(async()=>{throw new Error('disk failed');});
 await assert.rejects(queue.flush(),/disk failed/);
 queue.enqueue(async()=>{});
 await queue.flush();
});

test('a confirmed refusal cannot be downgraded by a late timeout',()=>{
 const progress=new SubmissionProgress();
 assert.equal(progress.observe('rejected'),'rejected');
 assert.equal(progress.observe('unknown'),'rejected');
 assert.equal(progress.observe(''),'rejected');
 assert.throws(()=>progress.synchronize(async()=>{}));
});

test('a rejected same-path batch stays separate from D on refresh, reselect and explicit restore',()=>{
 const [a,b,c]=['a','b','c'].map(id=>({id,name:'same.png',submitted:true}));
 const sending=new Map([['A',['a']],['B',['b']],['C',['c']]]);
 const read=(selection,restored=[])=>composerFiles(visibleDraftFiles(selection,{},sending.values()),restored);
 assert.deepEqual(read([a,b,c]),{files:[],unsent:[]});
 finishFileBatch(sending,'A','accepted',true);
 finishFileBatch(sending,'B','rejected',true);
 assert.deepEqual(read([{...b,reserved:true},c]),{files:[],unsent:[]});
 finishFileBatch(sending,'C','accepted',false);
 assert.deepEqual(read([b]),{files:[],unsent:[b]});
 const latest={id:'e',name:'same.png'};
 assert.deepEqual(read([b,latest]),{files:[latest],unsent:[b]});
 assert.deepEqual(read([b],['b']),{files:[b],unsent:[]});
 assert.deepEqual(read([b]),{files:[],unsent:[b]});
 assert.deepEqual(composerFiles(visibleDraftFiles([b],{cleanupPending:true,consumedFileIds:['b']}),['b']),{files:[],unsent:[]});
});

test('TaskMessageAction keeps running badge steady, surfaces real failures, rejects out-of-order snapshots, and isolates switched tasks',async t=>{
 const priorWindow=globalThis.window;
 if(!globalThis.window)globalThis.window={addEventListener(){},removeEventListener(){}};
 t.after(()=>{if(priorWindow===undefined)delete globalThis.window;else globalThis.window=priorWindow;});
 const {createServer}=await import('vite');
 const {default:React}=await import('react');
 const {renderToStaticMarkup}=await import('react-dom/server');
 const server=await createServer({server:{middlewareMode:true,ws:false,watch:null},appType:'custom'});
 t.after(()=>server.close());
 const {TaskMessageAction}=await server.ssrLoadModule('/src/Panel.tsx');
 const {knownWorkerTaskStatusKey}=await server.ssrLoadModule('/src/WorkerOutput.tsx');

 const renderBadge=(task,status)=>{
  const state=knownWorkerTaskStatusKey(status);
  return renderToStaticMarkup(React.createElement(TaskMessageAction,{task,text:task.title,state,report(){}}));
 };

 const order=new ConversationOrder();
 let statuses={};
 const apply=(ticket,rev,epoch,next)=>{
  if(!order.accept(ticket,rev,epoch))return false;
  statuses=next;
  return true;
 };

 // Initial running state and in-flight /state read (unchanged revision, status stays working).
 assert.equal(apply(order.request(),1,'ep-1',{taskA:'working',taskB:'working'}),true);
 const runningHtml=renderBadge({id:'taskA',title:'Task A'},statuses.taskA);
 assert.ok(runningHtml.includes('data-state="native.taskRunning"'));
 assert.ok(runningHtml.includes('worker-spinner'));
 assert.ok(!runningHtml.includes('>?<'));

 // Out-of-order late poll vs real 503 failure on taskB only (taskA stays working).
 const earlyTicket=order.request();
 const failTicket=order.request();
 assert.equal(apply(failTicket,2,'ep-1',{taskA:'working'}),true);
 assert.equal(apply(earlyTicket,1,'ep-1',{taskA:'working',taskB:'working'}),false,'stale older ticket must not overwrite real failure');

 const taskAHtml=renderBadge({id:'taskA',title:'Task A'},statuses.taskA);
 const taskBFailedHtml=renderBadge({id:'taskB',title:'Task B'},statuses.taskB);
 assert.ok(taskAHtml.includes('data-state="native.taskRunning"'),'healthy task keeps running badge during sibling failure');
 assert.ok(!taskBFailedHtml.includes('data-state="native.taskRunning"'));
 assert.ok(taskBFailedHtml.includes('>?<'),'real 503/disconnect failure must surface unknown ? badge');

 // Recovery restores taskB, and a lower-revision or retired-epoch snapshot cannot flash it back to ?.
 assert.equal(apply(order.request(),3,'ep-1',{taskA:'working',taskB:'working'}),true);
 assert.equal(apply(order.request(),2,'ep-1',{taskA:'working'}),false,'lower revision cannot revert restored badge to ?');
 assert.equal(apply(order.request(),1,'ep-2',{taskA:'working',taskB:'working'}),true);
 assert.equal(apply(order.request(),9,'ep-1',{}),false,'retired epoch cannot flash badge to ?');
 assert.ok(renderBadge({id:'taskB',title:'Task B'},statuses.taskB).includes('data-state="native.taskRunning"'));
});
