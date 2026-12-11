import {test} from 'node:test';
import assert from 'node:assert/strict';
import {createWebOperations,webOperationNotSent} from '../frontend/src/web-operations.ts';
function fixture(){
 const saved=new Map(),posts=[],receipts=new Map();let counter=0,reply;
 const failure=(code,detail)=>Object.assign(Error(detail||code),{code,detail});
 const reopen=()=>createWebOperations({storage:{getItem:k=>saved.get(k),setItem:(k,v)=>saved.set(k,v)},identity:()=>String(++counter).padStart(32,'0'),failure,
 post:async(path,body)=>{posts.push(body);return await reply(body)},receipt:async id=>receipts.get(id)||{state:'pending'}});
 return {call:reopen(),reopen,posts,receipts,saved,failure,setReply:v=>reply=v};
}
test('known refusal reads original receipt, correction uses a new explicit ID',async()=>{
 const f=fixture();f.setReply(async b=>{f.receipts.set(b.id,{state:'complete',error:'operation_rejected'});throw f.failure('operation_rejected')});
 await assert.rejects(f.call('/connect',['bad-secret'],false),/operation_rejected/);
 assert(![...f.saved.values()].join('').includes('bad-secret'));
 f.setReply(async b=>({value:'connected'}));
 assert.equal(await f.call('/connect',['corrected-secret',true],false),'connected');
 assert.notEqual(f.posts[0].id,f.posts[1].id);
});
test('lost response and edited payload read original first; never inherit or replay',async()=>{
 const f=fixture();f.setReply(async()=>{throw f.failure('network')});
 await assert.rejects(f.call('/settings',['first'],false),/network/);
 f.receipts.set(f.posts[0].id,{state:'complete',value:'first saved'});
 await assert.rejects(f.call('/settings',['edited'],false),/previous_operation_resolved/);
 assert.equal(f.posts.length,1);
 f.setReply(async()=>({value:'edited saved'}));
 assert.equal(await f.call('/settings',['edited'],false),'edited saved');
 assert.equal(f.posts.length,2);assert.notEqual(f.posts[0].id,f.posts[1].id);
});
test('conflict still reads original; true unknown cannot authorize a new write',async()=>{
 const f=fixture();f.setReply(async b=>{f.receipts.set(b.id,{state:'complete',value:'original'});throw f.failure('request_conflict')});
 assert.equal(await f.call('/settings',['same'],false),'original');
 const u=fixture();u.setReply(async()=>({value:{outcome:'unknown',id:'native-original'}}));
 await u.call('/settings',['old'],false);
 u.receipts.set(u.posts[0].id,{state:'complete',value:{outcome:'unknown'}});
 await assert.rejects(u.call('/settings',['changed'],false),/operation_unconfirmed/);
 assert.equal(u.posts.length,1);
});

test('terminal native refusal carries only its safe detail from the original receipt',async()=>{
 const f=fixture();f.setReply(async b=>{f.receipts.set(b.id,{state:'complete',error:'operation_rejected',detail:'invalid_bot_address'});throw f.failure('network')});
 await assert.rejects(f.call('/connect',['wrong'],false),error=>error.code==='operation_rejected'&&error.detail==='invalid_bot_address');
 f.setReply(async()=>({value:'connected'}));
 assert.equal(await f.call('/connect',['correct'],false),'connected');
 assert.equal(f.posts.length,2);
 const unsafe=fixture();unsafe.setReply(async b=>{unsafe.receipts.set(b.id,{state:'complete',error:'operation_rejected',detail:'PRIVATE_NATIVE_BODY'});throw unsafe.failure('network')});
 await assert.rejects(unsafe.call('/connect',['fixture'],false),error=>error.code==='operation_rejected'&&error.detail===undefined&&!error.message.includes('PRIVATE_'));
});

test('HTTP refusal alone never clears an unconfirmed original operation',async()=>{
 const f=fixture();f.setReply(async()=>{throw f.failure('operation_rejected','pairing_code_expired')});
 await assert.rejects(f.call('/connect',['original'],false),error=>error.code==='operation_rejected');
 const original=[...f.saved.values()].join('');
 await assert.rejects(f.call('/connect',['changed'],false),error=>error.code==='operation_unconfirmed');
 assert.equal(f.posts.length,1);assert.equal([...f.saved.values()].join(''),original);
});

