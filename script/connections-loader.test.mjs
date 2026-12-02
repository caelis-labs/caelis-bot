import test from 'node:test';
import assert from 'node:assert/strict';
import {inspectedModels,refreshConnection,readSelections,workerPickerValue,followingWorkerModel,encodeModel} from '../frontend/src/settings/runtime/connections-loader.ts';

const option={model:'test',name:'Test',efforts:['low','high'],defaultEffort:'high',serviceTiers:[],imageInput:true};
const ready={state:'ready',models:[{value:'test',noAuth:false,parameters:option}]};
test('inspection reuses authoritative parameters and excludes unauthenticated models',()=>{
 assert.deepEqual(inspectedModels({...ready,models:[...ready.models,{value:'unavailable',noAuth:true}]}),[option]);
 assert.deepEqual(inspectedModels({...ready,state:'incompatible'}),[]);
 assert.equal(inspectedModels({...ready,models:[{value:'old',noAuth:false}]}),null);
});
test('saved settings probes are independent and agy absence needs just one read',async()=>{
 const calls=[];
 const codex=Promise.withResolvers();
 const call=async(method,id)=>{
  calls.push([method,id]);
  if(id==='codex')return codex.promise;
  return {state:id==='antigravity'?'missing':'ready',models:id==='antigravity'?[]:ready.models,settings:{runtime:id}};
 };
 const signal=new AbortController().signal;
 const other=refreshConnection(call,'codex',signal);
 assert.deepEqual((await refreshConnection(call,'caelis',signal)).models,[option]);
 assert.equal((await refreshConnection(call,'antigravity',signal)).state.state,'missing');
 codex.resolve({...ready,settings:{runtime:'codex'}});
 await other;
 assert.deepEqual(calls,[['InspectSavedSetup','codex'],['InspectSavedSetup','caelis'],['InspectSavedSetup','antigravity']]);
});
test('retained read handles a quick failure, but never retries a superseded request',async()=>{
 const control=new AbortController();
 let reads=0;
 const done=await refreshConnection(async()=>{
  if(++reads===1)throw Error('transport failed');
  return {...ready,settings:{runtime:'codex'}};
 },'codex',control.signal);
 assert.equal(reads,2);
 assert.deepEqual(done.models,[option]);
 const pending=Promise.withResolvers();
 const obsolete=refreshConnection(()=>{reads++;return pending.promise},'codex',control.signal);
 control.abort();
 pending.reject(new DOMException('signal is aborted without reason','AbortError'));
 await assert.rejects(obsolete,{name:'AbortError'});
 assert.equal(reads,3);
});
test('deadline and real failure remain distinct and the catalog fallback uses read-only calls',async()=>{
 const {signal}=new AbortController();
 let attempts=0;
 await assert.rejects(refreshConnection(async()=>{attempts++;throw new DOMException('deadline','TimeoutError')},'caelis',signal),{name:'TimeoutError'});
 assert.equal(attempts,1);
 await assert.rejects(refreshConnection(async()=>{attempts++;throw Error('host unavailable')},'caelis',signal),/host unavailable/);
 assert.equal(attempts,3);
 const result=await refreshConnection(async(method,id)=>{
  assert.equal(id,'caelis');
  if(method==='InspectSavedSetup')return {...ready,settings:{runtime:id},models:[{value:'old',noAuth:false}]};
  assert.equal(method,'SetupModels');return [option];
 },'caelis',signal);
 assert.deepEqual(result.models,[option]);
});
test('selection reads publish independently and preserve an explicit saved Worker model',async()=>{
 const saved={runtime:'codex',work:{model:'removed',effort:'high',serviceTier:''}};
 let reads=0;
 const overview=Promise.withResolvers();
 const seen=[];
 const work=readSelections(async method=>{
  if(method==='LocalWorkerSelection'){reads++;return saved;}
  if(method==='ExecutionSettings')throw Error('read unavailable');
  return overview.promise;
 },values=>seen.push(values));
 await new Promise(resolve=>setImmediate(resolve));
 assert.equal(seen.at(-1)[0],undefined);
 assert.equal(seen.at(-1)[1].status,'rejected');
 assert.equal(seen.at(-1)[2].value.runtime,'codex');
 overview.resolve({active:'caelis',hasRuntimeChoice:true});await work;
 assert.equal(reads,1);
 assert.deepEqual(workerPickerValue(saved.runtime,saved.work),{...saved.work,model:encodeModel('codex','removed')});
 assert.deepEqual(workerPickerValue('conversation',saved.work),followingWorkerModel);
});
