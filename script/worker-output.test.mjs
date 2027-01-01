import {test} from 'node:test';
import assert from 'node:assert/strict';
import {workerMessages,workerMessageStart} from '../frontend/src/worker-messages.ts';
import {createWorkerOutputReader,retainWorkerOutput} from '../frontend/src/worker-output-read.ts';
import {createWorkerObservationReader} from '../frontend/src/worker-observation.ts';
import {displayedWorkerTask,workerTitleDetails} from '../frontend/src/worker-title.ts';

const title=task=>workerTitleDetails(task,key=>({'chat.splitRemote':'Remote','chat.modelCustomEndpoint':'Custom endpoint','settings.acpViaCaelis':'ACP via Caelis'}[key]));

const observation=(items,status='running')=>({task:{id:'original-task',status},items,revision:'fixture'});
const transcript=(text,status='running')=>({status,messages:[{id:'original-message',role:'assistant',text}]});

test('the Worker checkpoint stays within the host limit without clipping the original window',async()=>{
 const input={id:'input',kind:'user',text:'prompt',status:'completed'};
 const notices=Array.from({length:515},(_,i)=>({id:'notice-'+i,kind:'approvalNotice',text:'question',status:'pending'}));
 const incoming={id:'reply',kind:'assistant',text:'partial',status:'inProgress'};
 let items=[input,...notices];
 const reads=[];
 const read=createWorkerObservationReader('original-task',async known=>{
  const rows=items.map(({id,status})=>({id,revision:status}));
  const changed=items.filter(({id,status})=>known[id]!==status);
  reads.push([Object.keys(known).length,changed.length]);
  if(Object.keys(known).length>512)throw Error('worker_observation_checkpoint_invalid');
  return {rows,observation:observation(changed)};
 },()=>assert.fail('an oversized window must not fall back to full reads'));
 assert.deepEqual((await read()).items,items);
 items=[input,incoming,{...notices[0],status:'answered'},...notices.slice(1)];
 assert.deepEqual((await read()).items,items);
 items=items.slice(1);
 assert.deepEqual((await read()).items,items);
 assert.deepEqual((await read()).items,items);
 assert.deepEqual(reads,[[0,516],[512,6],[512,5],[512,4]]);
});

test('a Worker delta needs the original task and an exact row revision before reusing cached text',async()=>{
 const initial={id:'reply',kind:'assistant',status:'inProgress',text:'partial'};
 const final={...initial,status:'completed',text:'final'};
 const delta=(revision,items)=>({rows:[{id:'reply',revision}],observation:observation(items)});
 const foreign=delta('other',[{...initial,text:'foreign'}]);
 foreign.observation.task.id='other-task';
 const frames=[delta('old',[initial]),foreign,delta('old',[]),delta('new',[]),delta('new',[final])];
 const requests=[];
 let full=0;
 const read=createWorkerObservationReader('original-task',async known=>{
  requests.push(known);
  return frames.shift();
 },async()=>{full++;return observation([final]);});
 assert.deepEqual((await read()).items,[initial]);
 await assert.rejects(read(),/worker_observation_identity_changed/);
 assert.deepEqual((await read()).items,[initial]);
 assert.deepEqual((await read()).items,[final]);
 assert.deepEqual((await read()).items,[final]);
 assert.equal(full,1);
 assert.deepEqual(requests,[{},{reply:'old'},{reply:'old'},{reply:'old'},{}]);
});

test('completed output survives an empty live window until its exact native history message exists',()=>{
 const original={id:'live-original',historyId:'native-original',kind:'assistant',status:'completed',text:'same text'};
 const other={...original,id:'live-other',historyId:'native-other'};
 assert.deepEqual(retainWorkerOutput([original,other],[],undefined),[original,other]);
 assert.deepEqual(retainWorkerOutput([original,other],[],{status:'completed',messages:[{id:'native-original',role:'assistant',text:'same text'}]}),[other]);
 assert.deepEqual(retainWorkerOutput([original],[{...original,text:'updated original'}],undefined),[{...original,text:'updated original'}]);
});
test('retained output has a bounded window and never deduplicates by prose',()=>{
 const values=Array.from({length:220},(_,i)=>({id:String(i),historyId:'native-'+i,text:'identical',kind:'assistant',status:'completed'}));
 const retained=retainWorkerOutput(values,[]);assert.equal(retained.length,200);assert.equal(retained[0].id,'20');
});
function reader(overrides={}){
 const state={observations:[],histories:[],observationFailures:[],historyFailures:[],time:0};
 const poll=createWorkerOutputReader({id:'original-task',readObservation:async()=>observation([]),readHistory:async()=>transcript('native history'),
  observation:value=>state.observations.push(value),history:value=>state.histories.push(value),
  observationFailed:value=>state.observationFailures.push(value),historyFailed:value=>state.historyFailures.push(value),now:()=>state.time,...overrides});
 return {...state,poll,advance:()=>{state.time+=3000}};
}

test('null Worker items are safe and the actual poller keeps reading the same task',async()=>{
 let reads=0;
 const f=reader({readObservation:async id=>{assert.equal(id,'original-task');return observation(++reads===1?null:[{id:'output',kind:'assistant',status:'streaming',text:'recovered'}])}});
 await f.poll.read();assert.deepEqual(f.observations[0].items,[]);
 await f.poll.read();assert.equal(reads,2);assert.equal(f.observations.at(-1).items[0].text,'recovered');
 assert.deepEqual(f.observationFailures,[false,false]);
});

test('a confirmed Worker model can arrive without a new timeline revision',async()=>{
 const original=observation([]);
 let next=original;
 const f=reader({stableReads:true,readObservation:async()=>next});
 await f.poll.read();
 assert.equal(f.observations[0].task.execution,undefined);

 next={...original,task:{...original.task,execution:{model:'native-worker-model'}}};
 await f.poll.read();
 await f.poll.read();
 assert.equal(f.observations.length,2);
 assert.equal(f.observations[1].task.execution.model,'native-worker-model');

 next={...next,task:{...next.task,runtime:'codex',modelProvider:'native-provider',machine:'peer-id',machineName:'Original peer'}};
 await f.poll.read();
 await f.poll.read();
 assert.equal(f.observations.length,3);
 assert.equal(title(f.observations[2].task),'Original peer · Codex · native-provider/native-worker-model');
 next={...next,task:{...next.task,modelName:'catalog/native-worker-model'}};
 await f.poll.read();
 assert.equal(title(f.observations[3].task),'Original peer · Codex · catalog/native-worker-model');
 next={...next,task:{...next.task,runtime:'antigravity'}};
 await f.poll.read();
 next={...next,task:{...next.task,runtimeName:'Fixture Agent v2'}};
 await f.poll.read();
 await f.poll.read();
 assert.equal(f.observations.length,6);
 assert.equal(title(f.observations[5].task),'Original peer · Fixture Agent v2 · catalog/native-worker-model');
});

test('Worker titles preserve catalog route identity and omit unknown historical facts',()=>{
 const selectors=['codex/gpt-6.2-sol','openai/gpt-6.2-sol','openai@custom-office/gpt-6.2-sol'];
 for(const model of selectors)assert.equal(title({runtime:'caelis',execution:{model},modelProvider:'openai'}),`Caelis · ${model}`);
 const carbon='Gemini 4 Carbon',relay='acp:antigravity:0123456789abcdef';
 assert.equal(title({runtime:'caelis',modelSelector:relay,modelName:`Antigravity — ${carbon}`}),'ACP via Caelis · Antigravity — Gemini 4 Carbon');
 assert.equal(title({runtime:'caelis',execution:{model:relay}}),'ACP via Caelis · antigravity');
 assert.equal(title({runtime:'antigravity',execution:{model:'carbon'},modelName:carbon}),'Antigravity · Gemini 4 Carbon');
 assert.equal(title({runtime:'antigravity',runtimeName:'Agent from handshake',machine:'peer',machineName:'Mac Studio',execution:{model:'carbon'},modelName:carbon}),'Mac Studio · Agent from handshake · Gemini 4 Carbon');
 const nativeCodex={runtime:'codex',modelProvider:'openai',execution:{model:'gpt-6.2-sol'}};
 assert.equal(title({...nativeCodex,modelSelector:selectors[0]}),'Codex · codex/gpt-6.2-sol');
 assert.equal(title({...nativeCodex,modelSelector:selectors[1],machine:'peer',machineName:'Mac Studio'}),'Mac Studio · Codex · openai/gpt-6.2-sol');
 assert.equal(title({...nativeCodex,modelSelector:selectors[1],modelEndpointOverride:true}),'Codex · openai/gpt-6.2-sol · Custom endpoint');
 assert.equal(title({...nativeCodex,modelProvider:'office-gateway',execution:{model:'openai/gpt-6.2-sol'}}),'Codex · office-gateway/openai/gpt-6.2-sol');
 assert.equal(title({...nativeCodex,modelProvider:'office-gateway',execution:{model:'office-gateway/gpt-6.2-sol'}}),'Codex · office-gateway/gpt-6.2-sol');
 assert.equal(title({execution:{profile:'codex:0123456789abcdef',model:'gpt-6.2-sol'},modelProvider:'openai'}),'Codex · gpt-6.2-sol');
 assert.equal(title({execution:{model:'native-model'}}),'native-model');
 assert.equal(title({machine:'peer',modelProvider:'openai'}),'Remote');
 assert.equal(title({machineName:'Local',modelProvider:'openai'}),'');
 assert.equal(title(), '');
 const listed={id:'old',machine:'peer',machineName:'Mac Studio',runtime:'caelis'};
 assert.equal(title(displayedWorkerTask({id:'old',execution:{model:selectors[1]}},listed)),'Mac Studio · Caelis · openai/gpt-6.2-sol');
 assert.equal(title(displayedWorkerTask({id:'other'},listed)),'');
});

test('missing collections and failed reads retain observed text and history while recovery continues',async()=>{
 const original=[{id:'output',kind:'assistant',status:'streaming',text:'already received'}];
 let reads=0;
 const f=reader({readObservation:async()=>{
  reads++;if(reads===3||reads===4)throw Error('fixture disconnected');
  return reads===1?observation(original):reads===2?observation(null):observation([{...original[0],text:'continued original output'}]);
 },readHistory:async()=>{if(reads>1)throw Error('native history temporarily unavailable');return transcript('retained history')}});
 await f.poll.read();await f.poll.read();
 assert.deepEqual(f.observations.at(-1).items,original,'null collection cannot erase previously observed output');
 f.advance();await f.poll.read();
 assert.equal(f.observations.length,2,'failed observation cannot replace the prior successful projection');
 assert.equal(f.histories.at(-1).messages[0].text,'retained history');
 assert.equal(f.historyFailures.includes(true),false);assert.equal(f.observationFailures.includes(true),false);
 f.advance();await f.poll.read();
 assert.equal(f.historyFailures.at(-1),true);assert.equal(f.observationFailures.at(-1),true);
 await f.poll.read();assert.equal(f.observations.at(-1).items[0].text,'continued original output');
 assert.equal(f.observationFailures.at(-1),false);
});

test('synchronous and malformed observation failures release the in-flight guard',async()=>{
 let reads=0;
 const f=reader({readObservation:()=>{
  reads++;if(reads===1)throw Error('synchronous host refusal');
  return Promise.resolve(reads===2?{task:null,items:[]}:observation([]));
 }});
 for(let n=0;n<3;n++)await f.poll.read();
 assert.equal(reads,3);assert.deepEqual(f.observationFailures,[true,false]);
 assert.equal(f.observations.length,1);
});

test('overlapping ticks do not duplicate reads and a closed task view ignores late replies',async()=>{
 let finish,finishHistory,reads=0;
 const f=reader({readObservation:()=>{reads++;return new Promise(resolve=>finish=resolve)},readHistory:()=>new Promise(resolve=>finishHistory=resolve)});
 const first=f.poll.read();await Promise.resolve();await f.poll.read();assert.equal(reads,1);
 f.poll.close();finish(observation([{id:'late',text:'old surface'}]));finishHistory(transcript('late history'));await first;await f.poll.read();
 assert.equal(reads,1);assert.deepEqual(f.observations,[]);assert.deepEqual(f.histories,[]);
});

test('completed is separate from history readability and history read resumes after failure',async()=>{
 let histories=0;
 const f=reader({readObservation:async()=>observation([],'completed'),readHistory:async()=>{if(++histories===1)throw Error('history not ready');return transcript('final native result','completed')}});
 await f.poll.read();assert.equal(f.historyFailures.at(-1),true);assert.equal(f.observations[0].task.status,'completed');
 f.advance();await f.poll.read();assert.equal(f.histories.at(-1).messages[0].text,'final native result');
 f.advance();await f.poll.read();assert.equal(histories,2,'settled terminal history does not need repeated reads');
});


