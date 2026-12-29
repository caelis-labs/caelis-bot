import test from 'node:test';
import assert from 'node:assert/strict';
import {changeSystemPermission} from '../frontend/src/permission-actions.ts';

test('off switch preserves requested or authorized outcomes without opening settings',async()=>{
 for(const state of ['requested','authorized']) {
  const calls=[];
  const result=await changeSystemPermission(async(method,id)=>{calls.push([method,id]);return {state};},'screenCapture',false);
  assert.deepEqual(calls,[['RequestSystemPermission','screenCapture']]);
  assert.deepEqual(result,{state}); // No optimistic local grant or immediate Settings jump.
 }
});
test('screen refusal waits for explicit navigation without replaying the request',async()=>{
 const calls=[];
 const result=await changeSystemPermission(async(method,id)=>{calls.push([method,id]);return {state:'settingsRequired'};},'screenCapture',false);
 assert.deepEqual(calls,[['RequestSystemPermission','screenCapture']]);
 assert.deepEqual(result,{state:'settingsRequired'});
});
test('terminal automation is managed by macOS and never requested by the page',async()=>{
 const calls=[];
 assert.deepEqual(await changeSystemPermission(async(...args)=>{calls.push(args);},'automation',false),{state:'settingsOpened'});
 assert.deepEqual(calls,[['OpenSystemPermissionSettings','automation']]);
});
test('pending native consent is not interrupted by settings navigation',async()=>{
 const calls=[];
 let finish;
 const pending=new Promise(resolve=>{finish=resolve;});
 const change=changeSystemPermission(async(method,id)=>{calls.push([method,id]);return pending;},'screenCapture',false);
 await Promise.resolve();
 assert.deepEqual(calls,[['RequestSystemPermission','screenCapture']]);
 finish({state:'authorized'});
 assert.deepEqual(await change,{state:'authorized'});
 assert.equal(calls.length,1);
});
test('settings navigation failure remains visible instead of claiming success',async()=>{
 const calls=[];
 await assert.rejects(changeSystemPermission(async(method,id)=>{
  calls.push([method,id]);
  if(method==='OpenSystemPermissionSettings')throw Error('settings unavailable');
  return {state:'settingsRequired'};
 },'automation',false),/settings unavailable/);
 assert.deepEqual(calls,[['OpenSystemPermissionSettings','automation']]);
});
test('on switch opens OS settings for revocation and never resets permissions',async()=>{
 for(const id of ['screenCapture','automation','notifications']) {
  const calls=[];
  const result=await changeSystemPermission(async(...args)=>{calls.push(args);},id,true);
  assert.deepEqual(calls,[['OpenSystemPermissionSettings',id]]);
  assert.deepEqual(result,{state:'settingsOpened'});
 }
});
test('native failure propagates without fallback request or system settings jump',async()=>{
 const calls=[];
 await assert.rejects(changeSystemPermission(async(...args)=>{calls.push(args);throw Error('request failed');},'screenCapture',false));
 assert.deepEqual(calls,[['RequestSystemPermission','screenCapture']]);
});
