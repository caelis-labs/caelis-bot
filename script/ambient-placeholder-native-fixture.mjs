// Loaded only by the synthetic native chat preview.
export const ambientPlaceholderFixture = String.raw`
if (previewParams.get('fixture')==='ambient-placeholder') {
 Object.assign(snapshot,{phase:'idle',currentTurn:'',canSend:true,canSteer:false,canInterrupt:false});
 snapshot.items=[
  {id:'ambient-user',kind:'user',status:'completed',text:'帮我整理明天的演示清单。',artifacts:[]},
  {id:'ambient-reply',kind:'assistant',status:'completed',text:'已把演示分成三部分：开场、实机演示和答疑。',artifacts:[]},
 ];
 const DateConstructor=window.Date, date=new DateConstructor(2025,0,28,8);
 window.Date=class extends DateConstructor {
  constructor(...args) { super(...(args.length ? args : [date])); }
 };
 const realTimeout=window.setTimeout.bind(window), realClear=window.clearTimeout.bind(window);
 const dwellTimers=new Set();
 window.setTimeout=(callback,ms,...args)=>{
  if(ms<8000||ms>12000)return realTimeout(callback,ms,...args);
  const id=realTimeout(()=>{dwellTimers.delete(id);callback(...args);},ms);
  dwellTimers.add(id);return id;
 };
 window.clearTimeout=id=>{dwellTimers.delete(id);realClear(id);};
 const editor=()=>document.querySelector('.composer-editor');
 const caption=()=>document.querySelector('.composer-placeholder')?.textContent;
 const delay=ms=>new Promise(resolve=>realTimeout(resolve,ms));
 const native=(action,detail={})=>new Promise(resolve=>{
  window.ambientNativeReply=resolve;
  window.webkit.messageHandlers.ambientPlaceholder.postMessage({action,...detail});
 });
 async function until(predicate,timeout=5000) {
  const deadline=performance.now()+timeout;
  while(!predicate()) {
   if(performance.now()>deadline) throw Error('Timed out: '+predicate);
   await delay(25);
  }
 }

 void (async()=>{
  const checks={};
  try {
   await until(()=>editor()?.contentEditable==='true');
   await until(()=>document.activeElement===editor());
   editor().blur();
   await until(()=>dwellTimers.size===1);
   const initial=caption(), started=performance.now();
   const box=editor().getBoundingClientRect(), hint=document.querySelector('.composer-placeholder').getBoundingClientRect();
   checks.alignment=JSON.stringify([box.x,box.y,box.width,box.height])===JSON.stringify([hint.x,hint.y,hint.width,hint.height]);
   checks.firstHoliday=initial==='除夕快乐，今天就少忙一点吧。';
   checks.idleCapture=await native('capture',{name:'idle'});
   await until(()=>caption()!==initial&&dwellTimers.size===1,12500);
   const elapsed=performance.now()-started, next=caption();
   checks.dwell=elapsed>=7900&&elapsed<=12300;
   await delay(260);
   checks.rotatedCapture=await native('capture',{name:'rotated'});
   checks.clicked=await native('click',{x:box.x+34,y:box.y+12});
   if(!checks.clicked)throw Error('Native preview is not the key window');
   await until(()=>document.activeElement===editor()&&dwellTimers.size===0);
   checks.focusedCapture=await native('capture',{name:'focused'});
   checks.emptySelection=editor().contains(getSelection()?.anchorNode)&&getSelection().isCollapsed&&editor().textContent==='';
   checks.typed=await native('type');
   await until(()=>editor().textContent==='a'&&!caption());
   checks.nativeInsertion=getSelection()?.anchorOffset===1;
   await until(()=>draft.text==='a');
   checks.preedit=await native('preedit');
   if(!checks.preedit)throw Error('Native first responder is missing NSTextInputClient');
   await until(()=>editor().dataset.composing==='true'&&editor().textContent==='ani');
   await delay(470);
   checks.preeditPreserved=draft.text==='a'&&!caption();
   checks.commit=await native('commit');
   await until(()=>editor().textContent==='a你'&&draft.text==='a你');
   checks.committedSelection=getSelection()?.anchorOffset===2;
   checks.draftCapture=await native('capture',{name:'draft'});
   editor().textContent='';
   editor().dispatchEvent(new InputEvent('input',{bubbles:true,inputType:'deleteContentBackward'}));
   editor().blur();
   await until(()=>dwellTimers.size===1);
   const beforeMinimize=caption();
   checks.miniaturized=await native('minimize');
   await until(()=>document.hidden&&dwellTimers.size===0);
   checks.paused=caption()===beforeMinimize;
   checks.restored=await native('restore');
   await until(()=>!document.hidden&&dwellTimers.size===1);
   checks.freshDwell=caption()===beforeMinimize;
   window.fixtureExpected={ok:Object.values(checks).every(Boolean),checks,initial,next,dwellMs:Math.round(elapsed)};
  } catch (error) {
   window.fixtureExpected={ok:false,error:String(error),checks,caption:caption(),hidden:document.hidden,timers:dwellTimers.size};
  }
 })();
}
`;