test('a failed forced history read recovers even after the live trigger leaves the observation window',async()=>{
 const row=(id,kind)=>({id,historyId:id,kind,turnKey:'turn',status:'completed',text:id});
 const anchor=row('anchor','assistant'),input=row('new-input','user'),progress=row('progress','assistant');
 const page=items=>({status:'running',messages:[],history:{items,paged:true}});
 let frame=0,reads=0;
 const views=[[anchor],[anchor,input],[anchor,input,progress],[anchor,progress]];
 const f=reader({stableReads:true,
  readObservation:async id=>{
   assert.equal(id,'original-task');
   return {...observation(views[frame]),revision:String(frame),activeTurnKey:'turn'};
  },
  readHistory:async id=>{
   assert.equal(id,'original-task');
   reads++;
   if(frame===1||frame===2)throw Error('history disconnected');
   return page(frame===0?[anchor]:[anchor,input,progress]);
  },
 });
 await f.poll.read();assert.equal(reads,1);
 frame=1;f.advance();await f.poll.read();
 assert.equal(reads,2);assert.equal(f.historyFailures.includes(true),false);
 frame=2;f.advance();await f.poll.read();
 assert.equal(reads,3);assert.equal(f.historyFailures.at(-1),true);
 assert.equal(f.observationFailures.at(-1),false);
 frame=3;f.advance();await f.poll.read();
 assert.equal(reads,4,'a successful old generation cannot suppress outstanding recovery');
 assert.equal(f.historyFailures.at(-1),false);
 assert.deepEqual(workerMessages(f.histories.at(-1),f.observations.at(-1).items).map(row=>row.id),['anchor','new-input','progress']);
 f.advance();await f.poll.read();assert.equal(reads,4,'the healthy generation settles again');
});

test('reconnect keeps a refresh pending behind the in-flight read and coalesces repeated signals',async()=>{
 let finish,reads=0;
 const value=transcript('native history','completed');
 const f=reader({stableReads:true,readObservation:async()=>observation([],'completed'),
  readHistory:id=>{
   assert.equal(id,'original-task');
   return ++reads===1?new Promise(resolve=>finish=resolve):Promise.resolve(value);
  },
 });
 const pending=f.poll.read();
 await f.poll.reconnect();await f.poll.reconnect();
 assert.equal(reads,1);
 finish(value);await pending;
 await f.poll.read();assert.equal(reads,1,'reconnect retains the history throttle');
 f.advance();await f.poll.read();
 assert.equal(reads,2);
 f.advance();await f.poll.read();
 assert.equal(reads,2);
});

test('an unchanged native revision clears the exhausted observation notice',async()=>{
 const baseline=observation([{id:'live',kind:'assistant',text:'received',status:'inProgress'}]);
 let offline=false,stale=false;
 const f=reader({stableReads:true,observationStale:value=>{stale=value;},readObservation:async()=>{
  if(offline)throw Error('connection dropped');
  return baseline;
 }});
 await f.poll.read();offline=true;
 await f.poll.read();assert.equal(f.observationFailures.includes(true),false);
 assert.equal(stale,true,'a single missed observation still disables actions on the stale snapshot');
 await f.poll.read();assert.equal(f.observationFailures.at(-1),true);
 offline=false;await f.poll.read();
 assert.equal(f.observationFailures.at(-1),false);
 assert.equal(stale,false);
 assert.equal(f.observations.length,1,'recovery never needs to repaint the identical output');
});

test('the unified Worker message protocol joins only exact Runtime identities and includes live user input',()=>{
 const user={id:'native-user-live',historyId:'msg-user',kind:'user',text:'same',status:'completed'};
 const reply={id:'native-reply-live',historyId:'msg-reply',kind:'assistant',text:'same',status:'inProgress'};
 const live=workerMessages(undefined,[user,reply]);
 assert.deepEqual(live.map(m=>[m.id,m.role]),[['msg-user','user'],['msg-reply','assistant']]);
 const history={messages:[{id:'msg-user',role:'user',text:'same'},{id:'msg-reply',role:'assistant',text:'same'}]};
 assert.deepEqual(workerMessages(history,[user,{...reply,status:'completed'}]).map(m=>m.id),['msg-user','msg-reply']);
 assert.equal(workerMessages(history,[{...reply,historyId:'',id:'legacy'}]).length,3,'legacy IDs cannot deduplicate by matching prose');
});
test('history and bounded streaming snapshots preserve a canonical message key and current text',()=>{
 const h={messages:[{id:'message',role:'assistant',text:'old progress'}]};
 const i={id:'live',historyId:'message',kind:'assistant',status:'inProgress',text:'new progress'};
 assert.equal(workerMessages(h,[i])[0].text,'new progress');
 assert.equal(workerMessages({messages:[{id:'message',role:'assistant',text:'new progress completed'}]},[i])[0].text,'new progress completed');
 assert.equal(workerMessages(undefined,[i])[0].id,workerMessages(h,[i])[0].id);
 const resumed={...i,text:'old progress extended',status:'completed'};
 assert.equal(retainWorkerOutput([], [resumed],h).length,1,'a completed native extension awaits its own full history');
 assert.equal(workerMessages(h,[resumed])[0].text,resumed.text);
});
test('unfinished replies stay between their completed native history anchors',()=>{
 const h={messages:[{id:'first',role:'user',text:'instruction'},{id:'third',role:'user',text:'steer'}]};
 const items=[['first','user'],['second','assistant'],['third','user']].map(([id,kind])=>({id:'live-'+id,historyId:id,kind,text:id,status:'inProgress'}));
 assert.deepEqual(workerMessages(h,items).map(m=>m.id),['first','second','third']);
});
test('slow native history does not block live messages, and close fences both channels',async()=>{
 let finish,reads=0;
 const f=reader({readHistory:()=>new Promise(resolve=>finish=resolve),readObservation:async()=>observation([{id:'u',historyId:'msg-u',kind:'user',text:'input '+(++reads),status:'completed'}])});
 const first=f.poll.read();await new Promise(resolve=>setImmediate(resolve));
 await f.poll.read();assert.equal(reads,2);assert.equal(f.observations.at(-1).items[0].text,'input 2');
 f.poll.close();finish(transcript('late history'));await first;
 assert.deepEqual(f.histories,[]);
});

test('a gap in live output holds only the timeline while stop targets and receipts continue to change',async()=>{
 const anchor={id:'anchor',historyId:'anchor',turnKey:'turn',kind:'user',text:'input',status:'completed'};
 const reply={...anchor,id:'reply',historyId:'reply',kind:'assistant',status:'inProgress',text:'partial'};
 const final={...reply,status:'completed',text:'final'};
 const page=items=>({status:'running',messages:[],history:{items,paged:true}});
 const waiting=Promise.withResolvers(),started=Promise.withResolvers();
 let reads=0,view={...observation([anchor]),activeTurnKey:'turn',stopToken:'first'};
 const f=reader({stableReads:true,readObservation:async()=>view,readHistory:async()=>{
  if(++reads===1)return page([anchor]);
  started.resolve();return waiting.promise;
 }});
 await f.poll.read();f.advance();
 view={...view,items:[reply],revision:'partial',stopToken:'second',pendingFollowup:'input-id'};
 const pending=f.poll.read();
 await started.promise;
 assert.equal(f.observations.at(-1).stopToken,'second');
 view={...view,items:null,stopToken:'third'};
 await f.poll.read();
 assert.equal(f.observations.at(-1).stopToken,'third');
 assert.deepEqual(f.observations.at(-1).items,[anchor],'missing rows cannot act as a new shared history anchor');
 view={...observation([final],'completed'),revision:'done',followupReceipt:{id:'input-id',outcome:'accepted'}};
 await f.poll.read();
 assert.equal(reads,2,'multiple observations must share the same history request');
 assert.equal(f.observations.at(-1).stopToken,undefined,'a slow history page cannot hold a retired stop target');
 assert.equal(f.observations.at(-1).followupReceipt.outcome,'accepted');
 assert.deepEqual(f.observations.at(-1).items,[anchor],'keep the last ordered overlay until the gap closes');
 waiting.resolve(page([anchor,reply]));
 await pending;
 assert.equal(f.observations.at(-1).task.status,'completed');
 assert.equal(f.observations.at(-1).followupReceipt.outcome,'accepted');
 assert.deepEqual(f.observations.at(-1).items,[anchor,final],'late history must reconcile the latest overlay');
});

test('returning to the original revision clears provisional controls after a failed gap read',async()=>{
 const anchor={id:'anchor',historyId:'anchor',turnKey:'turn',kind:'assistant',text:'start',status:'inProgress'};
 const baseline={...observation([anchor]),activeTurnKey:'turn'};
 let reads=0,view=baseline;
 const f=reader({stableReads:true,readObservation:async()=>view,readHistory:async()=>{
  if(++reads>1)throw Error('history offline');
  return {status:'running',messages:[],history:{items:[anchor],paged:true}};
 }});
 await f.poll.read();f.advance();
 view={...baseline,revision:'temporary',items:[{...anchor,id:'later',historyId:'later'}],stopToken:'retired'};
 await f.poll.read();
 assert.equal(f.observations.at(-1).stopToken,'retired');
 view=baseline;
 await f.poll.read();
 assert.equal(f.observations.at(-1).stopToken,undefined);
 assert.equal(f.observations.at(-1).revision,baseline.revision);
 assert.deepEqual(f.observations.at(-1).items,[anchor]);
});
test('a restarted view retains received messages while both native reads are unavailable',async()=>{
 const cached=observation([{id:'u',historyId:'msg-u',kind:'user',text:'preserved',status:'completed'}]);
 const f=reader({initialObservation:cached,readObservation:async()=>observation(null),readHistory:async()=>{throw Error('offline')}});
 await f.poll.read();assert.equal(workerMessages(undefined,f.observations[0].items)[0].text,'preserved');
});


test('terminal history arriving before the first running snapshot cannot stop history polling',async()=>{
 let resolveFirst,histories=0,observations=0;
 const f=reader({readHistory:async()=>{histories++;return transcript('finished previous turn','completed')},readObservation:()=>{observations++;return observations===1?new Promise(resolve=>resolveFirst=resolve):Promise.resolve(observation([],'working'))}});
 const first=f.poll.read();await new Promise(resolve=>setImmediate(resolve));
 resolveFirst(observation([],'working'));await first;f.advance();await f.poll.read();
 assert.equal(histories,2);
});


test('completed native history covers the real Codex prefix and Caelis UTF-8 tail bounds',()=>{
 const full='原始消息🙂'.repeat(16000)+'complete';
 const prefix=Array.from(full).slice(0,16000).join(''),codex=prefix+'…';
 assert.equal(workerMessages({messages:[{id:'message',role:'assistant',text:prefix}]},[{id:'live',historyId:'message',kind:'assistant',status:'inProgress',text:codex}])[0].text,codex,'a shorter history row does not cover a truncated extension');
 const encoded=new TextEncoder().encode(full),tail=encoded.slice(-(128<<10));
 let start=0;while((tail[start]&0xc0)===0x80)start++;
 const caelis=new TextDecoder().decode(tail.slice(start));
 for(const text of [codex,caelis]){
  const item={id:'native-live',historyId:'message',kind:'assistant',status:'inProgress',text};
  const history={messages:[{id:'message',role:'assistant',text:full}]};
  assert.equal(workerMessages(history,[item])[0].text,full,'an older bounded snapshot cannot replace full completed text');
  assert.deepEqual(retainWorkerOutput([], [item],history),[]);
 }
});

test('observed activity keeps its files, while legacy history omits tool prose',()=>{
 const artifacts=[{id:'task-file:original-task:image-output',name:'result.png'},{id:'task-file:original-task:file-change',name:'report.md'}];
 const tool={id:'tool-output',historyId:'native-tool',kind:'activity',status:'completed',text:'command output',artifacts};
 const retained=retainWorkerOutput([tool],[],{messages:[{id:'native-answer',role:'assistant',text:'Ready'}]});
 const [live]=workerMessages(undefined,retained);
 assert.equal(live.role,'tool');assert.deepEqual(live.artifacts,artifacts);assert.equal(live.tool.text,'command output');
 assert.deepEqual(workerMessages({messages:[{id:'native-tool',role:'tool',text:'legacy body',artifacts}]}),
  [{id:'native-tool',role:'assistant',text:'',status:'completed',artifacts}]);
 assert.equal(workerMessages(undefined,[{...tool,id:'',artifacts}]).length,0,'unbound files cannot become message identity');
});

test('history text alone cannot discard validated files attached to the original observation',()=>{
 const artifact={id:'task-file:original-task:output',name:'report.md'};
 const item={id:'live',historyId:'message',kind:'assistant',status:'completed',text:'Done',artifacts:[artifact]};
 const history={messages:[{id:'message',role:'assistant',text:'Done in full'}]};
 const retained=retainWorkerOutput([], [item],history);
 assert.deepEqual(retained,[item]);
 const [merged]=workerMessages(history,retained);
 assert.equal(merged.text,'Done in full');assert.deepEqual(merged.artifacts,[artifact]);
 history.messages[0].artifacts=[artifact];
 assert.deepEqual(retainWorkerOutput(retained,[],history),[],'history now owns both text and exact file');
 assert.deepEqual(workerMessages(history,[item])[0].artifacts,[artifact],'same native artifact remains one entry');
});

test('paused Worker history keeps its starting message through append and earlier-page expansion',()=>{
 const messages=Array.from({length:90},(_,index)=>({id:'message-'+(index+1)}));
 const first=messages.slice(0,50),start=workerMessageStart(first,40),anchor=first[start].id;
 assert.equal(anchor,'message-11');
 const appended=messages.slice(0,51);
 assert.equal(appended[workerMessageStart(appended,40,anchor)+9].id,'message-20','appending does not shift the same reading offset to message 21');
 const expandedAnchor=appended[Math.max(0,workerMessageStart(appended,40,anchor)-40)].id;
 assert.equal(expandedAnchor,'message-1');
 assert.equal(workerMessageStart(messages,51,expandedAnchor),0,'loading earlier then appending retains the expanded original window');
 assert.equal(workerMessageStart(messages,40),50,'explicit latest resumes the bounded tail');
 assert.equal(workerMessageStart(messages,40,'missing-original-id'),50,'missing identity has a safe bounded fallback');
});