test('network timeout and response decoding failures retain the same original identity',async()=>{
 for(const error of [new TypeError('network failed'),new DOMException('timeout','TimeoutError'),new SyntaxError('response JSON was truncated')]){
  const f=fixture();f.setReply(async()=>{throw error});
  await assert.rejects(f.call('/connect',['original'],false),cause=>cause===error);
  const original=[...f.saved.values()].join('');
  await assert.rejects(f.call('/connect',['edited'],false),cause=>cause.code==='operation_unconfirmed'&&cause.detail===undefined);
  assert.equal(f.posts.length,1);assert.equal([...f.saved.values()].join(''),original);
 }
});

test('uncertain remote approval cannot consume a different local approval slot',async()=>{
 const saved=new Map(),posts=[];let n=0;
 const invoke=createWebOperations({storage:{getItem:k=>saved.get(k)||null,setItem:(k,v)=>saved.set(k,v)},identity:()=>`isolated-request-${++n}`,failure:code=>Object.assign(Error(code),{code}),post:async(path,body)=>{posts.push(body);if(body.args[0].id==='remote-request')throw Object.assign(Error('operation_unconfirmed'),{code:'operation_unconfirmed'});return {value:null}},receipt:async()=>({state:'complete',error:'operation_unconfirmed'})});
 const path='/api/v1/conversation/decide';
 await assert.rejects(invoke(path,[{id:'remote-request',choice:'approve'}],false));
 const original=JSON.parse(saved.get('caelisbot.pending-operations'))[path+'@remote-request'];assert.ok(original);
 await invoke(path,[{id:'local-request',choice:'approve'}],false);
 await assert.rejects(invoke(path,[{id:'remote-request',choice:'decline'}],false));
 assert.equal(posts.length,2);assert.equal(JSON.parse(saved.get('caelisbot.pending-operations'))[path+'@remote-request'],original);
});

test('one Bot connection unknown cannot gate another stable environment',async()=>{
 const saved=new Map(),posts=[];let n=0,reads=0;
 const invoke=createWebOperations({storage:{getItem:k=>saved.get(k)||null,setItem:(k,v)=>saved.set(k,v)},identity:()=>`isolated-peer-${++n}`,failure:code=>Object.assign(Error(code),{code}),post:async(path,body)=>{posts.push(body);if(body.args[0].id==='peer-one')throw Object.assign(Error('operation_unconfirmed'),{code:'operation_unconfirmed'});return {value:{id:'peer-two',state:'ready'}}},receipt:async id=>{reads++;return {state:'complete',error:'operation_unconfirmed',recovery:{operationId:id,profileId:'peer-one',canAuthorize:true}}}});
 const path='/api/v1/machines/connect-bot';
 await assert.rejects(invoke(path,[{id:'peer-one',address:'http://127.0.0.1:1',code:'one'}],false));
 const before=reads;await invoke(path,[{id:'peer-two',address:'http://127.0.0.1:2',code:'two'}],false);
 assert.equal(reads,before);assert.equal(posts.length,2);assert.ok(JSON.parse(saved.get('caelisbot.pending-operations'))[path+'@peer-one']);
});

test('inflight remote question answer leaves another original question usable',async()=>{
 let release,entered;const held=new Promise(r=>release=r),started=new Promise(r=>entered=r),posts=[];let n=0;
 const invoke=createWebOperations({storage:{getItem:()=>null,setItem(){}},identity:()=>`question-original-${++n}`,failure:code=>Object.assign(Error(code),{code}),post:async(path,body)=>{posts.push(body);if(body.args[0]==='Q-remote'){entered();await held}return {value:'recorded'}},receipt:async()=>({state:'pending'})});
 const path='/api/v1/conversation/answer-question';const remote=invoke(path,['Q-remote','native-binding','answer','original-remote-answer'],false);await started;
 assert.equal(await invoke(path,['Q-local','local-binding','answer','original-local-answer'],false),'recorded');
 release();await remote;assert.equal(posts.length,2);
});

