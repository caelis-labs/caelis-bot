async page => {
 const assert = (condition, detail) => { if (!condition) throw new Error(detail); };
 await page.setViewportSize({width: 1680, height: 1050});
 const scroller = page.locator('.chat-scroll');
 const waiting = page.locator('.working-message [role="status"]');
 const reply = page.locator('[data-message-id="fixture-stream"] .markdown-body');
 await page.locator('[data-message-id="first-input"]').waitFor();
 await waiting.waitFor();
 await page.evaluate(() => {
  const scroll = document.querySelector('.chat-scroll');
  const old = document.querySelector('[data-message-id="history-23"]');
  const frames = [];
  const sample = (label) => {
   const answer = document.querySelector('[data-message-id="fixture-stream"] .markdown-body');
   const oldRect = old.getBoundingClientRect();
   const answerRect = answer?.getBoundingClientRect();
   const dots = document.querySelector('.working-message .loading-dots');
   const frame = {label, top: scroll.scrollTop, max: scroll.scrollHeight - scroll.clientHeight, width: scroll.clientWidth,
    viewport: scroll.clientHeight, priorY: oldRect.top, priorX: oldRect.x, height: answerRect?.height ?? 0, dots: !!dots};
   if (label || JSON.stringify({...frames.at(-1), label: ''}) !== JSON.stringify(frame)) frames.push(frame);
   return frame;
  };
  let label = 'initial';
  function record() {
   // rAF callbacks precede ResizeObserver. Measure after the browser has
   // delivered resize and layout work for this frame.
   const stage=label;label='';
   setTimeout(()=>sample(stage),0);
   requestAnimationFrame(record);
  }
  window.streamEvidence = {frames, sample, mark: value => {label=value;}};
  requestAnimationFrame(record);
 });
 const mark = name => page.evaluate(value => window.streamEvidence.sample(value),name);
 const send = (stage, text) => page.evaluate(([s,t]) => window.fixtureStreamFrame(s,t),[stage,text]);
 let text = '';
 const settle = async index => {
  const chunk = ('Natural word wrap tracks the previous bubbles as the reply grows. '.repeat(6)+' frame-'+index).trim();
  text += (text ? '\n\n' : '') + chunk;
  await send('text', text);
  await reply.getByText('frame-'+index,{exact:false}).waitFor();
 };
 const initial = await mark('before first text');
 for (let i=0;i<6;i++) await settle(i);
 const bottom = await mark('six growing paragraphs');
 await scroller.hover({position:{x:40,y:60}});
 await page.mouse.wheel(0,-420);
 await page.waitForFunction(() => {
  const e = document.querySelector('.chat-scroll');
  return e.scrollHeight-e.clientHeight-e.scrollTop>200;
 });
 const up = await mark('user scrolled up');
 for (let i=6;i<10;i++) await settle(i);
 const afterUp = await mark('stream continued while reading');
 await page.locator('.new-messages').click();
 const resumed = await mark('returned to current message');
 await scroller.hover({position:{x:40,y:60}});
 await page.mouse.wheel(0,-24);
 await page.waitForFunction(() => {
  const e=document.querySelector('.chat-scroll');
  return e.scrollHeight-e.clientHeight-e.scrollTop>=20;
 });
 const slightUp = await mark('small user scroll');
 await settle(10);
 const afterSlightUp = await mark('stream after small scroll');
 if(await page.locator('.new-messages').count())await page.locator('.new-messages').click();
 await mark('final return to bottom');
 await send('item-complete',text);
 // Capture more than one snapshot poll while the item is complete and its Turn is still working.
 await page.evaluate(() => window.streamEvidence.mark('item complete while turn still working'));
 await page.waitForTimeout(1100);
 const itemComplete = await mark('item complete');
 await send('turn-complete');
 await waiting.waitFor({state:'detached'});
 const turnComplete = await mark('turn complete');
 await send('next');
 await page.locator('[data-message-id="second-input"]').waitFor();
 await waiting.waitFor();
 const next = await mark('new turn, before first text');
 const frames = await page.evaluate(() => window.streamEvidence.frames);
 const start = frames.findIndex(f=>f.label==='before first text');
 const end = frames.findIndex(f=>f.label==='six growing paragraphs');
 const growth = frames.slice(start+1,end+1).filter(f=>f.height>45);
 const reversals = growth.slice(1).filter((f,i)=>f.top<growth[i].top-1 || f.priorY>growth[i].priorY+1 || Math.abs(f.priorX-growth[i].priorX)>1);
 const intermediateGap = growth.filter(f=>Math.abs(f.top-f.max)>1);
 const evidence = {userAgent:await page.evaluate(()=>navigator.userAgent),initial,bottom,up,afterUp,resumed,slightUp,afterSlightUp,itemComplete,turnComplete,next,reversals,intermediateGap,frames};
 await page.evaluate(value=>{window.chatLayoutEvidence=value;},evidence);
 await page.screenshot({path:new URL(page.url()).searchParams.get('verify')==='baseline'
  ?'.cache/evidence/chat-baseline.png':'.cache/evidence/chat-fixed.png'});
 if(new URL(page.url()).searchParams.get('verify')==='baseline')return;
 assert(initial.dots&&next.dots,'first response waiting must be present for each turn');
 assert(bottom.height>=120&&bottom.top>initial.top,'bottom follows natural multiline growth');
 assert(!reversals.length&&!intermediateGap.length,'settled stream geometry reversed or lost the bottom');
 assert(Math.abs(up.priorY-afterUp.priorY)<=1&&up.viewport===afterUp.viewport,'reading position or viewport moved during the stream');
 assert(Math.abs(resumed.top-resumed.max)<=1,'return to new messages must follow bottom');
 assert(Math.abs(slightUp.priorY-afterSlightUp.priorY)<=1,'small upward scroll was overridden by the next stream update');
 const finalFrames=frames.slice(frames.findIndex(f=>f.label==='final return to bottom'),frames.findIndex(f=>f.label==='turn complete')+1);
 assert(finalFrames.every(f=>!f.dots),'waiting dots returned during completion');
}