test('deleted original environment preserves visible history and stops polling without redirecting',async()=>{
 let reads=0,unavailable=false,history=transcript('preserved history');
 const reader=createWorkerOutputReader({id:'original-task',initialHistory:history,
 readHistory:async id=>{assert.equal(id,'original-task');reads++;throw Error('original_machine_unavailable')},
 readObservation:async id=>{assert.equal(id,'original-task');reads++;throw Error('original_machine_unavailable')},
 history:value=>{history=value},observation:()=>assert.fail('must not fabricate status'),
 environmentUnavailable:value=>{unavailable=value},historyFailed:()=>{},observationFailed:()=>{}});
 await reader.read();assert.equal(unavailable,true);const before=reads;await reader.read();
 assert.equal(reads,before);assert.equal(history.messages[0].text,'preserved history');reader.close();
});

test('Worker reveal starts only after its baseline and completes without replaying history',async()=>{
 const {workerLiveReplies}=await import('../frontend/src/worker-messages.ts');
 const row=(text,status='inProgress',id='reply')=>({id,role:'assistant',text,status,artifacts:[]});
 const baseline=[row('already observed')];
 assert.equal(workerLiveReplies(undefined,baseline,new Set()).size,0);
 const next=[row('already observed and growing')];
 const live=workerLiveReplies(baseline,next,new Set());
 assert.deepEqual([...live],['reply']);
 assert.deepEqual([...workerLiveReplies(next,next,live)],['reply'],'unchanged poll retains the reveal budget');
 assert.equal(workerLiveReplies(next,[row(next[0].text,'completed')],live).size,0);
 assert.equal(workerLiveReplies(next,[row('replacement')],new Set()).size,0,'corrections are immediate');
 assert.equal(workerLiveReplies(undefined,next,live).size,0,'reopening never replays the old prefix');
 assert.deepEqual([...workerLiveReplies(next,[...next,row('new text','inProgress','new')],new Set())],['new']);
});


test('workbench keeps tool calls between history anchors after native history settles',async()=>{
 const {groupWorkerTimeline}=await import('../frontend/src/worker-messages.ts');
 const items=[
  {id:'input',historyId:'u',kind:'user',text:'Run',status:'completed',turnKey:'turn-1'},
  {id:'read',kind:'tool',text:'',status:'completed',workerTool:{kind:'read'},turnKey:'turn-1'},
  {id:'execute',kind:'tool',text:'',status:'failed',workerTool:{kind:'execute',exitCode:1},turnKey:'turn-1'},
  {id:'result',historyId:'a',kind:'assistant',text:'Done',status:'completed',turnKey:'turn-1'},
 ];
 const history={status:'completed',messages:[{id:'u',role:'user',text:'Run'},{id:'a',role:'assistant',text:'Done'}]};
 const retained=retainWorkerOutput(items,[],history,true);
 const groups=groupWorkerTimeline(workerMessages(history,retained));
 assert.deepEqual(groups.map(group=>group.map(row=>row.id)),[['u'],['observed:read'],['observed:execute'],['a']]);
 assert.equal(groups[2][0].status,'failed');
});

test('workbench makes one active history read and suppresses identical observation paints',async()=>{
 let histories=0;
 const f=reader({stableReads:true,readHistory:async()=>{histories++;return transcript('history')}});
 await f.poll.read();f.advance();await f.poll.read();f.advance();await f.poll.read();
 assert.equal(histories,1);
 assert.equal(f.observations.length,1);
});

test('public summaries and intermediate messages divide adjacent invocations, and final text stays outside the process',async()=>{
 const {workerTurns,groupWorkerTimeline}=await import('../frontend/src/worker-messages.ts');
 const row=(id,kind,more={})=>({id,historyId:id,kind,turnKey:'original-turn',text:id,status:'completed',...more});
 const tool=id=>row(id,'tool',{text:'',workerTool:{kind:'execute',title:id}});
 const items=[
  row('user','user'),row('summary-a','reasoningSummary'),row('middle-a','assistant',{workerPhase:'commentary'}),
  tool('cmd-a'),tool('cmd-b'),row('summary-b','reasoningSummary'),row('middle-b','assistant',{workerPhase:'commentary'}),
  tool('cmd-c'),row('final','assistant',{workerPhase:'final_answer'}),
 ];
 const history={messages:items.filter(item=>item.kind==='user'||item.kind==='assistant').map(item=>({id:item.id,role:item.kind,text:item.text}))};
 const original=workerMessages(history,items);
 const [turn]=workerTurns(original);
 assert.deepEqual(groupWorkerTimeline(turn.rows).map(group=>group.map(row=>row.id)),
  [['user'],['summary-a'],['middle-a'],['cmd-a','cmd-b'],['summary-b'],['middle-b'],['cmd-c'],['final']]);
 const later=items.map(item=>item.id==='cmd-a'?{...item,workerTool:{...item.workerTool,output:'delayed content'}}:item);
 const updated=workerMessages(history,retainWorkerOutput(items,later,history,true));
 assert.deepEqual(updated.map(row=>row.id),original.map(row=>row.id));
 assert.equal(updated[3].tool.workerTool.output,'delayed content');
 const legacy=workerTurns(workerMessages({messages:[{id:'legacy',role:'assistant',text:'An older reply'}]},[]))[0];
 assert.deepEqual(legacy.rows.map(row=>row.id),['legacy']);
 assert.equal(legacy.turnKey,'');
});

test('a native ordered read can recover missing rows before the first observed anchor',()=>{
 const tool={id:'tool',kind:'tool',text:'',turnKey:'turn',workerTool:{kind:'execute'}};
 const final={id:'answer',kind:'assistant',text:'final',turnKey:'turn'};
 assert.deepEqual(retainWorkerOutput([final],[tool,final],undefined,true).map(row=>row.id),['tool','answer']);
});

test('persisted turn order survives a last-turn observation, an older page and reopening',async()=>{
 const {workerTurns,workerTurnStart}=await import('../frontend/src/worker-messages.ts');
 const turn=(key,input)=>[
  {id:key+'-u',kind:'user',text:input},
  {id:key+'-tool',kind:'activity',text:'retained command output',workerTool:{kind:'execute',title:'Read fixture'}},
  {id:key+'-steer',kind:'user',text:'Same input'},
  {id:key+'-a',kind:'assistant',text:'Same reply',workerPhase:'final_answer'},
 ].map(item=>({...item,turnKey:key,historyId:'msg-'+item.id,status:'completed'}));
 const first=turn('first','Initial assignment'),second=turn('second','Same input'),last=turn('last','Same input');
 const conversation=rows=>({status:'completed',messages:[],history:{items:rows}});
 const observation=[{...last[3],workerPhase:undefined},{...last[1],text:'',workerTool:undefined}];
 const tail=workerMessages(conversation([...second,...last]),observation);
 const reopened=workerMessages(conversation([...first,...second,...last]),observation);
 assert.deepEqual(reopened.map(row=>row.id),[...first,...second,...last].map(row=>row.historyId));
 assert.deepEqual(reopened.slice(first.length),tail);
 const turns=workerTurns(reopened);
 assert.deepEqual(turns.map(t=>[t.turnKey,t.rows[0].text]),[['first','Initial assignment'],['second','Same input'],['last','Same input']]);
 assert.equal(turns[2].rows[1].tool.text,'retained command output');
 assert.equal(turns[2].rows.at(-1).phase,'final_answer');
 assert.equal(workerTurnStart(reopened,first.length+2),first.length,'pagination does not split a turn at a steering input');
 assert.equal(workerMessages(conversation([...first,...second,...last]),[]).length,12,'empty live cache after reopening preserves all persisted rows');
});

test('an active turn change refreshes persisted history without polling it for every live item',async()=>{
 let activeTurnKey='first',reads=0,revision=0;
 const f=reader({stableReads:true,readObservation:async()=>({...observation([]),activeTurnKey,revision:String(++revision)}),
  readHistory:async()=>{reads++;return transcript('completed rows')}});
 await f.poll.read();f.advance();await f.poll.read();const first=reads;
 f.advance();await f.poll.read();assert.equal(reads,first);
 activeTurnKey='second';f.advance();await f.poll.read();f.advance();await f.poll.read();
 assert.equal(reads,first+1);
});

test('opening a settled Worker does not repeat a history page that covers the current turn',async()=>{
 const input={id:'input',historyId:'input',kind:'user',turnKey:'turn-one',status:'completed',text:'Original input'};
 const answer={...input,id:'answer',historyId:'answer',kind:'assistant',text:'Original result'};
 const next={...input,id:'next',historyId:'next',turnKey:'turn-two',text:'New input'};
 const cases=[
  {current:[input,answer],firstPage:[input,answer],expectedReads:1},
  {current:[input,answer,next],firstPage:[input,answer],expectedReads:2},
  {current:[input,answer,next],firstPage:[next],before:'older-turn',expectedReads:1},
 ];
 for(const {current,firstPage,before,expectedReads} of cases){
  let reads=0;
  const f=reader({stableReads:true,readObservation:async()=>observation(current,'completed'),
   readHistory:async()=>({status:'completed',messages:[],history:{items:++reads===1?firstPage:current,paged:true,before}})});
  await f.poll.read();f.advance();await f.poll.read();
  assert.equal(reads,expectedReads,'only the matching newest turn can settle the initial read');
 }
});

test('Worker request records retain their exact anchor through growth, paging, and reopen',()=>{
 const old={id:'old-answer',historyId:'native-old',kind:'assistant',turnKey:'turn',text:'before'};
 const later={id:'later-answer',historyId:'native-later',kind:'assistant',turnKey:'turn',text:'after'};
 const notice={id:'original-notice',kind:'approvalNotice',interactionAfter:'native-old',turnKey:'turn',text:'approval',status:'pending'};
 const question={...notice,id:'question-notice',text:'question'};
 const closed={...notice,status:'resolved'};
 const display=rows=>rows.map(row=>row.id);
 assert.deepEqual(display(workerMessages(undefined,[old,later,notice,question])),['native-old','question-notice','native-later']);
 assert.deepEqual(display(workerMessages(undefined,[later,closed])),['native-later']);
 const history={messages:[],history:{items:[old,later]}};
 assert.deepEqual(display(workerMessages(history,[later,closed])),['native-old','native-later']);
 const more=Array.from({length:205},(_,i)=>({...later,id:'later-'+i,historyId:'native-later-'+i}));
 const retained=retainWorkerOutput([old,notice],[...more,closed]);
 assert.equal(retained.find(row=>row.id===notice.id)?.status,'resolved');
 assert.equal(retained.filter(row=>row.id===notice.id).length,1);
});

test('late tools keep native arrival order across turn boundaries and updates keep their original slot',async()=>{
 const {workerTurns,groupWorkerTimeline}=await import('../frontend/src/worker-messages.ts');
 const row=(id,turnKey,kind,more={})=>({id,historyId:id,kind,turnKey,text:id,status:'completed',...more});
 const tool=(id,key)=>row(id,key,'tool',{workerTool:{kind:'execute',title:id}});
 const input=row('u1','one','user'),firstTool=tool('tool-1','one'),steer=row('steer','one','user');
 const final=row('final','one','assistant',{workerPhase:'final_answer'}),cleanup=tool('post-final','one');
 const next=row('u2','two','user'),nextTool=tool('tool-2','two'),late=tool('old-late','one');
 const initial=[input,firstTool,steer,final,cleanup,next,nextTool];
 const read={status:'working',messages:[],history:{items:initial.slice(0,5)}};
 const updated={...firstTool,workerTool:{...firstTool.workerTool,output:'updated original'}};
 const incoming=[next,nextTool,late,updated];
 const retained=retainWorkerOutput(initial,incoming,read,true);
 const rows=workerMessages(read,retained);
 assert.deepEqual(rows.map(row=>row.id),[...initial,late].map(row=>row.id));
 assert.equal(rows[1].tool.workerTool.output,'updated original');
 const turns=workerTurns(rows);
 assert.deepEqual(turns.map(turn=>[turn.turnKey,turn.first]),[['one',true],['two',true],['one',false]]);
 assert.equal(new Set(turns.map(turn=>turn.key)).size,turns.length);
 assert.deepEqual(groupWorkerTimeline(rows).map(group=>group.map(row=>row.id)),
  [['u1'],['tool-1'],['steer'],['final'],['post-final'],['u2'],['tool-2'],['old-late']]);
 const reopened=workerMessages({...read,history:{items:initial.concat(late)}},[nextTool,updated]);
 assert.deepEqual(reopened.map(row=>row.id),rows.map(row=>row.id));
 const foreign={...updated,turnKey:'two',workerTool:{...updated.workerTool,output:'wrong turn'}};
 assert.equal(workerMessages(read,[foreign])[1].tool.workerTool.output,undefined);
});

test('an original tool settling after its turn renews terminal history once',async()=>{
 let revision=0,reads=0,items=[];
 const f=reader({stableReads:true,readObservation:async()=>({...observation(items,'completed'),revision:String(++revision)}),
  readHistory:async()=>{reads++;return transcript('final','completed')}});
 await f.poll.read();f.advance();await f.poll.read();const before=reads;
 items=[{id:'old-tool',turnKey:'settled-turn',kind:'activity',text:'final output',status:'failed'}];
 f.advance();await f.poll.read();f.advance();await f.poll.read();
 assert.equal(reads,before+1);
 items=[{...items[0],text:'more output for the same tool'}];
 f.advance();await f.poll.read();assert.equal(reads,before+1);
});

