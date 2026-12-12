import {test} from 'node:test';
import assert from 'node:assert/strict';
import {nativeCall} from '../frontend/src/native-call.ts';

for(const [method,deadline] of [['PetSnapshotUpdate',5_000],['Submit',40_000]]) {
 test(`a never-returning ${method} expires once at ${deadline}ms without replay`,async t=>{
  t.mock.timers.enable({apis:['setTimeout']});
  let calls=0,outcome;
  nativeCall('backend',method,()=>{calls++;return new Promise(()=>{});}).then(
   ()=>{outcome='resolved';},error=>{outcome=error;},
  );
  t.mock.timers.tick(deadline-1);await new Promise(resolve=>setImmediate(resolve));
  assert.equal(outcome,undefined);assert.equal(calls,1);
  t.mock.timers.tick(1);await new Promise(resolve=>setImmediate(resolve));
  assert.ok(outcome instanceof Error);assert.match(outcome.message,/not been confirmed/);
  t.mock.timers.tick(60_000);await new Promise(resolve=>setImmediate(resolve));
  assert.equal(calls,1);
 });
}

test('a human-driven picker survives the RPC deadline and returns its original selection once',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 let finish,calls=0,settled=false;
 const selection=[{id:'original-selected-file'}];
 const pending=nativeCall('desktop','PickFiles',()=>{calls++;return new Promise(resolve=>finish=resolve);});
 pending.then(()=>settled=true);
 t.mock.timers.tick(120_000);await Promise.resolve();
 assert.equal(settled,false);assert.equal(calls,1);
 finish(selection);assert.equal(await pending,selection);assert.equal(calls,1);
});
test('delayed picker cancellation keeps its native result without reopening the chooser',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 let finish,calls=0;
 const pending=nativeCall('desktop','PickFiles',()=>{calls++;return new Promise(resolve=>finish=resolve);});
 t.mock.timers.tick(60_000);finish([]);
 assert.deepEqual(await pending,[]);assert.equal(calls,1);
});

for(const method of ['SaveArtifactAs','SaveLocalChatFileAs','SaveChatImageAs','SaveScreenImageAs','ExportWindowsCapture']){
 test(`${method} keeps the original save dialog alive beyond the effect deadline`,async t=>{
  t.mock.timers.enable({apis:['setTimeout']});
  let finish,calls=0;
  const args=method==='ExportWindowsCapture'?[{id:'owned-capture',action:'save'}]:['owned-file'];
  const pending=nativeCall('desktop',method,()=>{calls++;return new Promise(resolve=>finish=resolve);},args);
  t.mock.timers.tick(120_000);
  finish(undefined);await pending;assert.equal(calls,1);
 });
}

test('capture send remains bounded and never repeats an unknown submission',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 let calls=0,finish;
 const pending=nativeCall('desktop','ExportWindowsCapture',()=>{calls++;return new Promise(resolve=>finish=resolve);},[{id:'owned-capture',action:'send'}]);
 const rejection=assert.rejects(pending,/not been confirmed/);
 t.mock.timers.tick(40_000);await rejection;
 finish(undefined);await Promise.resolve();assert.equal(calls,1);
});
test('other host effects remain bounded and an unknown outcome is never replayed',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 let calls=0,finish;
 const pending=nativeCall('backend','Submit',()=>{calls++;return new Promise(resolve=>finish=resolve);});
 const rejection=assert.rejects(pending,/not been confirmed/);
 t.mock.timers.tick(40_000);await rejection;
 finish('late result');await Promise.resolve();assert.equal(calls,1);
});
test('preview reads retain the bounded read deadline',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const pending=nativeCall('desktop','DraftImagePreview',()=>new Promise(()=>{}));
 const rejection=assert.rejects(pending,/not been confirmed/);
 t.mock.timers.tick(5_000);await rejection;
});

test('runtime installation waits for its original cancellable native result beyond 40 seconds',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 let finish,calls=0,settled=false;
 const pending=nativeCall('backend','ApplySetup',()=>{calls++;return new Promise(resolve=>finish=resolve)});
 pending.then(()=>settled=true);
 t.mock.timers.tick(120_000);await Promise.resolve();
 assert.equal(settled,false);assert.equal(calls,1);
 finish({state:'models'});assert.deepEqual(await pending,{state:'models'});assert.equal(calls,1);
});

for(const method of ['WindowsCaptureDocument','WindowsCaptureReady']){
 test(`${method} has a bounded preparation deadline without assuming it did not execute`,async t=>{
  t.mock.timers.enable({apis:['setTimeout']});let calls=0,finish;
  const pending=nativeCall('desktop',method,()=>{calls++;return new Promise(resolve=>finish=resolve);},['original',7]);
  const rejected=assert.rejects(pending,/not been confirmed/);t.mock.timers.tick(3000);await rejected;
  finish();await Promise.resolve();assert.equal(calls,1);
 });
}