const answerPath='/api/v1/conversation/answer-question',pendingKey='caelisbot.pending-operations';
test('resident submit keeps its ingress ID during a live wait and on lost delivery',async()=>{
 const f=fixture(),path='/api/v1/conversation/submit';
 const original={id:'native-original',text:'🙂'};
 const next={id:'native-next',text:'Which model and tools are available?'};
 f.setReply(async body=>({value:{id:body.args[0].id,outcome:'unknown',pending:true}}));
 assert.deepEqual(await f.call(path,[original],false),{id:original.id,outcome:'unknown',pending:true});
 const ingress=f.posts[0].id;
 f.receipts.set(ingress,{state:'complete',value:{id:original.id,outcome:'unknown',pending:true}});
 assert.equal((await f.call.reconcileSubmit(original.id)).pending,true);
 assert.equal((await f.call(path,[original],false)).pending,true);
 await assert.rejects(f.call(path,[next],false),error=>error.webOperationNotSent&&error.code==='operation_unconfirmed');
 const reopened=f.reopen();
 f.receipts.set(ingress,{state:'complete',value:{id:original.id,outcome:'unknown'}});
 assert.equal((await reopened.reconcileSubmit(original.id)).outcome,'unknown');
 await assert.rejects(reopened(path,[next],false),error=>error.webOperationNotSent&&error.code==='operation_unconfirmed');
 assert.equal(f.posts.length,1);
 assert.equal(JSON.parse(f.saved.get(pendingKey))[path],ingress);
 f.receipts.set(ingress,{state:'complete',value:{id:original.id,outcome:'accepted'}});
 assert.equal(await reopened.reconcileSubmit(next.id),undefined);
 assert.equal(JSON.parse(f.saved.get(pendingKey))[path],ingress);
 assert.equal((await reopened.reconcileSubmit(original.id)).outcome,'accepted');
 assert.equal((await reopened.reconcileSubmit(original.id)).outcome,'accepted');
 assert.deepEqual(JSON.parse(f.saved.get(pendingKey)),{});
 f.setReply(async body=>({value:{id:body.args[0].id,outcome:'accepted'}}));
 assert.equal((await reopened(path,[next],false)).id,next.id);
 assert.equal(f.posts.length,2);
});

test('dropped resident submit response can read its live receipt without a second POST',async()=>{
 const f=fixture(),path='/api/v1/conversation/submit';
 const original={id:'native-original',text:'fixture'};
 f.setReply(async body=>{
  f.receipts.set(body.id,{state:'complete',value:{id:original.id,outcome:'unknown',pending:true}});
  throw f.failure('network');
 });
 assert.equal((await f.call(path,[original],false)).pending,true);
 assert.equal(f.posts.length,1);
});

test('restart refusal releases the resident send slot after reload, including a lost POST response',async()=>{
 for(const dropResponse of [false,true]){
  const f=fixture(),path='/api/v1/conversation/submit';
  const blocked={id:'native-restart-refused',text:'keep this draft'};
  const rejection={id:blocked.id,outcome:'rejected'};
  f.setReply(async body=>{
   f.receipts.set(body.id,{state:'complete',value:rejection});
   if(dropResponse)throw f.failure('network');
   return {value:rejection};
  });
  assert.deepEqual(await f.call(path,[blocked],false),rejection);
  assert.equal(f.posts.length,1);
  assert.deepEqual(JSON.parse(f.saved.get(pendingKey)),{});

  const reopened=f.reopen();
  const next={...blocked,id:'native-after-restart-cancelled'};
  f.setReply(async body=>({value:{id:body.args[0].id,outcome:'accepted'}}));
  assert.deepEqual(await reopened(path,[next],false),{id:next.id,outcome:'accepted'});
  assert.deepEqual(f.posts.map(({args})=>args[0]),[blocked,next]);
  assert.notEqual(f.posts[0].id,f.posts[1].id);
 }
});