test('a cache advance reopens native history before it cuts a finished tool group',async()=>{
 const {groupWorkerTimeline}=await import('../frontend/src/worker-messages.ts');
 const row=(id,kind,other={})=>({id,historyId:id,turnKey:'large-turn',kind,status:'completed',text:id,...other});
 const tool=(prefix,i,bytes)=>row(prefix+'-'+i,'tool',{text:'',workerTool:{kind:'execute',title:prefix,output:'x'.repeat(bytes)}});
 const input=row('input','user'),firstBoundary=row('cloning','assistant'),secondBoundary=row('testing','assistant');
 const first=Array.from({length:110},(_,i)=>tool('clone',i,3450));
 const second=Array.from({length:34},(_,i)=>tool('test',i,10));
 const updated=second.map((_,i)=>tool('test',i,3550));
 updated[0]={...updated[0],status:'failed'};
 const start=[input,firstBoundary];
 const views=[start,[...start,...first.slice(0,70)],[...start,...first,secondBoundary,...second],
  [...start,...first,secondBoundary,...updated]];
 let frame=0,reads=0,historyUnavailable=false;
 const f=reader({stableReads:true,readObservation:async()=>({...observation(views[frame].slice(-100)),
  revision:String(frame),activeTurnKey:'large-turn',canContinue:frame===3}),
  readHistory:async()=>{
   reads++;
   if(historyUnavailable)throw Error('isolated history read unavailable');
   return {messages:[],status:'running',history:{items:frame<3?start:views[frame]}};
  }});
 const groups=()=>groupWorkerTimeline(workerMessages(f.histories.at(-1),f.observations.at(-1).items)).filter(group=>group[0].tool);
 for(frame=0;frame<3;frame++){await f.poll.read();f.advance();}
 const before=groups().map(group=>group.map(row=>row.id));
 assert.deepEqual(before.map(ids=>ids.length),[110,34]);
 historyUnavailable=true;
 await f.poll.read();
 assert.deepEqual(groups().map(group=>group.map(row=>row.id)),before,'failed history read must not truncate the visible group');
 assert.equal(f.observations.at(-1).canContinue,true,'the original controls still observe their current state');
 assert.equal(f.historyFailures.includes(true),false,'the first transient failure stays silent');
 const priorReads=reads;
 historyUnavailable=false;
 f.advance();await f.poll.read();
 assert.equal(reads,priorReads+1,'the same live revision can recover with an original history read');
 assert.deepEqual(groups().map(group=>group.map(row=>row.id)),[before[0],before[1].slice(0,1),before[1].slice(1)]);
 assert.equal(groups()[1][0].status,'failed');
 assert.equal(groups()[1][0].tool.workerTool.output.length,3550);
});

test('a window that starts on a tool reports loaded calls, and tool updates keep their original slot',async()=>{
 const {groupWorkerTimeline,workerItemIdentity}=await import('../frontend/src/worker-messages.ts');
 const tool=(id,status)=>({id,historyId:id,turnKey:'one',kind:'tool',status,text:'',workerTool:{kind:'execute',title:id}});
 const first=tool('first','completed'),second=tool('second','completed');
 const clipped=workerMessages(undefined,[second]);
 assert.equal(clipped[0].incomplete,true);
 const original=workerMessages({messages:[],history:{items:[{id:'input',historyId:'input',kind:'user',turnKey:'one',text:'Start'},first]}},[second],workerItemIdentity(second));
 assert.deepEqual(groupWorkerTimeline(original).map(group=>group.map(row=>row.id)),[['input'],['first'],['second']]);
 assert.equal(original[1].incomplete,true);
 assert.equal(original[2].incomplete,true);
 const late={...first,status:'in_progress'};
 assert.equal(retainWorkerOutput([first,second],[second,late],undefined,true)[0].status,'completed');
});

test('legacy pagination keeps 40- and 41-row turns intact before and after loading earlier history',async()=>{
 const {updateWorkerHistory,prependWorkerHistory,isEarlierWorkerHistoryAvailable}=await import('../frontend/src/worker-history-pages.ts');
 const {workerTurns}=await import('../frontend/src/worker-messages.ts');
 const {partitionWorkerTurn}=await import('../frontend/src/worker-turn-presentation.ts');
 const originalReply='**Complete**\n\n[output](https://example.invalid)';
 const row=(id,role,turn,text=id)=>({id,role,turn,text,artifacts:[]});
 const older=[row('old-input','user','old'),row('old-tail','assistant','old')];
 for(const format of ['messages','items','keyed'])for(const count of [40,41]){
  const label=`${format}, ${count} rows`;
  const latest=[row('input','user','latest'),
   ...Array.from({length:count-2},(_,i)=>row(`step-${i}`,i===0&&format==='keyed'?'user':'assistant','latest')),
   row('reply','assistant','latest',originalReply)];
  const records=[...older,...latest];
  const messages=records.map(({turn,...message})=>message);
  const items=records.map(({role,turn,...message})=>({...message,kind:role,historyId:message.id,status:'completed',
   ...(format==='keyed'?{turnKey:turn}:{})}));
  const history=format==='messages'?{status:'completed',messages}:{status:'completed',messages,history:{items}};
  const first=updateWorkerHistory(undefined,history);
  assert.equal(first.earlier.length,0,label);
  assert.equal(isEarlierWorkerHistoryAvailable(first),true,label);
  assert.deepEqual(workerMessages(first.latest).map(message=>message.id),latest.map(message=>message.id),label);
  const loaded=prependWorkerHistory(first,first.remaining[0]);
  assert.equal(isEarlierWorkerHistoryAvailable(loaded),false,label);
  assert.equal(loaded.latest,first.latest,label);
  const [earlierTurn]=workerTurns(workerMessages(loaded.earlier[0]));
  assert.deepEqual(earlierTurn.rows.map(message=>message.id),older.map(message=>message.id),label);
  assert.equal(partitionWorkerTurn(earlierTurn,{historic:true}).finalReply,undefined,label);
  const turns=workerTurns(workerMessages(loaded.latest));
  assert.equal(turns.length,1,label);
  assert.equal(partitionWorkerTurn(turns[0],{taskStatus:'completed',isLatestTurn:true}).finalReply?.text,originalReply,label);
  const interrupted=partitionWorkerTurn(turns[0],{taskStatus:'interrupted',isLatestTurn:true});
  assert.equal(interrupted.terminalState,'cancelled',label);
  assert.equal(interrupted.finalReply,undefined,label);
 }
});

test('native history keeps the earlier cursor through a moving head and a temporarily smaller page',async()=>{
 const {updateWorkerHistory,prependWorkerHistory}=await import('../frontend/src/worker-history-pages.ts');
 const page=(ids,before)=>({status:'running',messages:[],history:{paged:true,before,items:ids.map(id=>({
  id,historyId:id,turnKey:id,kind:'user',text:id,status:'completed'
 }))}});
 const ids=state=>[...state.earlier,state.latest].flatMap(entry=>entry.history.items.map(row=>row.id));
 let state=updateWorkerHistory(undefined,page(['b','c','d'],'to-a'));
 state=prependWorkerHistory(state,page(['a'],''));
 state=updateWorkerHistory(state,page(['d','e'],'latest-tail'));
 assert.deepEqual(ids(state),['a','b','c','d','e']);
 assert.equal(state.before,'');
 state=updateWorkerHistory(state,page(['c','d','e'],'to-b'));
 assert.deepEqual(ids(state),['a','b','c','d','e']);
});

test('a suspended Worker history read bridges a gap in native order',async()=>{
 const {connectWorkerHistory,updateWorkerHistory}=await import('../frontend/src/worker-history-pages.ts');
 const page=(ids,before)=>({status:'running',messages:[],history:{paged:true,before,items:ids.map(id=>({
  id,turnKey:id,kind:'user',text:id,status:'completed'
 }))}});
 const previous=updateWorkerHistory(undefined,page(['a','b'],''));
 const next=page(['e','f'],'before-e');
 const bridge=await connectWorkerHistory(previous.latest,next,async before=>{
  assert.equal(before,'before-e');
  return page(['b','c','d'],'earlier');
 });
 const result=updateWorkerHistory(previous,next,bridge);
 assert.deepEqual([...result.earlier,result.latest].flatMap(entry=>entry.history.items.map(row=>row.id)),['a','b','c','d','e','f']);
});

const continuationInput={id:'original-input',historyId:'original-input',turnKey:'continuation',kind:'user',status:'pending',text:'Same request text'};
const continuationTool={id:'tool-run',historyId:'tool-run',turnKey:'continuation',kind:'activity',status:'completed',workerTool:{kind:'read'}};
const continuationPage=(items,before='')=>({status:'completed',messages:[],history:{paged:true,before,items}});

test('delivery updates keep the original order and retire unconfirmed cached output',()=>{
 const history=continuationPage([continuationInput,continuationTool]);
 const accepted={...continuationInput,status:'completed'};
 const sameText={...accepted,id:'new-input',historyId:'new-input',turnKey:'new-continuation'};
 assert.deepEqual(workerMessages(history,[accepted,continuationTool,sameText]).map(row=>[row.id,row.status]),
  [['original-input','completed'],['tool-run','completed'],['new-input','completed']]);
 for(const status of ['unknown','rejected']){
  const settled={...continuationInput,status};
  assert.deepEqual(workerMessages(history,[settled]).map(row=>[row.id,row.status]),[['original-input',status]]);
  assert.deepEqual(workerMessages(continuationPage([settled]),[continuationInput,continuationTool]).map(row=>[row.id,row.status]),[['original-input',status]]);
 }
});

test('a settled continuation refreshes a completed cached head even if no running read was seen',async()=>{
 const old={...continuationInput,id:'old-input',historyId:'old-input',turnKey:'old',status:'completed'};
 const settled={...continuationInput,status:'completed'};
 let head=continuationPage([old]),current={...observation([old],'completed'),revision:'before'};
 const f=reader({stableReads:true,readObservation:async()=>current,readHistory:async()=>head});
 await f.poll.read();
 f.advance();
 head=continuationPage([old,settled,continuationTool]);
 current={...observation(head.history.items,'completed'),revision:'settled'};
 await f.poll.read();
 assert.equal(f.histories.at(-1),head);
 assert.deepEqual(workerMessages(f.histories.at(-1),f.observations.at(-1).items).map(row=>row.id),['old-input','original-input','tool-run']);
});

test('a paged cache replaces the pending turn through its original input ID',async()=>{
 const {connectWorkerHistory,updateWorkerHistory}=await import('../frontend/src/worker-history-pages.ts');
 const old={...continuationInput,id:'old-input',historyId:'old-input',turnKey:'old',status:'completed'};
 const latest={...old,id:'latest',historyId:'latest',turnKey:'latest'};
 const previous=updateWorkerHistory(undefined,continuationPage([old,continuationInput,continuationTool]));
 const next=continuationPage([latest],'before-latest');
 for(const status of ['completed','rejected','unknown']){
  const settled={...continuationInput,status};
  const bridge=await connectWorkerHistory(previous.latest,next,async()=>continuationPage(
   status==='completed'?[settled,continuationTool]:[settled]));
  const state=updateWorkerHistory(previous,next,bridge);
  assert.deepEqual([...state.earlier,state.latest].flatMap(page=>page.history.items.map(row=>[row.id,row.status])),
   [['old-input','completed'],['original-input',status],...(status==='completed'?[['tool-run','completed']]:[]),['latest','completed']]);
 }
});

test('a bridged page can begin inside a turn without erasing its earlier pages',async()=>{
 const {connectWorkerHistory,prependWorkerHistory,updateWorkerHistory,workerDisplayPages}=await import('../frontend/src/worker-history-pages.ts');
 const input={...continuationInput,status:'completed'};
 const tool=id=>({...continuationTool,id,historyId:id});
 const first=tool('first-tool'),second=tool('second-tool'),overlap=tool('bridge-tool');
 const stale=tool('withdrawn-tool'),fresh=tool('added-tool');
 const other=id=>({...input,id,historyId:id,turnKey:id});
 let cached=updateWorkerHistory(undefined,continuationPage([overlap,stale],'before-bridge-tool'));
 cached=prependWorkerHistory(cached,continuationPage([second],'before-second-tool'));
 cached=prependWorkerHistory(cached,continuationPage([input,first],'before-original-input'));

 const next=continuationPage([other('latest')],'before-latest');
 const native={
  'before-latest':continuationPage([other('middle')],'before-middle'),
  'before-middle':continuationPage([overlap,fresh],'before-bridge-tool')
 };
 const bridge=await connectWorkerHistory(cached.latest,next,async cursor=>native[cursor]);
 let state=updateWorkerHistory(cached,next,bridge);
 const ids=()=>[...state.earlier,state.latest].flatMap(page=>workerMessages(page).map(row=>row.id));
 const expected=['original-input','first-tool','second-tool','bridge-tool','added-tool','middle','latest'];
 assert.deepEqual(ids(),expected);
 const display=workerDisplayPages(state.earlier,state.latest);
 assert.deepEqual(display.earlier.map(page=>workerMessages(page).map(row=>row.id)),[expected.slice(0,5),['middle']]);
 assert.equal(display.latest,next);
 assert.equal(state.before,'before-original-input');
 state=updateWorkerHistory(state,next);
 assert.deepEqual(ids(),expected);
});

