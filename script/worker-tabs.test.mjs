import test from 'node:test';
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