test('draft read on reload releases a saved restart refusal without posting again',async()=>{
 const f=fixture(),path='/api/v1/conversation/submit';
 const ingress='original-web-id',rejected={id:'original-input-id',outcome:'rejected'};
 f.saved.set(pendingKey,JSON.stringify({[path]:ingress}));
 f.receipts.set(ingress,{state:'complete',value:rejected});
 const reopened=f.reopen();
 assert.deepEqual(await reopened.reconcileSubmit(),rejected);
 assert.deepEqual(JSON.parse(f.saved.get(pendingKey)),{});
 assert.equal(f.posts.length,0);
 f.setReply(async body=>({value:{id:body.args[0].id,outcome:'accepted'}}));
 assert.equal((await reopened(path,[{id:'explicit-after-reload',text:'keep this draft'}],false)).outcome,'accepted');
 assert.equal(f.posts.length,1);
 assert.notEqual(f.posts[0].id,ingress);
});

test('operation capacity refuses the current submit before dispatch and releases its slot on reload',async()=>{
 const f=fixture(),path='/api/v1/conversation/submit';
 f.setReply(async()=>{throw f.failure('operation_capacity');});
 await assert.rejects(f.call(path,[{id:'at-capacity',text:'draft'}],false),error=>error.code==='operation_capacity'&&webOperationNotSent(error));
 assert.deepEqual(JSON.parse(f.saved.get(pendingKey)),{});
 const reopened=f.reopen();
 f.setReply(async body=>({value:{id:body.args[0].id,outcome:'accepted'}}));
 assert.deepEqual(await reopened(path,[{id:'explicit-after-capacity',text:'draft'}],false),{id:'explicit-after-capacity',outcome:'accepted'});
 assert.equal(f.posts.length,2);
 assert.notEqual(f.posts[0].id,f.posts[1].id);
});