test('empty native presentation pages advance to the next original cursor',async()=>{
 const {readWorkerHistoryPage}=await import('../frontend/src/worker-history-pages.ts');
 const empty=before=>({status:'completed',messages:[],history:{paged:true,before,items:[]}});
 const head={...empty(''),history:{paged:true,items:[{id:'old',kind:'user',status:'completed',text:'full'}]}};
 const reads=[];
 const page=await readWorkerHistoryPage('earlier',async cursor=>{
  reads.push(cursor);
  return cursor==='earlier'?empty('still-earlier'):head;
 });
 assert.deepEqual(reads,['earlier','still-earlier']);
 assert.equal(page,head);
 await assert.rejects(readWorkerHistoryPage('same',async()=>empty('same')),/worker_history_boundary_changed/);
});

test('native Worker tool labels require both Caelis runtime and known projected semantics',async()=>{
 const {workerToolActionKind}=await import('../frontend/src/worker-turn-presentation.ts');
 const row=action=>({tool:{activity:{kind:'tool',target:'js_exec'},workerTool:{title:'Task wait',caelis:action?{action}:undefined}}});
 for(const runtime of ['codex','acp','antigravity','',undefined]){
  for(const action of ['script','wait','read','write','cancel'])assert.equal(workerToolActionKind(row(action),runtime),'other');
 }
 for(const action of ['wait','read','write','cancel'])assert.equal(workerToolActionKind(row(action),'caelis'),'task');
 assert.equal(workerToolActionKind(row('script'),'caelis'),'script');
 const spawn={tool:{activity:{kind:'delegate'},workerTool:{kind:'execute',title:'Spawn'}}};
 assert.equal(workerToolActionKind(spawn,'caelis'),'delegate');
 assert.equal(workerToolActionKind(spawn,'antigravity'),'execute');
 for(const action of ['unknown',undefined,'toString'])assert.equal(workerToolActionKind(row(action),'caelis'),'other');
});

test('command summaries unwrap a single shell word and skip only inert leading assignments',async()=>{
 const {commandSummary}=await import('../frontend/src/worker-command.ts');
 const prefix='export GOWORK=off; C=/demo/project; D="/demo/run 1"; E="$D/evidence"; ';
 const wrapped=body=>"/bin/zsh -lc '"+body.replaceAll("'","'\\''")+"'";
 for(const text of [
  "rg -n 'a|b' src | head -20", "sed -n '1,40p' src/index.ts", 'cd "$C" && npm run check',
  'echo "a b" | grep -F "it\'s fine"', 'VAR=dev ./test', 'X=$(touch example); cat result',
  'echo ok; D=/later; echo "$D"', 'A=1 && echo ready', 'export -p; echo ok',
 ]){
  assert.equal(commandSummary(wrapped(prefix+text)),text);
  assert.equal(commandSummary(text),text);
 }
 assert.equal(commandSummary('/usr/bin/bash -c "echo \\"hello\\" | wc -l"'),'echo "hello" | wc -l');
 assert.equal(commandSummary(wrapped("python3 - <<'PY'\nprint(42)\nPY")),"python3 - <<'PY' ↵ print(42) ↵ PY");
 assert.equal(commandSummary("sh -c 'echo '\"'\"'test'"),"echo 'test");
 for(const raw of [
  'C=/tmp; D=here', 'zsh -lc "echo $(whoami)"', "bash -c 'cat a' extra", "bash -c 'unclosed", "sh -c 'a' | b",
  "zsh -lc 'echo test' && cat other", 'C=/tmp; D=here;', "fish -c 'echo ok'", "sh -c '$1' arg",
 ])assert.equal(commandSummary(raw),raw);
});

test('command presentation retains real status and does not infer success from absent evidence',async()=>{
 const {commandState}=await import('../frontend/src/worker-command.ts');
 assert.equal(commandState('inProgress').label,'chat.workbenchCommandRunning');
 assert.equal(commandState('pending').result,'chat.workbenchCommandPending');
 assert.equal(commandState('completed',0).result,'chat.workbenchCommandSuccess');
 assert.equal(commandState('failed',0).failed,true);
 assert.equal(commandState('completed',1).failed,true);
 assert.equal(commandState('interrupted',130).result,'chat.statusInterrupted');
 assert.equal(commandState('declined').result,'chat.workbenchCommandDeclined');
 assert.equal(commandState(undefined).result,'chat.statusUnknown');
 for(const status of ['declined','pending','rejected',undefined])assert.equal(commandState(status).label,undefined);
 for(const status of ['completed','failed','interrupted'])assert.equal(commandState(status,1).label,'chat.workbenchCommandRan');
});

test('Worker tool action summaries deduplicate action kinds and omit tool names, commands, paths and counts',async()=>{
 const {translator}=await import('../frontend/src/i18n/core.ts');
 const {groupWorkerTimeline,workerMessages}=await import('../frontend/src/worker-messages.ts');
 const {workerToolGroupSummary,workerToolGroupActionKinds}=await import('../frontend/src/worker-turn-presentation.ts');
 const zh=translator('zh-CN').t,en=translator('en').t;
 const tool=(id,workerTool,activity)=>({
  id,role:'tool',turnKey:'turn-1',text:'',status:'completed',artifacts:[],
  tool:{id,kind:'tool',turnKey:'turn-1',text:'',status:'completed',details:'',requestId:'',artifacts:[],activity:activity??null,workerTool},
 });
 const reads=[
  tool('r1',{kind:'read',title:'go.mod'},{kind:'read',target:'go.mod'}),
  tool('r2',{kind:'read',title:'README.md'},{kind:'read',target:'README.md'}),
  tool('r3',{kind:'Read',title:'Read src/main.go'},{kind:'read',target:'main.go'}),
 ];
 assert.deepEqual(workerToolGroupActionKinds(reads),['read']);
 assert.equal(workerToolGroupSummary(reads,zh),'已读取文件');
 assert.equal(workerToolGroupSummary(reads,en),'Read files');
 assert.ok(!/go\.mod|README|sed|3/.test(workerToolGroupSummary(reads,zh)));

 const edits=[
  tool('e1',{kind:'edit',title:'frontend/src/WorkerChat.tsx'}),
  tool('e2',{kind:'delete',title:'old.ts'}),
  tool('e3',{kind:'move',title:'a.ts -> b.ts'}),
 ];
 assert.equal(workerToolGroupSummary(edits,zh),'已编辑文件');
 assert.equal(workerToolGroupSummary(edits,en),'Edited files');

 const readAndRun=[
  tool('rr1',{kind:'read',title:'package.json'}),
  tool('rr2',{kind:'execute',title:'go test ./internal/...'}),
  tool('rr3',{kind:'read',title:'Makefile'}),
  tool('rr4',{kind:'terminal',title:'npm run build'}),
 ];
 assert.deepEqual(workerToolGroupActionKinds(readAndRun),['read','execute']);
 assert.equal(workerToolGroupSummary(readAndRun,zh),'已读取文件并运行了命令');
 assert.equal(workerToolGroupSummary(readAndRun,en),'Read files and ran commands');
 assert.ok(!/go test|npm|package\.json|4/.test(workerToolGroupSummary(readAndRun,zh)));

 const multi=[
  tool('m1',{kind:'read',title:'a.go'}),
  tool('m2',{kind:'edit',title:'a.go'}),
  tool('m3',{kind:'execute',title:'go test ./...'}),
 ];
 assert.equal(workerToolGroupSummary(multi,zh),'已读取文件、编辑文件并运行了命令');
 assert.equal(workerToolGroupSummary(multi,en),'Read files, edited files, and ran commands');

 const unknown=[
  tool('u1',{kind:'other',title:'mcp__custom_lookup'},{kind:'tool',target:'mcp__custom_lookup'}),
  tool('u2',{title:'mystery_tool'}),
 ];
 assert.equal(workerToolGroupSummary(unknown,zh),'已调用工具');
 assert.equal(workerToolGroupSummary(unknown,en),'Used tools');
 assert.ok(!/mcp__custom_lookup|mystery_tool|2/.test(workerToolGroupSummary(unknown,zh)));

 const webRefined=[tool('w1',{kind:'other',title:'WebSearch'},{kind:'web',target:''})];
 assert.equal(workerToolGroupSummary(webRefined,zh),'已搜索网络');

 const search=tool('search',{kind:'search',title:'Grep report.csv'},{kind:'search'});
 const complex=tool('exec',{kind:'execute',command:'cat x | rg key && ./verify'},{kind:'execute'});
 const mixed=[...reads,search,complex,search];
 assert.equal(workerToolGroupSummary(mixed,zh),'已读取文件、搜索内容并运行了命令');
 assert.equal(workerToolGroupSummary(mixed,en),'Read files, searched content, and ran commands');
 assert.equal(workerToolGroupSummary([complex,complex],zh),'已运行命令');
 assert.equal(workerToolGroupSummary([complex,complex],en),'Ran commands');
 assert.equal(workerToolGroupSummary([search,search],zh),'已搜索内容');
 assert.equal(workerToolGroupSummary([search,search],en),'Searched content');
 assert.deepEqual(workerToolGroupActionKinds([search,tool('grep',{kind:'Grep'}),tool('named',{kind:'Search'})]),['search']);
 const searching={...search,status:'in_progress'};
 assert.equal(workerToolGroupSummary([...reads,search,searching],zh),'已读取文件 · 正在搜索内容');
 assert.equal(workerToolGroupSummary([searching,...reads,search],en),'Read files · Searching content');
 assert.equal(workerToolGroupSummary([search,searching],en),'Searching content');
 assert.equal(workerToolGroupSummary([{...reads[0],status:'pending'}],zh),'读取文件');
 assert.equal(workerToolGroupSummary([{...edits[0],status:'failed'}],en),'File edit');
 assert.equal(workerToolGroupSummary([tool('web',{kind:'search'},{kind:'web'})],zh),'已搜索网络');
 assert.equal(workerToolGroupSummary([tool('write',{kind:'write'}),...edits],zh),'已编辑文件');

 // A terminal joins adjacent reads but stops before prose.
 const rawItems=[
  {id:'t1',historyId:'t1',turnKey:'turn-1',kind:'tool',text:'',status:'completed',workerTool:{kind:'read',title:'a.go'}},
  {id:'t2',historyId:'t2',turnKey:'turn-1',kind:'tool',text:'',status:'completed',workerTool:{kind:'terminal',title:'go test'}},
  {id:'p1',historyId:'p1',turnKey:'turn-1',kind:'assistant',workerPhase:'commentary',text:'正在修复测试。',status:'completed'},
  {id:'t3',historyId:'t3',turnKey:'turn-1',kind:'tool',text:'',status:'completed',workerTool:{kind:'edit',title:'a.go'}},
 ];
 const groups=groupWorkerTimeline(workerMessages({status:'running',messages:[],history:{items:rawItems}},[]));
 assert.deepEqual(groups.map(group=>group.map(row=>row.id)),[['t1','t2'],['p1'],['t3']]);
 assert.equal(workerToolGroupSummary(groups[0],zh),'已读取文件并运行了命令');
 assert.equal(workerToolGroupSummary(groups[2],zh),'已编辑文件');
});

test('execution keeps its invocation type across activity hints, updates and replay',async()=>{
 const {workerToolActionKind,workerToolGroupSummary}=await import('../frontend/src/worker-turn-presentation.ts');
 const {translator}=await import('../frontend/src/i18n/core.ts');
 const zh=translator('zh-CN').t,en=translator('en').t;
 const items=[
  ['cat metrics.json','read','metrics.json'],['rg month report.csv','search','report.csv'],
  ['ls data','list','data'],['cat a b','read',''],['cat x | rg key && ./verify','execute',''],
 ].map(([command,kind,target],i)=>({id:'cmd'+i,historyId:'cmd'+i,turnKey:'turn',kind:'activity',
  text:'output',status:'completed',activity:{kind,target},workerTool:{kind:'execute',title:command,command,exitCode:0}}));
 const history={status:'completed',messages:[],history:{items}};
 for(const rows of [workerMessages(undefined,items),workerMessages(history),workerMessages(history,items.map(item=>({...item,status:'inProgress'})))]){
  assert.deepEqual(rows.map(row=>workerToolActionKind(row,'codex')),items.map(()=>'execute'));
  assert.equal(workerToolGroupSummary(rows,zh,'codex'),'已运行命令');
  assert.equal(workerToolGroupSummary(rows,en,'codex'),'Ran commands');
 }
 const row=workerTool=>({tool:{workerTool,activity:{kind:'read',target:'metrics.json'}},status:'inProgress'});
 for(const runtime of ['codex','caelis','antigravity']){
  for(const kind of ['execute','terminal','command','shell']){
   const running=row({kind,title:'Read metrics.json'});
   assert.equal(workerToolActionKind(running,runtime),'execute');
   assert.equal(workerToolGroupSummary([running],zh,runtime),'正在运行命令');
  }
 }
 assert.equal(workerToolActionKind(row({command:'cat metrics.json'})),'execute');
 assert.equal(workerToolActionKind({tool:{workerTool:{title:'Grep report.csv'}}}),'other');
 assert.equal(workerToolGroupSummary([{...row({kind:'Edit',exitCode:1}),status:'completed'}],zh),'已编辑文件');
});

