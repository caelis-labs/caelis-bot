import assert from 'node:assert/strict';
import test from 'node:test';
import {preserveTaskOrder} from '../frontend/src/windows-task-order.ts';
import {taskCardAtPoint, taskCardFrames} from '../frontend/src/windows-task-layout.ts';

test('hover keeps card order while accepting status, removals and new cards', () => {
  const previous = [{id:'a',status:'running'}, {id:'b',status:'running'}, {id:'removed',status:'completed'}];
  const incoming = [{id:'b',status:'approval'}, {id:'new',status:'running'}, {id:'a',status:'completed'}];
  assert.deepEqual(preserveTaskOrder(previous,incoming,true), [incoming[2],incoming[0],incoming[1]]);
  assert.deepEqual(preserveTaskOrder(previous,incoming,false), incoming);
  assert.equal(previous[0].status,'running');
});

test('spaced columns show separate pill shapes with transparent gaps',()=>{
 const layout={width:248,height:120,reverse:false};
 const frames=taskCardFrames(layout,3);
 assert.deepEqual(frames.map(f=>f.top),[0,42,84]);
 assert.equal(taskCardAtPoint(layout,frames,124,39,0),-1);
 assert.equal(taskCardAtPoint(layout,frames,1,1,0),-1);
 assert.equal(taskCardAtPoint(layout,frames,124,60,0),1);
});

test('column centers stay ordered when the work area caps stack height',()=>{
 for(const reverse of [true,false]) {
  const layout={width:248,height:360,reverse};
  for(const count of [11,20,500]) {
   const frames=taskCardFrames(layout,count);
   for(const [i,f] of frames.entries()) {
    assert.ok(f.top>=0&&f.top+f.height<=360+1e-10);
    if(i)assert.ok(reverse ? f.top<frames[i-1].top : f.top>frames[i-1].top);
   }
   let focused=0;
   for(const indices of [frames.keys(),[...frames.keys()].reverse(),frames.keys()]) {
    for(const i of indices) {
     focused=taskCardAtPoint(layout,frames,124,frames[i].top+18,focused);
     assert.equal(focused,i);
    }
   }
  }
 }
});

test('small midpoint movements retain a visible and clickable middle pill in both directions',()=>{
 for(const reverse of [true,false]) {
  const layout={width:248,height:360,reverse};
  const frames=taskCardFrames(layout,20);
  const midpoint=(frames[9].top+frames[10].top)/2+18;
  for(const previous of [9,10]) {
   for(const delta of [-0.5,0.5,-0.5,0.5]) {
    assert.equal(taskCardAtPoint(layout,frames,124,midpoint+delta,previous),previous);
   }
  }
 }
});