function answerFixture(slots,receipts){
 const saved=new Map([[pendingKey,JSON.stringify(slots)]]),reads=[],posts=[];
 const reload=()=>createWebOperations({
  storage:{getItem:k=>saved.get(k),setItem:(k,v)=>saved.set(k,v)},
  identity:()=>{throw Error('answers must use their own identity')},
  failure:code=>Object.assign(Error(code),{code}),
  receipt:async(id,allowMissing)=>{
   reads.push(id);
   return receipts[id]??{state:allowMissing?'missing':'pending'};
  },
  post:async(path,body)=>{
   assert.equal(path,answerPath);posts.push(body);
   receipts[body.id]={state:'complete',value:body.args[2]};
   return {value:body.args[2]};
  },
 });
 return {reads,posts,reload,slots:()=>JSON.parse(saved.get(pendingKey))};
}
test('fresh card sends one answer with a retained old Web receipt, before and after reload',async()=>{
 for(const previous of [{state:'pending'},{state:'complete',value:'original'}]){
  const oldScope=answerPath+'@Q1',scope=answerPath+'@'+JSON.stringify(['Q1','binding','old-scope']);
  const slots={[oldScope]:'old-web-id',[scope]:'old-scope.original'};
  const f=answerFixture(slots,{'old-web-id':previous,'old-scope.original':previous});
  const retry=['Q1','binding','new answer','fresh-scope.retry'];
  assert.equal(await f.reload()(answerPath,retry,false),'new answer');
  assert.equal(await f.reload()(answerPath,retry,false),'new answer');
  assert.deepEqual(f.posts,[{id:retry[3],args:retry}]);
  assert.deepEqual(f.reads,[retry[3],retry[3]]);
  assert.deepEqual(f.slots(),slots);
 }
});
test('same-card receipt lookup distinguishes the original and a new click',async()=>{
 const scope=answerPath+'@'+JSON.stringify(['Q1','binding','same-scope']);
 const oldID='same-scope.original',old=['Q1','binding','original',oldID];
 const next=['Q1','binding','new answer','same-scope.next'];
 const receipts={[oldID]:{state:'pending'}};
 const f=answerFixture({[scope]:oldID},receipts);
 const call=f.reload();
 await assert.rejects(call(answerPath,old,false),error=>error.code==='operation_unconfirmed'&&!webOperationNotSent(error));
 await assert.rejects(call(answerPath,next,false),error=>error.code==='operation_unconfirmed'&&webOperationNotSent(error));
 assert.deepEqual(f.slots(),{[scope]:oldID});
 receipts[oldID]={state:'complete',value:'original'};
 await assert.rejects(call(answerPath,next,false),error=>error.code==='previous_operation_resolved'&&webOperationNotSent(error));
 assert.deepEqual(f.reads,[oldID,oldID,oldID]);
 assert.deepEqual(f.posts,[]);
 assert.equal(await call(answerPath,next,false),'new answer');
 assert.deepEqual(f.posts,[{id:next[3],args:next}]);
});
test('concurrent same-card calls keep uncertainty with the submitted identity',async()=>{
 let release,entered;
 const holding=new Promise(resolve=>{release=resolve;});
 const started=new Promise(resolve=>{entered=resolve;});
 const posts=[];
 const call=createWebOperations({
  storage:{getItem:()=>null,setItem(){}},
  identity:()=>{throw Error('unexpected identity generation');},
  failure:code=>Object.assign(Error(code),{code}),
  receipt:async()=>({state:'missing'}),
  post:async(_,body)=>{posts.push(body);entered();await holding;return {value:'original'};},
 });
 const original=['Q1','binding','original','scope.original'];
 const first=call(answerPath,original,false);
 await started;
 try{
  await assert.rejects(call(answerPath,original,false),error=>error.code==='operation_unconfirmed'&&!webOperationNotSent(error));
  await assert.rejects(call(answerPath,['Q1','binding','different click','scope.other'],false),error=>error.code==='operation_unconfirmed'&&webOperationNotSent(error));
 }finally{release();}
 assert.equal(await first,'original');
 assert.deepEqual(posts,[{id:original[3],args:original}]);
});
test('an explicit click after a missing receipt resumes the original answer identity',async()=>{
 const scope=answerPath+'@'+JSON.stringify(['Q1','binding','scope']);
 const original='scope.original';
 const f=answerFixture({[scope]:original},{});
 const args=['Q1','binding','explicit answer','scope.new-click'];
 const used=[];
 assert.equal(await f.reload()(answerPath,args,false,id=>used.push(id)),'explicit answer');
 assert.deepEqual(used,[original]);
 assert.deepEqual(f.reads,[original]);
 assert.deepEqual(f.posts,[{id:original,args:['Q1','binding','explicit answer',original]}]);
 assert.equal(args[3],'scope.new-click');
 assert.equal(await f.reload()(answerPath,['Q1','binding','explicit answer',original],false),'explicit answer');
 assert.equal(f.posts.length,1);
});
test('a resumed answer preserves its slot on conflict or loss with an accepted original',async()=>{
 const scope=answerPath+'@'+JSON.stringify(['Q1','binding','scope']);
 const original='scope.original';
 for(const code of ['request_conflict','network']){
  const storage=new Map([[pendingKey,JSON.stringify({[scope]:original})]]);
  const reads=[],posts=[];
  const call=createWebOperations({
   storage:{getItem:k=>storage.get(k),setItem:(k,v)=>storage.set(k,v)},
   identity:()=>{throw Error('unexpected identity generation');},
   failure:code=>Object.assign(Error(code),{code}),
   receipt:async(id,allowMissing)=>{
    reads.push([id,allowMissing]);
    return allowMissing?{state:'missing'}:{state:'complete',value:'回答已提交，等待后续回复。'};
   },
   post:async(_,body)=>{posts.push(body);throw Object.assign(Error(code),{code});},
  });
  await assert.rejects(call(answerPath,['Q1','binding','re-entered answer','scope.click'],false),error=>error.code===code&&webOperationNotSent(error)===(code==='request_conflict'));
  assert.deepEqual(posts,[{id:original,args:['Q1','binding','re-entered answer',original]}]);
  assert.deepEqual(reads,code==='request_conflict'?[[original,true]]:[[original,true],[original,undefined]]);
  assert.deepEqual(JSON.parse(storage.get(pendingKey)),{[scope]:original});
 }
});
test('a lost answer response reads the saved rejection under the actual submitted ID',async()=>{
 const scope=answerPath+'@'+JSON.stringify(['Q1','binding','scope']);
 for(const resumed of [false,true]){
  const original='scope.original',clicked='scope.selected',activeID=resumed?original:clicked;
  const refused='本地记录不可用，回答未提交；请重试。';
  const storage=new Map([[pendingKey,JSON.stringify(resumed?{[scope]:original}:{})]]);
  const reads=[],posts=[];
  const call=createWebOperations({
   storage:{getItem:k=>storage.get(k),setItem:(k,v)=>storage.set(k,v)},
   identity:()=>{throw Error('unexpected identity generation');},
   failure:code=>Object.assign(Error(code),{code}),
   receipt:async(id,allowMissing)=>{
    reads.push(id);
    return allowMissing?{state:'missing'}:{state:'complete',value:refused};
   },
   post:async(_,body)=>{posts.push(body);throw Error('response lost');},
  });
  const answer=call(answerPath,['Q1','binding','answer',clicked],false);
  if(resumed)await assert.rejects(answer,error=>error.code==='operation_rejected'&&webOperationNotSent(error));
  else assert.equal(await answer,refused);
  assert.deepEqual(reads,[activeID,activeID]);
  assert.deepEqual(posts,[{id:activeID,args:['Q1','binding','answer',activeID]}]);
  assert.deepEqual(JSON.parse(storage.get(pendingKey)),{});
 }
});
test('card refresh can release a saved rejection without posting or releasing unknown receipts',async()=>{
 const scope=answerPath+'@'+JSON.stringify(['Q1','binding','scope']);
 const original='scope.original';
 const receipts={[original]:{state:'pending'}};
 const f=answerFixture({[scope]:original},receipts);
 const call=f.reload();
 assert.equal(await call.checkAnswer('Q1','other binding','scope'),undefined);
 assert.equal(await call.checkAnswer('Q1','binding','scope','scope.other'),undefined);
 for(const receipt of [{state:'pending'},{state:'missing'},{state:'complete',error:'operation_retired'},{state:'complete',value:'回答投递结果待核对，不会自动重发。'}]){
  receipts[original]=receipt;
  assert.equal(await call.checkAnswer('Q1','binding','scope'),undefined);
  assert.deepEqual(f.slots(),{[scope]:original});
 }
 receipts[original]={state:'complete',value:'选项序号无效，请使用卡片列出的序号。'};
 const confirmed=await Promise.all([
  call.checkAnswer('Q1','binding','scope'),
  call.checkAnswer('Q1','binding','scope',original),
 ]);
 assert.deepEqual(confirmed,[{requestID:original,outcome:'rejected'},{requestID:original,outcome:'rejected'}]);
 assert.deepEqual(f.posts,[]);
 assert.deepEqual(f.slots(),{});
 assert.equal(await call(answerPath,['Q1','binding','new answer','scope.new'],false),'new answer');
 assert.deepEqual(f.posts.map(post=>post.id),['scope.new']);
});

test('channel removal retains an unconfirmed receipt and accepts a different explicit target',async()=>{
 for(const channel of ['telegram','weixin']){
  const f=fixture(),forget='/api/v1/channels/forget-'+channel,finish='/api/v1/channels/finish-'+channel+'-removal';
  f.setReply(async body=>{
   f.receipts.set(body.id,{state:'complete',error:'operation_unconfirmed'});
   throw f.failure('operation_unconfirmed');
  });
  await assert.rejects(f.call(forget,['generation-A'],false),/operation_unconfirmed/);
  const original=f.posts[0].id;
  const call=f.reopen();
  await assert.rejects(call(forget,['generation-A'],false),/operation_unconfirmed/);
  assert.equal(f.posts.length,1);
  f.setReply(async()=>({value:{paired:false}}));
  await call(finish,['cleanup-A'],false);
  await call(forget,['generation-B'],false);
  assert.deepEqual(f.posts.map(({args})=>args),[['generation-A'],['cleanup-A'],['generation-B']]);
  assert.equal(new Set(f.posts.map(({id})=>id)).size,3);
  assert.ok(Object.values(JSON.parse(f.saved.get(pendingKey))).includes(original));
 }
});