test('Worker turns partition running process and settled replies and preserve failed or cancelled reasons',async()=>{
 const {translator}=await import('../frontend/src/i18n/core.ts');
 const {workerMessages,workerTurns}=await import('../frontend/src/worker-messages.ts');
 const {partitionWorkerTurn,workerFailureReason,workerTurnProcessLabel}=await import('../frontend/src/worker-turn-presentation.ts');
 const zh=translator('zh-CN').t,en=translator('en').t;
 const row=(id,turnKey,kind,text,extra={})=>({id,historyId:id,turnKey,kind,text,status:'completed',artifacts:[],...extra});
 const attachment={id:'task-file:t:report',name:'report.md'};
 const image={id:'task-file:t:shot',name:'result.png'};
 const link={destination:'https://example.com/report',file:attachment};

 const completedItems=[
  row('u1','t1','user','检查构建并附上报告'),
  row('c1','t1','assistant','先读取配置并执行构建。',{workerPhase:'commentary'}),
  row('tool1','t1','tool','',{workerTool:{kind:'read',title:'go.mod'}}),
  row('steer1','t1','user','顺便导出结果截图'),
  row('tool2','t1','tool','',{workerTool:{kind:'execute',title:'make build'}}),
  row('f1','t1','assistant','构建完成，见附件与链接。',{workerPhase:'final_answer',artifacts:[attachment,image],links:[link]}),
  row('cleanup1','t1','tool','',{workerTool:{kind:'execute',title:'cleanup'},status:'failed'}),
 ];
 const [completedTurn]=workerTurns(workerMessages({status:'completed',messages:[],history:{items:completedItems}},[]));

 const runningPart=partitionWorkerTurn(completedTurn,{activeTurn:'t1',taskStatus:'running',isLatestTurn:true});
 assert.equal(runningPart.running,true);
 assert.equal(runningPart.input?.id,'u1');
 assert.equal(runningPart.finalReply,undefined);
 assert.deepEqual(runningPart.process.map(r=>r.id),['c1','tool1','steer1','tool2','f1','cleanup1']);

 const donePart=partitionWorkerTurn(completedTurn,{activeTurn:undefined,taskStatus:'completed',isLatestTurn:true});
 assert.equal(donePart.running,false);
 assert.equal(donePart.terminalState,'completed');
 assert.equal(donePart.input?.id,'u1');
 assert.equal(donePart.finalReply?.id,'f1');
 assert.deepEqual(donePart.finalReply?.artifacts,[attachment,image]);
 assert.deepEqual(donePart.finalReply?.links,[link]);
 assert.deepEqual(donePart.process.map(r=>r.id),['c1','tool1','steer1','tool2','cleanup1'],'final reply is shown once outside and not duplicated inside process');

 assert.equal(workerTurnProcessLabel('completed',63212,zh),'用时 1m 3s');
 assert.equal(workerTurnProcessLabel('completed',7100,zh),'用时 7s');
 assert.equal(workerTurnProcessLabel('completed',undefined,zh),'已完成');
 assert.equal(workerTurnProcessLabel('completed',63212,en),'Elapsed 1m 3s');
 assert.equal(workerTurnProcessLabel('completed',7100,en),'Elapsed 7s');

 // Legacy turn without workerPhase still identifies the trailing assistant message as finalReply.
 const legacyItems=[
  row('lu','t-legacy','user','Run check'),
  row('lp','t-legacy','assistant','Inspecting files...'),
  row('lt','t-legacy','tool','',{workerTool:{kind:'read',title:'README.md'}}),
  row('lf','t-legacy','assistant','All checks passed.'),
 ];
 const [legacyTurn]=workerTurns(workerMessages({status:'completed',messages:[],history:{items:legacyItems}},[]));
 const legacyPart=partitionWorkerTurn(legacyTurn,{taskStatus:'completed',isLatestTurn:true});
 assert.equal(legacyPart.finalReply?.id,'lf');
 assert.deepEqual(legacyPart.process.map(r=>r.id),['lp','lt']);

 // Failed and cancelled turns without finalReply preserve terminal status and available reason.
 const failedItems=[
  row('fu','t-fail','user','部署到测试环境'),
  row('fc','t-fail','assistant','正在连接远端服务…',{workerPhase:'commentary'}),
  row('ft','t-fail','tool','',{workerTool:{kind:'execute',title:'deploy'},status:'failed'}),
 ];
 const [failedTurn]=workerTurns(workerMessages({status:'failed',messages:[],history:{items:failedItems}},[]));
 const failedPart=partitionWorkerTurn(failedTurn,{taskStatus:'failed',isLatestTurn:true});
 assert.equal(failedPart.running,false);
 assert.equal(failedPart.terminalState,'failed');
 assert.equal(failedPart.finalReply,undefined);
 assert.deepEqual(failedPart.process.map(r=>r.id),['fc','ft']);
 assert.equal(workerTurnProcessLabel('failed',12400,zh),'未完成，用时 12s');
 assert.equal(workerFailureReason({source:'codex',execution:'x',code:'rateLimitExceeded',reason:'The native model request reached a rate limit.',retryable:true,willRetry:false,retryExhausted:true},zh),'模型请求触发频率限制。');
 assert.equal(workerFailureReason({source:'codex',execution:'x',code:'rateLimitExceeded',reason:'The native model request reached a rate limit.',retryable:true,willRetry:false,retryExhausted:true},en),'The model request reached a rate limit.');
 assert.equal(workerFailureReason({source:'caelis',execution:'x',code:'unknown',reason:'The native turn failed; no reliable error category is available.',retryable:null,willRetry:null,retryExhausted:null},zh),undefined);
 assert.equal(workerFailureReason({source:'acp',execution:'x',code:'custom_quota',reason:'自定义额度不足',retryable:null,willRetry:null,retryExhausted:null},zh),'自定义额度不足');

 const cancelledPart=partitionWorkerTurn(failedTurn,{taskStatus:'cancelled',isLatestTurn:true});
 assert.equal(cancelledPart.terminalState,'cancelled');
 assert.equal(cancelledPart.finalReply,undefined);
 assert.equal(workerTurnProcessLabel('cancelled',5200,zh),'已停止，用时 5s');
});

test('an exact ACP input can move from the sending row into its observed foreground position',()=>{
 const first={id:'first',historyId:'first',kind:'user',status:'completed',turnKey:'foreground',text:'Initial instruction'};
 const reply={id:'reply',historyId:'reply',kind:'assistant',status:'inProgress',turnKey:'foreground',text:'Existing response'};
 const held={id:'followup',historyId:'followup',requestId:'followup',kind:'user',status:'pending',turnKey:'waiting-input',text:'Follow up'};
 const history={status:'running',messages:[],history:{items:[first,held,reply]}};
 const reconciled={...held,status:'completed',turnKey:'foreground'};
 assert.deepEqual(retainWorkerOutput([first,held,reply],[first,reply,reconciled],undefined,true),[first,reply,reconciled]);
 assert.deepEqual(workerMessages(history,[first,reply,reconciled]).map(row=>[row.id,row.status]),[
  ['first','completed'],['reply','inProgress'],['followup','completed']
 ]);
});

test('Worker copy eligibility follows the active turn and a settled final reply',async()=>{
 const {workerTurns,workerTurnStart}=await import('../frontend/src/worker-messages.ts');
 const {partitionWorkerTurn}=await import('../frontend/src/worker-turn-presentation.ts');
 const item=(id,kind,extra={})=>({id,historyId:id,kind,text:id,status:'completed',artifacts:[],...extra});
 const legacy=workerMessages({status:'running',messages:[],history:{items:[
  item('legacy-input','user'),item('legacy-progress','assistant'),item('legacy-tail','assistant'),
 ]}});
 const legacyTurns=workerTurns(legacy);
 assert.equal(legacyTurns.length,1);
 assert.equal(workerTurnStart(legacy,2),0);
 assert.deepEqual(partitionWorkerTurn(legacyTurns[0],{activeTurn:'native-active',taskStatus:'running',isLatestTurn:true}),{
  input:legacy[0],process:legacy.slice(1),running:true,
 });
 assert.equal(partitionWorkerTurn(legacyTurns[0],{taskStatus:'completed',isLatestTurn:true}).finalReply?.id,'legacy-tail');
 const noTurnStatus=partitionWorkerTurn(legacyTurns[0],{taskStatus:'running',historic:true});
 assert.equal(noTurnStatus.finalReply,undefined);
 assert.equal(noTurnStatus.terminalState,undefined);
 assert.equal(partitionWorkerTurn(legacyTurns[0],{historic:true,turnStatus:'completed'}).finalReply?.id,'legacy-tail');
 const stoppedHistory=partitionWorkerTurn(legacyTurns[0],{historic:true,turnStatus:'interrupted'});
 assert.equal(stoppedHistory.finalReply,undefined);
 assert.equal(stoppedHistory.terminalState,'cancelled');

 const [native]=workerTurns(workerMessages({status:'running',messages:[],history:{items:[
  item('input','user',{turnKey:'native-active'}),
  item('progress','assistant',{turnKey:'native-active',workerPhase:'progress'}),
  item('provisional-final','assistant',{turnKey:'native-active',workerPhase:'final_answer',status:'inProgress'}),
 ]}}));
 assert.equal(partitionWorkerTurn(native,{activeTurn:'native-active',taskStatus:'running',isLatestTurn:true}).finalReply,undefined);
 const interrupted=partitionWorkerTurn(native,{activeTurn:'native-active',taskStatus:'interrupted',isLatestTurn:true});
 assert.equal(interrupted.running,false);
 assert.equal(interrupted.terminalState,'cancelled');
 assert.equal(interrupted.finalReply,undefined);
 assert.equal(partitionWorkerTurn({...native,rows:native.rows.slice(0,-1)},{taskStatus:'completed',isLatestTurn:true}).finalReply,undefined);
 assert.equal(partitionWorkerTurn(native,{taskStatus:'completed',isLatestTurn:true}).finalReply,undefined);
 const untypedTail={...native,rows:native.rows.map(r=>r.id==='provisional-final'?{...r,phase:undefined,status:'completed'}:r)};
 assert.equal(partitionWorkerTurn(untypedTail,{taskStatus:'completed',isLatestTurn:true}).finalReply?.id,'provisional-final',
  'a confirmed completed turn can end in a phase-less final after explicit commentary');
 assert.equal(partitionWorkerTurn(untypedTail,{taskStatus:'running',activeTurn:'later'}).finalReply,undefined);
 const settled={...native,rows:native.rows.map(r=>r.id==='provisional-final'?{...r,status:'completed'}:r)};
 assert.equal(partitionWorkerTurn(settled,{taskStatus:'completed',isLatestTurn:true}).finalReply?.id,'provisional-final');
});

test('WorkerChat hides opening plans only with a settled answer, keeping inputs and Steer',async t=>{
 const {createServer}=await import('vite');
 const {default:React}=await import('react');
 const {renderToStaticMarkup}=await import('react-dom/server');
 const server=await createServer({server:{middlewareMode:true,ws:false,watch:null},appType:'custom'});
 t.after(()=>server.close());
 const {WorkerChat}=await server.ssrLoadModule('/src/WorkerChat.tsx');
 const row=(turnKey,id,kind,workerPhase)=>({turnKey,id,historyId:id,kind,text:id,status:'completed',workerPhase});
 const items=[
  row('done','old-input','user'),row('done','old-progress','assistant','commentary'),row('done','old-final','assistant','final_answer'),
  row('partial','partial-input','user'),row('partial','only-output','assistant','commentary'),
  row('live','input','user'),row('live','before-steer','assistant','commentary'),
  row('live','steer','user'),row('live','after-steer','assistant','commentary'),
  row('live','intermediate','assistant','commentary'),row('live','second-steer','user'),
  row('live','reply','assistant','final_answer'),
  row('later','later-input','user'),
 ];
 const render=completed=>{
  const turnStatuses={done:'completed',partial:'completed',...(completed?{live:'completed'}:{})};
  const conversation={messages:[],history:{items,turnStatuses}};
  const observation={task:{id:'fixture',status:'running'},activeTurnKey:completed?'later':'live',items:[]};
  const html=renderToStaticMarkup(React.createElement(WorkerChat,{id:'fixture',output:{conversation,observation}}));
  return Array.from(html.matchAll(/data-worker-message="([^"]+)"/g),match=>match[1]);
 };
 const history=['old-input','old-final','partial-input','only-output'];
 assert.deepEqual(render(false),[...history,'input','before-steer','steer','after-steer','intermediate','second-steer','reply','later-input']);
 assert.deepEqual(render(true),[...history,'input','steer','second-steer','reply','later-input']);
});

test('an interrupted ACP continuation keeps delivery separate on return and reopen',async()=>{
 const {workerTurns}=await import('../frontend/src/worker-messages.ts');
 const {partitionWorkerTurn}=await import('../frontend/src/worker-turn-presentation.ts');
 const old={id:'reply',historyId:'reply',turnKey:'first',kind:'assistant',text:'First result',status:'completed'};
 const input={...continuationInput,requestId:continuationInput.id,status:'unknown'};
 const history=continuationPage([old,input]);
 history.history.turnStatuses={first:'completed',continuation:'interrupted'};
 for(const items of [[],[{...input,status:'pending'},continuationTool]]){
  const turns=workerTurns(workerMessages(history,items));
  const part=turn=>partitionWorkerTurn(turn,{historic:true,turnStatus:history.history.turnStatuses[turn.turnKey]});
  assert.equal(part(turns[0]).finalReply?.text,old.text);
  assert.equal(part(turns[1]).input.status,'unknown');
  assert.equal(part(turns[1]).terminalState,'cancelled');
  assert.equal(partitionWorkerTurn(turns[1],{isLatestTurn:true,taskStatus:'interrupted'}).terminalState,undefined);
 }
});

