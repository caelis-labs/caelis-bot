import {test} from 'node:test';
import assert from 'node:assert/strict';
import {questionStatusKey,questionCopy,optionWords} from '../frontend/src/question-presentation.ts';
test('closed states have distinct labels instead of unknown delivery',()=>{
 for(const [state,key]of [['answered','questionAnswered'],['dismissed','questionDismissed'],['expired','questionExpired'],['superseded','questionSuperseded'],['unknown','questionUnknown'],['dispatching','decisionSubmitting']])assert.equal(questionStatusKey(state),'chat.'+key);
});

test('legacy question typography preserves every character and Chinese words',()=>{
 const original='新版 Bot 视频中的真实对话需要可用的演示模型连接。你希望如何提供？会先继续准备素材和录制无需登录的流程，无需在这里发送密码或 API Key。';
 const copy=questionCopy(original);
 assert.equal(copy.title+copy.context,original);
 for(const option of ['我在隔离演示 Bot 中手动登录或配置模型','使用已有独立演示 Runtime，我提供位置','暂不配置，先完成无需登录的片段']) {
  const words=optionWords(option,'zh-CN');assert.equal(words.join(''),option);
  if(option.endsWith('模型'))assert.equal(words.at(-1),'模型');
  if(option.endsWith('位置'))assert.equal(words.at(-1),'位置');
 }
});

import {ChatScroll} from '../frontend/src/chat-scroll.ts';
test('pending question keeps first source and close at reading start after layout',()=>{
 const viewport={scrollTop:0,scrollHeight:1000,clientHeight:400};
 const scroll=new ChatScroll(viewport,()=>200);
 scroll.latest(true);assert.equal(viewport.scrollTop,200);
 viewport.clientHeight=300;scroll.layout();assert.equal(viewport.scrollTop,200);
 viewport.scrollTop=280;assert.equal(scroll.scrolled(),false);
 scroll.layout();assert.equal(viewport.scrollTop,280);
 viewport.scrollTop=700;assert.equal(scroll.scrolled(),true,'the physical bottom also resumes following');
 viewport.scrollHeight=1020;scroll.layout();assert.equal(viewport.scrollTop,720);
 viewport.scrollHeight=1000;
 scroll.latest();assert.equal(viewport.scrollTop,700);
 const normal=new ChatScroll(viewport);normal.latest();assert.equal(viewport.scrollTop,700);
});

test('small user scroll detaches and retains its position through streamed resizes',()=>{
 const viewport={scrollTop:0,scrollHeight:1000,clientHeight:400};
 const scroll=new ChatScroll(viewport);
 scroll.latest();assert.equal(viewport.scrollTop,600);
 viewport.scrollTop=578;assert.equal(scroll.scrolled(),false);
 viewport.scrollHeight=1020;scroll.layout();assert.equal(viewport.scrollTop,578);
 viewport.scrollHeight=1040;scroll.layout();assert.equal(viewport.scrollTop,578);
 viewport.scrollTop=640;assert.equal(scroll.scrolled(),true);
 viewport.scrollHeight=1060;scroll.layout();assert.equal(viewport.scrollTop,660);
 viewport.scrollHeight=1040;viewport.scrollTop=640;scroll.layout();
 assert.equal(scroll.following,true,'browser clamp on shrink is not a manual scroll');
});

test('a browser offset reset during relayout does not abandon the current reply',()=>{
 const viewport={scrollTop:0,scrollHeight:1000,clientHeight:400};
 const scroll=new ChatScroll(viewport);
 scroll.latest();assert.equal(viewport.scrollTop,600);
 // Intermediate growth of the viewport clamped the offset before the
 // observer sampled the final layout with a smaller viewport.
 viewport.scrollTop=520;viewport.clientHeight=350;
 assert.equal(scroll.scrolled(),true);
 scroll.layout();
 assert.equal(viewport.scrollTop,650);
});

test('same-height commit clamp and stale async scroll rollback keep following until user input',()=>{
 const listeners=new Map();
 const frames=[];
 const priorRAF=globalThis.requestAnimationFrame,priorCAF=globalThis.cancelAnimationFrame;
 let nextID=1;
 globalThis.requestAnimationFrame=cb=>{const id=nextID++;frames.push({id,cb});return id;};
 globalThis.cancelAnimationFrame=id=>{const i=frames.findIndex(f=>f.id===id);if(i>=0)frames.splice(i,1);};
 const flushFrame=()=>{const batch=frames.splice(0);for(const entry of batch)entry.cb(0);};
 try {
  const viewport={
   scrollTop:0,scrollHeight:1000,clientHeight:400,
   addEventListener(type,fn){listeners.set(type,fn);},
  };
  const scroll=new ChatScroll(viewport);
  const stop=scroll.watchInput();
  try {
   scroll.latest();assert.equal(viewport.scrollTop,600);
   // Transient DOM shrink+regrow during React commit clamps scrollTop while
   // final height and viewport match the previous layout.
   viewport.scrollTop=514;
   scroll.layout();
   assert.equal(scroll.following,true,'same-height commit clamp must not detach following');
   assert.equal(viewport.scrollTop,600,'layout must restore pinned bottom');

   // Growth followed by a 1-frame stale WebKit async scroll rollback back to old scrollTop.
   viewport.scrollHeight=1080;
   scroll.layout();
   assert.equal(viewport.scrollTop,680);
   viewport.scrollTop=600;
   assert.equal(scroll.scrolled(),true,'stale compositor scroll rollback must not detach');
   assert.equal(viewport.scrollTop,680,'stale rollback must re-pin to bottom');

   // Genuine user wheel input immediately clears the layout guard and detaches.
   listeners.get('wheel')({type:'wheel',ctrlKey:false,deltaY:-40});
   viewport.scrollTop=640;
   assert.equal(scroll.scrolled(),false,'user wheel input must detach immediately');
   viewport.scrollHeight=1160;
   scroll.layout();
   assert.equal(viewport.scrollTop,640,'reading position stays stable during growth');

   // Returning to latest resumes following subsequent growth.
   scroll.latest();
   assert.equal(scroll.following,true);
   assert.equal(viewport.scrollTop,760);
   flushFrame();flushFrame();
   // After the layout guard expires, direct scrollTop changes still detach.
   viewport.scrollTop=500;
   assert.equal(scroll.scrolled(),false);
  } finally {
   stop();
  }
 } finally {
  globalThis.requestAnimationFrame=priorRAF;
  globalThis.cancelAnimationFrame=priorCAF;
 }
});

