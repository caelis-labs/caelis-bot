async page => {
 const assert = (condition, detail) => { if (!condition) throw new Error(detail); };
 await page.setViewportSize({width: 1680, height: 1050});
 const scroller = page.locator('.chat-scroll');
 const waiting = page.locator('.working-message [role="status"]');
 const reply = page.locator('[data-message-id="fixture-stream"] .markdown-body');
 await page.locator('[data-message-id="first-input"]').waitFor();
 await waiting.waitFor();
 const waitAtBottom = () => page.waitForFunction(() => {
  const scroll = document.querySelector('.chat-scroll');
  return scroll.hasAttribute('data-following') && Math.abs(scroll.scrollHeight-scroll.clientHeight-scroll.scrollTop)<=1 &&
   !document.querySelector('.new-messages');
 });
 await waitAtBottom();
 await page.evaluate(() => {
  const scroll = document.querySelector('.chat-scroll');
  const old = document.querySelector('[data-message-id="history-23"]');
  const frames = [];
  let tick=0;
  const sample = (label, frameTick=tick) => {
   const answer = document.querySelector('[data-message-id="fixture-stream"] .markdown-body');
   const oldRect = old.getBoundingClientRect();
   const answerRect = answer?.getBoundingClientRect();
   const dots = document.querySelector('.working-message .loading-dots');
   const frame = {label, top: scroll.scrollTop, max: scroll.scrollHeight - scroll.clientHeight, width: scroll.clientWidth,
    viewport: scroll.clientHeight, priorY: oldRect.top, priorX: oldRect.x, height: answerRect?.height ?? 0, dots: !!dots};
   const {tick:_,...last}=frames.at(-1)??{};
   const record={...frame,tick:frameTick};
   if (label || JSON.stringify({...last, label: ''}) !== JSON.stringify(frame)) frames.push(record);
   return record;
  };
  let label = 'initial';
  function record() {
   // rAF callbacks precede ResizeObserver. Measure after the browser has
   // delivered resize and layout work for this frame.
   const stage=label,frameTick=++tick;label='';
   setTimeout(()=>sample(stage,frameTick),0);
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
 for (let i=0;i<6;i++) {await settle(i);await waitAtBottom();}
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
 // Force the browser to sample an intermediate larger viewport. It clamps
 // scrollTop before the next read of the final, smaller viewport.
 const relayout = await scroller.evaluate(el => {
  const footer=el.parentElement.querySelector('footer'),height=el.clientHeight;
  const oldTop=el.scrollTop,style=footer.style.cssText;
  footer.style.display='none';
  const clamped=el.scrollTop;
  footer.style.cssText=style;
  footer.style.paddingTop='44px';
  return {oldTop,clamped,height,nextHeight:el.clientHeight};
 });
 assert(relayout.clamped<relayout.oldTop-1&&relayout.height!==relayout.nextHeight,'fixture did not cause an intermediate layout clamp');
 await waitAtBottom();
 const afterRelayout = await mark('rapid viewport relayout');
 await scroller.evaluate(el=>el.parentElement.querySelector('footer').style.removeProperty('padding-top'));
 await waitAtBottom();
 await scroller.hover({position:{x:40,y:60}});
 await page.mouse.wheel(0,-180);
 await page.waitForFunction(()=>!document.querySelector('.chat-scroll').hasAttribute('data-following'));
 await page.mouse.wheel(0,1000);
 await waitAtBottom();
 await send('next');
 await page.locator('[data-message-id="second-input"]').waitFor();
 await waiting.waitFor();
 await waitAtBottom();
 const next = await mark('new turn, before first text');
 const frames = await page.evaluate(() => window.streamEvidence.frames);
 const start = frames.findIndex(f=>f.label==='before first text');
 const end = frames.findIndex(f=>f.label==='six growing paragraphs');
 const growth = frames.slice(start+1,end+1).filter(f=>f.height>45);
 const reversals = growth.slice(1).filter((f,i)=>f.top<growth[i].top-1 || f.priorY>growth[i].priorY+1 || Math.abs(f.priorX-growth[i].priorX)>1);
 const intermediateGap = growth.filter(f=>Math.abs(f.top-f.max)>1);
 // An asynchronous DOM commit can land between rAF and ResizeObserver in
 // WebKit. Count gaps that persist across rendering updates.
 const sustainedGap=growth.filter((f,i)=>Math.abs(f.top-f.max)>1&&
  (!growth[i+1]||growth[i+1].tick>f.tick+1||Math.abs(growth[i+1].top-growth[i+1].max)>1));
 const evidence = {userAgent:await page.evaluate(()=>navigator.userAgent),initial,bottom,up,afterUp,resumed,slightUp,afterSlightUp,itemComplete,turnComplete,relayout,afterRelayout,next,reversals,intermediateGap,sustainedGap,frames};
 await page.evaluate(value=>{window.chatLayoutEvidence=value;},evidence);
 await page.screenshot({path:new URL(page.url()).searchParams.get('verify')==='baseline'
  ?'.cache/evidence/chat-baseline.png':'.cache/evidence/chat-fixed.png'});
 if(new URL(page.url()).searchParams.get('verify')==='baseline')return;
 assert(initial.dots&&next.dots,'first response waiting must be present for each turn');
 assert(bottom.height>=120&&bottom.top>initial.top,'bottom follows natural multiline growth');
 assert(!reversals.length&&!sustainedGap.length,'settled stream geometry reversed or lost the bottom');
 assert(Math.abs(up.priorY-afterUp.priorY)<=1&&up.viewport===afterUp.viewport,'reading position or viewport moved during the stream');
 assert(Math.abs(resumed.top-resumed.max)<=1,'return to new messages must follow bottom');
 assert(Math.abs(slightUp.priorY-afterSlightUp.priorY)<=1,'small upward scroll was overridden by the next stream update');
 const finalFrames=frames.slice(frames.findIndex(f=>f.label==='final return to bottom'),frames.findIndex(f=>f.label==='turn complete')+1);
 assert(finalFrames.every(f=>!f.dots),'waiting dots returned during completion');
}