test('a refused or uncertain steer preserves the original Worker output',()=>{
 for(const status of ['rejected','unknown']){
  const input={...continuationInput,requestId:continuationInput.id,status:'pending'};
  const steer={...input,id:'steer',historyId:'steer',requestId:'steer',status};
  const rows=workerMessages(undefined,[input,continuationTool,steer]);
  assert.deepEqual(rows.map(r=>r.role),['user','tool','user']);
  assert.equal(rows[0].status,'pending');
  assert.equal(rows[2].status,status);
 }
});

test('stale unknown input cannot replace an exact accepted receipt',()=>{
 const input={...continuationInput,requestId:continuationInput.id,status:'completed'};
 const unknown={...input,status:'unknown'};
 assert.equal(workerMessages(continuationPage([input]),[unknown])[0].status,'completed');
 assert.equal(retainWorkerOutput([input],[unknown],undefined,true)[0].status,'completed');
 assert.equal(workerMessages(continuationPage([unknown]),[{...input,id:'other',requestId:'other',historyId:'other'}])[0].status,'unknown');
});

test('live input follows a new steer target even with an unchanged timeline and stop target',async()=>{
 let token='first';
 const f=reader({stableReads:true,readObservation:async()=>({...observation([]),activeTurnKey:'turn',stopToken:'stop',canContinue:true,steerToken:token})});
 await f.poll.read();
 token='replacement';
 await f.poll.read();
 await f.poll.read();
 assert.deepEqual(f.observations.map(value=>value.steerToken),['first','replacement']);
});

test('Worker command runs respect conversation, result, approval and observation boundaries',async()=>{
 const {groupWorkerTimeline,workerInvocationKind,workerTurns}=await import('../frontend/src/worker-messages.ts');
 const {collapsedWorkerProcess,partitionWorkerTurn}=await import('../frontend/src/worker-turn-presentation.ts');
 const row=(id,kind,extra={})=>({id,historyId:id,kind,turnKey:'one',text:id,status:'completed',...extra});
 const command=(id,extra={})=>row(id,'activity',{workerTool:{kind:'execute',command:'echo '+id},...extra});
 const image=id=>row(id,'activity',{text:'',activity:{kind:'image',target:id+'.png'}});
 const items=[
  row('input','user'),row('opening','assistant',{workerPhase:'commentary'}),
  command('a'),command('b',{activity:{kind:'read',target:'README.md'}}),
  row('approval','approvalNotice',{text:'approval',status:'pending'}),
  command('c'),row('progress','assistant'),command('d'),row('steer','user'),command('e'),
  image('wide'),image('narrow'),{...image('artifact'),artifacts:[{id:'file',name:'result.png'}]},
  command('f'),row('final','assistant',{workerPhase:'final_answer'}),command('cleanup'),command('next',{turnKey:'two'}),
 ];
 const notices=['pending','unknown','answered'].map(status=>row(status,'approvalNotice',{interactionAfter:'steer',text:'question',status}));
 const rows=workerMessages({messages:[],history:{items}},notices);
 const groups=rows=>groupWorkerTimeline(rows).map(group=>group.map(row=>row.id));
 assert.deepEqual(groups(rows),[['input'],['opening'],['a','b'],['c'],['progress'],['d'],['steer'],['pending'],['unknown'],['answered'],['e','wide','narrow','artifact','f'],['final'],['cleanup'],['next']]);
 assert.equal(workerInvocationKind(rows.find(r=>r.id==='artifact')),'image');
 const turn=workerTurns(rows)[0];
 const part=partitionWorkerTurn(turn,{turnStatus:'completed'});
 assert.deepEqual(groups(part.process).slice(-2),[['e','wide','narrow','artifact','f'],['cleanup']]);
 assert.deepEqual(collapsedWorkerProcess(part).map(row=>row.id),['steer','pending','unknown']);
 const pair=[command('first'),command('second')];
 assert.deepEqual(groups(workerMessages(undefined,pair,'second')),[['first'],['second']]);
 const approval=row('decision','approvalNotice',{text:'approval',interactionAfter:'first'});
 assert.deepEqual(groups(workerMessages(undefined,[...pair,approval])),[['first'],['second']]);
 assert.deepEqual(groups(workerMessages(undefined,pair)),[['first','second']]);
});

test('Worker mixed counts follow view calls, not file handles, and never swallow exceptions',async()=>{
 const {groupWorkerTimeline}=await import('../frontend/src/worker-messages.ts');
 const {workerRunSummary}=await import('../frontend/src/worker-turn-presentation.ts');
 const {translator}=await import('../frontend/src/i18n/core.ts');
 const item=(id,extra)=>({id,historyId:id,turnKey:'one',status:'completed',kind:'activity',text:'',...extra});
 const items=Array.from({length:60},(_,i)=>[
  item('c'+i,{workerTool:{kind:'execute',command:'chart '+i}}),
  item('i'+i,{activity:{kind:'image',target:'chart.png'},artifacts:i%2?[{id:'same',name:'chart.png'}]:[]}),
 ]).flat();
 const rows=workerMessages(undefined,items);
 assert.deepEqual(groupWorkerTimeline(rows),[rows]);
 assert.equal(workerRunSummary(rows,translator('zh-CN').t),'已运行 60 条命令 · 已查看 60 张图片');
 assert.equal(workerRunSummary(rows.slice(0,2),translator('en').t),'Ran 1 command · Viewed 1 image');
 for(const boundary of [
  {workerTool:{kind:'execute',exitCode:1}}, {workerTool:{kind:'edit'}},
  {workerTool:{kind:'other',diffs:[{path:'chart.ts'}]}}, {activity:{kind:'image'}},
  ...['pending','failed','declined','running','unknown','interrupted'].map(status=>({status,workerTool:{kind:'execute'}})),
 ]){
  const split=workerMessages(undefined,[...items.slice(0,2),item('boundary',boundary),...items.slice(2,4)]);
  assert.deepEqual(groupWorkerTimeline(split).map(group=>group.length),[2,1,2]);
 }
});

test('Worker command details use supplied commands, keeping display-only and truncated titles out of copy',async()=>{
 const {workerCommandText}=await import('../frontend/src/worker-command.ts');
 const title="/bin/zsh -lc 'echo visible'";
 const tool=fields=>({tool:{workerTool:{kind:'execute',title,...fields}}});
 assert.equal(workerCommandText(tool({command:'actual command'}),'codex'),'actual command');
 assert.equal(workerCommandText(tool({}),'codex'),title);
 assert.equal(workerCommandText(tool({title:title+'…'}),'codex'),undefined);
 assert.equal(workerCommandText(tool({}),'caelis'),undefined);
 assert.equal(workerCommandText(tool({}),'antigravity'),undefined);
 assert.equal(workerCommandText(tool({kind:'terminal'}),'antigravity'),title);
 assert.equal(workerCommandText(tool({kind:'terminal',title:title+'…'}),'antigravity'),undefined);
});

test('Worker tool groups auto-expand while executing, auto-collapse when settled, and preserve manual state',async()=>{
 const {workerToolGroupRunning}=await import('../frontend/src/worker-turn-presentation.ts');
 const item=status=>({status,tool:{status}});

 // Active group detection across concurrent tool rows and turn boundaries.
 for(const status of ['inProgress','in_progress','running','working','pending']){
  assert.equal(workerToolGroupRunning([item('completed'),item(status)],{turnRunning:true}),true,status);
 }
 assert.equal(workerToolGroupRunning([item('failed'),item('inProgress')],{turnRunning:true}),true,'concurrent tool keeps group running');
 assert.equal(workerToolGroupRunning([item('completed'),item('completed')],{turnRunning:true}),false,'completed group settles');
 assert.equal(workerToolGroupRunning([item('completed'),item('failed')],{turnRunning:true}),false,'failed group settles');
 assert.equal(workerToolGroupRunning([item('completed'),item('cancelled')],{turnRunning:true}),false,'cancelled group settles');
 assert.equal(workerToolGroupRunning([item('interrupted')],{turnRunning:true}),false,'interrupted group settles');
 assert.equal(workerToolGroupRunning([item('inProgress')],{turnRunning:false}),false,'non-running turn settles stale active rows');
 assert.equal(workerToolGroupRunning([item('inProgress')],{historic:true}),false,'historic page defaults collapsed');

});

test('Worker runs fold by default while standalone live operations stay visible',async()=>{
 const {isVisibleWorkerBoundaryMessage,workerToolGroupDefaultOpen}=await import('../frontend/src/worker-turn-presentation.ts');
 const {groupWorkerTimeline}=await import('../frontend/src/worker-messages.ts');
 const tool=(id,kind='execute',status='completed',extra={})=>({
  id,role:'tool',turnKey:'live',text:'',status,artifacts:[],
  tool:{id,kind:'tool',turnKey:'live',text:'',status,artifacts:[],workerTool:{kind,title:id,...(kind==='execute'?{command:'echo '+id}:{})}},
  ...extra,
 });
 const msg=(id,role,text,extra={})=>({id,role,turnKey:'live',text,status:'completed',artifacts:[],...extra});

 // Empty placeholders, hidden events, tool rows, and plan/think/compact never close a group.
 assert.equal(isVisibleWorkerBoundaryMessage(msg('e1','assistant','')),false);
 assert.equal(isVisibleWorkerBoundaryMessage(msg('e2','assistant','   \n\t')),false);
 assert.equal(isVisibleWorkerBoundaryMessage(msg('s0','summary','   ')),false);
 assert.equal(isVisibleWorkerBoundaryMessage(msg('u0','user','   ')),false);
 assert.equal(isVisibleWorkerBoundaryMessage(tool('t0','plan')),false);
 assert.equal(isVisibleWorkerBoundaryMessage(tool('t1','think')),false);
 assert.equal(isVisibleWorkerBoundaryMessage(tool('t2','compact')),false);
 assert.equal(isVisibleWorkerBoundaryMessage(tool('t3','image')),false);

 // Visible standalone messages do close the preceding group.
 assert.equal(isVisibleWorkerBoundaryMessage(msg('a1','assistant','Found two issues.')),true);
 assert.equal(isVisibleWorkerBoundaryMessage(msg('a2','assistant','',{artifacts:[{id:'f1',name:'out.png'}]})),true);
 assert.equal(isVisibleWorkerBoundaryMessage(msg('a3','assistant','',{interactionNotice:{id:'q1',kind:'approvalNotice',text:'question',status:'pending'}})),true);
 assert.equal(isVisibleWorkerBoundaryMessage(msg('u1','user','Also check the tests.')),true);
 assert.equal(isVisibleWorkerBoundaryMessage(msg('u2','user','',{status:'unknown'})),true);
 assert.equal(isVisibleWorkerBoundaryMessage(msg('s1','summary','Checking edge cases.')),true);

 const runningGroups=rows=>groupWorkerTimeline(rows).map((group,index,groups)=>({
  ids:group.map(row=>row.id),
  open:workerToolGroupDefaultOpen(groups,index,{turnRunning:true}),
 }));

 // Active -> all completed (thinking pause) -> appended command -> different tool kind -> hidden approval split.
 assert.deepEqual(runningGroups([tool('c1','execute','inProgress')]),[{ids:['c1'],open:true}]);
 assert.deepEqual(runningGroups([tool('c1','execute','completed')]),[{ids:['c1'],open:true}]);
 assert.deepEqual(runningGroups([tool('c1','execute','completed'),tool('c2','execute','inProgress')]),[{ids:['c1'],open:true},{ids:['c2'],open:true}]);
 assert.deepEqual(runningGroups([tool('c1','execute','completed'),tool('r1','read','completed')]),[
  {ids:['c1','r1'],open:false},
 ]);
 assert.deepEqual(runningGroups([
  tool('c1','execute','completed'),
  tool('c2','execute','completed',{groupStart:true}),
  tool('c3','execute','completed'),
 ]),[
  {ids:['c1'],open:true},
  {ids:['c2','c3'],open:false},
 ]);

 // Empty/whitespace placeholders and non-content tool items do not collapse earlier groups.
 assert.deepEqual(runningGroups([
  tool('c1','execute','completed'),
  msg('blank','assistant','   '),
  tool('p1','plan','completed'),
  tool('k1','compact','completed'),
  tool('i1','image','completed'),
  msg('blank-sum','summary',''),
 ]),[
  {ids:['c1'],open:true},
  {ids:['blank'],open:false},
  {ids:['p1'],open:true},
  {ids:['k1'],open:true},
  {ids:['i1'],open:true},
  {ids:['blank-sum'],open:false},
 ]);

 // First visible assistant prose, steer, question, or reasoning summary closes earlier groups, while a new group opens.
 for(const boundary of [
  msg('prose','assistant','Working on the fix.',{status:'inProgress'}),
  msg('final-stream','assistant','Here is the result.',{phase:'final_answer',status:'inProgress'}),
  msg('file-only','assistant','',{artifacts:[{id:'a1',name:'report.md'}]}),
  msg('question','assistant','',{interactionNotice:{id:'q1',kind:'approvalNotice',text:'question',status:'pending'}}),
  msg('steer','user','Please keep it small.'),
  msg('sum','summary','Reviewing test coverage.'),
 ]){
  assert.deepEqual(runningGroups([
   tool('c1','execute','completed'),
   tool('c2','execute','completed'),
   boundary,
   tool('c3','execute','completed'),
  ]),[
   {ids:['c1','c2'],open:false},
   {ids:[boundary.id],open:false},
   {ids:['c3'],open:true},
  ],boundary.id);
 }

 // Ended turn and historic pages default collapsed even with stale active tool rows.
 const active=groupWorkerTimeline([tool('c1','execute','inProgress'),tool('c2','execute','completed')]);
 assert.equal(workerToolGroupDefaultOpen(active,0,{turnRunning:false}),false);
 assert.equal(workerToolGroupDefaultOpen(active,0,{turnRunning:true,historic:true}),false);
});

