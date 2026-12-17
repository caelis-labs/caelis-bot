import test from 'node:test';
import {workerActivityTime} from '../frontend/src/worker-title.ts';
import assert from 'node:assert/strict';
import {addWorkerTab,closeWorkerTab,initialWorkerTabs,moveWorkerTab,restoreWorkerTabs,selectWorkerTab} from '../frontend/src/worker-tabs.ts';

test('bulk close targets stable IDs in the current visual order, including distinct lists',()=>{
 const original=addWorkerTab(addWorkerTab(addWorkerTab(initialWorkerTabs('a')),'b'));
 const [a,list,b,last]=original.tabs;
 const moved=moveWorkerTab(original,b.id,0);
 assert.deepEqual(moved.tabs,[b,a,list,last]);
 assert.equal(moved.active,last);
 assert.deepEqual(original.tabs,[a,list,b,last]);
 const before=closeWorkerTab(moved,list.id,'right');
 assert.deepEqual(before.tabs,[b,a,list]);
 assert.equal(before.active,list);
 assert.equal(closeWorkerTab(selectWorkerTab(moved,b.id),a.id,'right').active,b);
 const only=closeWorkerTab(moved,list.id,'others');
 assert.deepEqual(only.tabs,[list]);
 assert.equal(only.active,list);
 assert.equal(closeWorkerTab(only,list.id,'others'),only);
 assert.equal(closeWorkerTab(only,list.id,'right'),only);
 assert.equal(closeWorkerTab(only,last.id,'others'),only);
 assert.equal(addWorkerTab(only).active.id,original.nextID);
});

test('desktop restore validates every saved task and preserves the selected list through filtering',()=>{
 const order=['missing','b','','a','b',''];
 const tasks=[{id:'a'},{id:'b'}];
 const restored=restoreWorkerTabs({order,index:5},tasks,3);
 assert.deepEqual(restored.tabs.map(tab=>tab.task),['b',undefined,'a',undefined]);
 assert.equal(restored.active,restored.tabs[3]);
 assert.deepEqual(restored.tabs.map(tab=>tab.id),[3,4,5,6]);
 const missing=restoreWorkerTabs({order:['missing','b'],index:0},tasks,0);
 assert.equal(missing.active.task,undefined);
 assert.deepEqual(missing.tabs.map(tab=>tab.task),['b',undefined]);
});

test('Worker cards use local calendar boundaries, including yesterday across New Year',()=>{
 const now=new Date(2026,0,1,0,3);
 const label=(at,locale='zh-CN')=>workerActivityTime(at.getTime(),locale,now);
 const last=new Date(2025,11,31,15,44,7);
 assert.equal(label(now).short,'00:03');
 assert.equal(label(last).short,'昨天 15:44');
 assert.equal(label(last,'en').short,'Yesterday 15:44');
 assert.equal(label(new Date(2025,11,15,15,44)).short,'2025/12/15');
 assert.equal(label(new Date(2025,11,15,15,44),'en').short,'2025/12/15');
 assert.match(label(last).full,/2025.*12.*31.*15:44:07.*GMT/);
 assert.match(label(last,'en').full,/Dec 31, 2025.*15:44:07.*GMT/);
 assert.equal(workerActivityTime(NaN,'en'),undefined);
});

test('Worker cards omit seconds from compact time and retain local month and day',()=>{
 const now=new Date(2026,11,17,15,44,59);
 const day=new Date(2026,11,15,15,44,59);
 for(const locale of ['en','zh-CN']){
  assert.equal(workerActivityTime(now.getTime(),locale,now).short,'15:44');
  assert.equal(workerActivityTime(day.getTime(),locale,now).short,locale==='en'?'Dec 15 15:44':'12月15日 15:44');
  const night=new Date(2026,2,8,0,1);
  assert.equal(workerActivityTime(night.getTime(),locale,new Date(2026,2,9,23,59)).short,locale==='en'?'Yesterday 00:01':'昨天 00:01');
 }
});

test('a saved unbound start cannot reopen a conversation after upgrade',()=>{
 const saved={order:['unbound'],index:0};
 const restored=restoreWorkerTabs(saved,[],1);
 assert.deepEqual(restored.tabs.map(tab=>tab.task),[undefined]);
 assert.equal(restored.active,restored.tabs[0]);
});