import {visibleQuestionMessages,questionIdentity} from '../frontend/src/question-presentation.ts';
const card=(shortId,state='')=>({shortId,binding:'original-'+shortId,title:'Original '+shortId,options:[],state});
const item=cards=>({id:'questions',kind:'assistant',text:'generated question fallback',artifacts:[],questionCards:cards});
test('answered cards leave no row or fallback, while real conversation messages remain unchanged',()=>{
 const user={id:'actual-answer',kind:'user',text:'Use my isolated connection',artifacts:[]};
 const assistant={id:'actual-reply',kind:'assistant',text:'I will use that connection.',artifacts:[]};
 const answered=item([card('Q1','answered'),card('Q2','accepted')]);
 const input=[user,answered,assistant],before=structuredClone(input);
 assert.deepEqual(visibleQuestionMessages(input),[user,assistant]);
 assert.deepEqual(input,before,'display filtering must not delete authoritative terminal cards');
 assert.equal(visibleQuestionMessages(input)[0],user,'no duplicate or synthesized answer message');
 assert.deepEqual(visibleQuestionMessages(JSON.parse(JSON.stringify(input))),[user,assistant],'fresh history uses durable states');
});
test('answering one field preserves pending, unknown and closed siblings',()=>{
 const siblings=[card('Q2'),card('Q3','unknown'),card('Q4','dismissed'),card('Q5','expired')];
 assert.deepEqual(visibleQuestionMessages([item([card('Q1','answered'),...siblings])])[0].questionCards,siblings);
});
test('accepted response hides immediately during stale refresh but does not hide a reused question number',()=>{
 const answered=card('Q1'),acknowledged=new Set([questionIdentity(answered)]);
 assert.deepEqual(visibleQuestionMessages([item([answered])],acknowledged),[]);
 const replacement={...answered,binding:'new-generation'};
 assert.deepEqual(visibleQuestionMessages([item([replacement])],acknowledged),[item([replacement])]);
});
test('artifacts on a fully answered item survive without synthetic question text',()=>{
 const withArtifact={...item([card('Q1','answered')]),artifacts:[{id:'real-file'}]};
 const visible=visibleQuestionMessages([withArtifact]);
 assert.deepEqual(visible,[{...withArtifact,text:'',questionCards:[]}]);
});

import {interactionQueue} from '../frontend/src/interaction-queue.ts';
test('one original live request per binding, with terminal and uncertain observations taking precedence',()=>{
 const pending={id:'native-one',status:'pending'};
 const latest={id:'other',status:'pending'};
 const unknown={...latest,status:'unknown'};
 const expired={...card('Q1'),expiresAt:2};
 const next={...expired,binding:'new-original',expiresAt:4};
 const closed=card('Q2','superseded');
 const question=card('Q3','unknown');
 assert.deepEqual(interactionQueue([pending,latest,unknown,{...pending,status:'revoked'},pending],[expired,next,closed,card('Q2'),question,card('Q3')],3_000),
  [{key:'approval:other',approval:unknown},{key:'question:'+questionIdentity(next),question:next},{key:'question:'+questionIdentity(question),question}]);
});

test('historic unknown approval and answered question cannot reopen from stale duplicate observations',()=>{
 const pending={id:'original-acp',status:'pending'};
 const historical={...pending,status:'unknown',historyOnly:true};
 const question=card('Q1');
 const answered={...question,state:'answered'};
 const next={...question,binding:'new-original-binding'};
 assert.deepEqual(interactionQueue([pending,historical,pending],[question,answered,question,next]),
  [{key:'question:'+questionIdentity(next),question:next}]);
});

test('expired unknown Q16/Q17 leave both badge and queue while live requests remain discoverable',()=>{
 const q16={...card('Q16','unknown'),title:'',expiresAt:1,reason:'deadline'};
 const q17={...card('Q17','unknown'),title:'',expiresAt:2};
 const q18={...card('Q18','unknown'),expiresAt:4};
 const pending=card('Q19');
 const approval={id:'original-pending-approval',status:'pending'};
 const observed=interactionQueue([approval],[q16,q17,q18,pending,q17],3_000);
 assert.deepEqual(observed.map(entry=>entry.approval?.id??entry.question.shortId),[approval.id,'Q18','Q19']);
 assert.deepEqual(visibleQuestionMessages([item([q16,q17])])[0].questionCards,[q16,q17]);
 assert.equal(interactionQueue([],JSON.parse(JSON.stringify([q16,q17])),3_000).length,0);
});