test('WorkerChat uses visible message boundaries for tool group disclosure and preserves real spinner state',async t=>{
 const {createServer}=await import('vite');
 const {default:React}=await import('react');
 const {renderToStaticMarkup}=await import('react-dom/server');
 const server=await createServer({server:{middlewareMode:true,ws:false,watch:null},appType:'custom'});
 t.after(()=>server.close());
 const {WorkerChat}=await server.ssrLoadModule('/src/WorkerChat.tsx');
 const tool=(turnKey,id,kind,title,status,extra={})=>({
  turnKey,id,historyId:id,kind:'tool',text:'',status,artifacts:[],
  workerTool:{kind,title,output:'out-'+id},
  ...extra,
 });
 const render=(items,{turnStatus,taskStatus=turnStatus??'running',activeTurnKey=turnStatus?undefined:'live'}={})=>{
  const conversation={messages:[],history:{items,turnStatuses:{old:'completed',...(turnStatus?{live:turnStatus}:{})}}};
  const observation={task:{id:'fixture',status:taskStatus},activeTurnKey,items:[]};
  const html=renderToStaticMarkup(React.createElement(WorkerChat,{id:'fixture',output:{conversation,observation}}));
  return [...html.matchAll(/class="worker-tool-group[^"]*"[^>]*><button[^>]*aria-expanded="(true|false)"[^>]*>([\s\S]*?)<\/button>/g)]
   .map(m=>({open:m[1]==='true',spinning:m[2].includes('worker-spinner')}));
 };
 const base=[
  {turnKey:'old',id:'old-in',historyId:'old-in',kind:'user',text:'old',status:'completed',artifacts:[]},
  tool('old','old-r','read','a.ts','completed'),
  tool('old','old-e','execute','npm test','completed'),
  {turnKey:'old',id:'old-out',historyId:'old-out',kind:'assistant',text:'done',status:'completed',workerPhase:'final_answer',artifacts:[]},
  {turnKey:'live',id:'live-in',historyId:'live-in',kind:'user',text:'live',status:'completed',artifacts:[]},
  tool('live','done-r','read','b.ts','completed'),
  tool('live','done-e','execute','go test','completed'),
  {turnKey:'live',id:'mid',historyId:'mid',kind:'assistant',text:'next',status:'completed',workerPhase:'commentary',artifacts:[]},
 ];
 const liveGroup=status=>[
  ...base,
  tool('live','cur-r','read','c.ts','completed'),
  tool('live','cur-e','execute','make check','completed'),
  tool('live','cur-o','other','mcp__verify',status),
 ];
 // Both completed runs fold. Unsettled or failed tools stay separate.
 const folded={open:false,spinning:false};
 assert.deepEqual(render(liveGroup('inProgress')),[folded,folded,{open:true,spinning:true}]);
 assert.deepEqual(render(liveGroup('completed')),[folded,folded]);
 for(const status of ['failed','cancelled'])
  assert.deepEqual(render(liveGroup(status)),[folded,folded,{open:true,spinning:false}]);

 // Whitespace-only assistant placeholder and hidden approvalNotice do not close the preceding group.
 assert.deepEqual(render([
  ...liveGroup('completed'),
  {turnKey:'live',id:'blank',historyId:'blank',kind:'assistant',text:'   ',status:'inProgress',artifacts:[]},
  {turnKey:'live',id:'hidden-approval',historyId:'hidden-approval',kind:'approvalNotice',text:'approval',status:'pending',interactionAfter:'cur-o'},
  tool('live','next-r','read','d.ts','completed'),
  tool('live','next-e','execute','echo hi','inProgress'),
 ]),[folded,folded]);

 // The first visible assistant text, steer, or reasoning summary closes the preceding group.
 for(const boundary of [
  {turnKey:'live',id:'prose',historyId:'prose',kind:'assistant',text:'Summary incoming',status:'inProgress',workerPhase:'final_answer',artifacts:[]},
  {turnKey:'live',id:'steer',historyId:'steer',kind:'user',text:'Also verify Linux',status:'completed',artifacts:[]},
  {turnKey:'live',id:'reason',historyId:'reason',kind:'reasoningSummary',text:'Inspecting output',status:'completed',artifacts:[]},
 ]){
  assert.deepEqual(render([...liveGroup('completed'),boundary]),[{open:false,spinning:false},{open:false,spinning:false}],boundary.id);
 }

 // Ended turns collapse everything, including stale active tool rows.
 for(const end of ['completed','failed','cancelled']){
  assert.deepEqual(render(liveGroup('inProgress'),{turnStatus:end}),[folded,folded,folded],end);
 }
});

test('sent followup keeps settled rows intact, allows disconnect demotion, and avoids attention flash',async t=>{
 const history={status:'running',history:{items:[
  {id:'u-done',historyId:'u-done',requestId:'u-done',turnKey:'t1',kind:'user',status:'completed',text:'done'},
  {id:'u-sent',historyId:'u-sent',requestId:'u-sent',turnKey:'t2',kind:'user',status:'sent',text:'live'},
  {id:'a-live',historyId:'a-live',turnKey:'t2',kind:'assistant',status:'running',text:'working'},
 ],turnStatuses:{}}};
 const stale=workerMessages(history,[
  {id:'u-done',historyId:'u-done',requestId:'u-done',turnKey:'t1',kind:'user',status:'sent',text:'done'},
  {id:'u-sent',historyId:'u-sent',requestId:'u-sent',turnKey:'t2',kind:'user',status:'unknown',text:'live'},
  {id:'u-rej',historyId:'u-rej',requestId:'u-rej',turnKey:'t2',kind:'user',status:'rejected',text:'late refusal'},
 ]);
 assert.equal(stale.find(r=>r.id==='u-done')?.status,'completed','stale sent cannot overwrite completed row');
 assert.equal(stale.find(r=>r.id==='u-sent')?.status,'unknown','disconnect can demote sent row to unknown');
 const kept=workerMessages(history,[
  {id:'u-rej',historyId:'u-rej',requestId:'u-rej',turnKey:'t2',kind:'user',status:'rejected',text:'late refusal'},
 ]);
 assert.equal(kept.some(r=>r.id==='a-live'),true,'sent prompt preserves turn output when a sibling steer is rejected');

 const {createServer}=await import('vite');
 const server=await createServer({server:{middlewareMode:true,ws:false,watch:null},appType:'custom'});
 t.after(()=>server.close());
 const {workerObservationStatusKey}=await server.ssrLoadModule('/src/WorkerOutput.tsx');
 assert.equal(workerObservationStatusKey({task:{id:'w',status:'running',statusCurrent:true},pendingFollowup:'r1',followupReceipt:{id:'r1',outcome:'sent'}}),'native.taskRunning');
 assert.equal(workerObservationStatusKey({task:{id:'w',status:'running',statusCurrent:true},pendingFollowup:'r1',followupReceipt:{id:'r1',outcome:'unknown'}}),'chat.statusAttention');
});

test('terminal Worker turns do not describe stale tools as running or successful',async()=>{
 const {partitionWorkerTurn,workerActionState}=await import('../frontend/src/worker-turn-presentation.ts');
 const tool={id:'call',role:'assistant',turnKey:'t1',text:'',artifacts:[],tool:{kind:'activity',status:'inProgress'}};
 const turn={turnKey:'t1',first:true,rows:[tool,{...tool,id:'done',status:'completed'}]};
 for(const turnStatus of ['completed','failed','cancelled']){
  const {process}=partitionWorkerTurn(turn,{turnStatus});
  assert.equal(workerActionState(process[0],'other').tense,'neutral');
  assert.equal(workerActionState(process[1],'other').tense,'done');
  assert.equal(process[0].tool.status,'inProgress');
 }
 assert.equal(workerActionState(tool,'other').tense,'live');
});

test('unconfirmed task status never spins stale active rows without a live activeTurn',async()=>{
 const {partitionWorkerTurn}=await import('../frontend/src/worker-turn-presentation.ts');
 const turn={
  turnKey:'t1',
  first:true,
  rows:[
   {id:'u1',role:'user',turnKey:'t1',status:'completed',text:'deliver attachment',artifacts:[]},
   {id:'tool1',role:'assistant',turnKey:'t1',status:'inProgress',text:'',artifacts:[],tool:{id:'tool1',kind:'activity',status:'inProgress'}},
  ],
 };
 for(const taskStatus of ['unknown','unconfirmed','unavailable']){
  const result=partitionWorkerTurn(turn,{taskStatus,isLatestTurn:true});
  assert.equal(result.running,false,`${taskStatus} must not infer running from stale tool rows`);
 }
 const live=partitionWorkerTurn(turn,{taskStatus:'working',activeTurn:'t1',isLatestTurn:true});
 assert.equal(live.running,true,'genuinely running activeTurn stays running');
});

test('WorkerChat renders cleaned Caelis command and read titles while keeping history output and exit codes',async t=>{
 const {createServer}=await import('vite');
 const {default:React}=await import('react');
 const {renderToStaticMarkup}=await import('react-dom/server');
 const server=await createServer({server:{middlewareMode:true,ws:false,watch:null},appType:'custom'});
 t.after(()=>server.close());
 const {WorkerChat}=await server.ssrLoadModule('/src/WorkerChat.tsx');
 const {workerActionState}=await server.ssrLoadModule('/src/worker-turn-presentation.ts');
 const historyItems=[
  {turnKey:'t1',id:'u1',historyId:'u1',kind:'user',text:'check repo',status:'completed',artifacts:[]},
  {turnKey:'t1',id:'cmd-kernel',historyId:'cmd-kernel',kind:'tool',text:'',status:'completed',artifacts:[],
   workerTool:{kind:'execute',title:'git rev-parse HEAD',output:'abc123\n',exitCode:0}},
  {turnKey:'t1',id:'read-kernel',historyId:'read-kernel',kind:'tool',text:'',status:'completed',artifacts:[],
   workerTool:{kind:'read',title:'README.md'}},
  {turnKey:'t1',id:'cmd-acp',historyId:'cmd-acp',kind:'tool',text:'',status:'completed',artifacts:[],
   workerTool:{kind:'execute',title:'RunCommand custom-acp-title',output:'acp-ok\n',exitCode:0}},
  {turnKey:'t1',id:'read-custom',historyId:'read-custom',kind:'tool',text:'',status:'completed',artifacts:[],
   activity:{kind:'read',target:'guide.md'},workerTool:{kind:'read',title:'Read project overview'}},
  {turnKey:'t1',id:'cmd-fail',historyId:'cmd-fail',kind:'tool',text:'',status:'failed',artifacts:[],
   workerTool:{kind:'execute',title:'git status --short',output:'fatal: not a git repo\n',exitCode:128}},
 ];
 // Even if a live observation row carries only kind/title without output/exitCode,
 // merging with persisted history retains output and exitCode for expansion.
 const liveItems=historyItems.filter(item=>item.kind==='tool').map(item=>({
  ...item,
  workerTool:{kind:item.workerTool.kind,title:item.workerTool.title},
 }));
 const merged=workerMessages({status:'running',messages:[],history:{items:historyItems}},liveItems);
 const byId=new Map(merged.map(row=>[row.id,row]));
 assert.equal(byId.get('cmd-kernel').tool.workerTool.output,'abc123\n');
 assert.equal(byId.get('cmd-kernel').tool.workerTool.exitCode,0);
 assert.equal(byId.get('cmd-acp').tool.workerTool.output,'acp-ok\n');
 assert.equal(byId.get('cmd-acp').tool.workerTool.exitCode,0);
 assert.equal(byId.get('cmd-fail').tool.workerTool.exitCode,128);
 assert.equal(workerActionState(byId.get('cmd-kernel'),'execute').exitCode,0);
 assert.equal(workerActionState(byId.get('cmd-fail'),'execute').failed,true);

 const html=renderToStaticMarkup(React.createElement(WorkerChat,{
  id:'fixture',
  task:{title:'Check repo',status:'running',runtime:'caelis'},
  output:{
   conversation:{status:'running',messages:[],history:{items:historyItems.flatMap(item=>[item,
    {...item,id:item.id+'-gap',historyId:item.id+'-gap',kind:'assistant',text:'Progress',workerPhase:'commentary'}])}},
   observation:{task:{id:'fixture',status:'running',statusCurrent:true},activeTurnKey:'t1',items:liveItems},
  },
 }));
 assert.ok(html.includes('git rev-parse HEAD'),'cleaned kernel command should be visible');
 assert.ok(!html.includes('RunCommand git rev-parse HEAD'),'redundant kernel RunCommand prefix must not appear');
 assert.ok(html.includes('README.md'),'cleaned kernel Read target should be visible');
 assert.ok(!html.includes('Read README.md'),'redundant kernel Read prefix must not appear');
 assert.ok(html.includes('RunCommand custom-acp-title'),'ACP custom title must stay untouched');
 assert.ok(html.includes('guide.md'),'location-backed Read keeps its target');
});
