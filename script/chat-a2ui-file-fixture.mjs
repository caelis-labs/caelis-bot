import {readFileSync} from 'node:fs';

const source = readFileSync(process.env.BOT_PREVIEW_A2UI_INPUT ??
 new URL('./fixtures/a2ui/calculator.a2ui', import.meta.url), 'utf8');

export const a2uiFileFixture = String.raw`
window.fixtureA2uiFile = async () => {
 const id = 'fixture-a2ui-file-reply';
 const file = {id:'fixture-checked-file',name:'Calculator.a2ui',a2ui:true};
 const destination = 'Calculator.a2ui#sha256=fixture';
 const retained = ${JSON.stringify(source)};
 const reads = [], checks = [];
 window.fixtureTarget = id;
 window.fixtureA2uiFileRead = handle => {
  if (handle !== file.id) throw Error('Unexpected attachment reference');
  reads.push(handle);
  return {text:retained,truncated:false};
 };
 const item = {id,turnKey:id,kind:'assistant',status:'completed',
  text:'计算器\n\n[Calculator]('+destination+')\n\n在卡片内试算。',
  links:[{destination,file}],artifacts:[]};
 const wait = async (label, condition) => {
  const deadline = performance.now()+5000;
  while (!condition()) {
   if (performance.now()>deadline) throw Error(label);
   await new Promise(resolve=>setTimeout(resolve,20));
  }
 };
 const row = () => document.querySelector('[data-message-id="'+id+'"]');
 const root = () => row()?.querySelector('.chat-a2ui-surface:not([hidden])');
 const button = key => [...(root()?.querySelectorAll('.chat-a2ui-button') ?? [])].find(el=>el.textContent===key);
 const text = () => root()?.innerText.replace(/\s+/g,'') ?? '';
 const result = () => root()?.querySelector('.chat-a2ui-title')?.textContent;
 const press = async keys => {
  for (const key of keys) {
   await wait('Enabled key '+key, () => button(key) && !button(key).disabled);
   button(key).click();
   await new Promise(requestAnimationFrame);
  }
 };
 try {
  Object.assign(snapshot,{items:[item],phase:'completed',currentTurn:'',canInterrupt:false,canSend:true,activity:null});
  revision++;
  await wait('render retained calculator', () => result()==='0');
  const slot = row().querySelector('.chat-a2ui-file');
  if (slot.previousElementSibling?.textContent!=='计算器' || slot.nextElementSibling?.textContent!=='在卡片内试算。') {
   throw Error('File was not rendered at its link paragraph');
  }
  await press(['8','×']);
  await wait('pending formula and selected operator', () => text().includes('8×') && button('×').getAttribute('aria-pressed')==='true');
  await press(['9','=']);
  await wait('render full formula and result', () => text().includes('8×9') && result()==='72');
  await press(['÷','2','+','3','=']);
  await wait('chained result 39', () => result()==='39' && text().includes('36+3'));
  await press(['AC','.','5']);
  await wait('fractional input', () => result()==='0.5');
  checks.push('retained link is in the original paragraph; 8×9=72, ÷2+3=39, AC then .5');
  window.fixtureVisibility=undefined;
  window.webkit.messageHandlers.historyLifecycle.postMessage('hide-and-reopen');
  await wait('native window reopens with reset state', () => window.fixtureVisibility?.visible &&
   window.fixtureVisibility.hidden && window.fixtureVisibility.released && result()==='0');
  snapshot.items=[]; revision++;
  await wait('history cleared for replay', () => !row());
  snapshot.items=[structuredClone(item)]; revision++;
  await wait('same retained file reloaded', () => result()==='0' && reads.length>=2);
  await press(['8','×','9','=']);
  await wait('historical calculator can still run', () => text().includes('8×9') && result()==='72');
  checks.push('native history hide/reopen resets state; replay fetches the original handle and runs');
  const box = key => button(key).getBoundingClientRect();
  const widths = ['7','8','9','×'].map(key=>box(key).width);
  const equalWidths = Math.max(...widths)-Math.min(...widths)<1;
  const spans = box('0').width>box('1').width*1.8 && box('0').right<box('.').left;
  const aligned = Math.abs(box('7').top-box('×').top)<1 && Math.abs(box('0').top-box('=').top)<1;
  if (!equalWidths || !spans || !aligned || root().scrollWidth>root().clientWidth+1 || row().scrollWidth>row().clientWidth+1) {
   throw Error('Grid size or alignment differed: '+JSON.stringify({widths,spans,aligned,zero:box('0').width}));
  }
  root().scrollIntoView({block:'nearest'});
  window.fixtureExpected={ok:true,checks,viewport:innerWidth,theme:document.documentElement.dataset.mode,
   widths,zero:box('0').width,accent:getComputedStyle(button('×')).backgroundColor,reads:reads.length};
 } catch (error) {window.fixtureExpected={ok:false,error:String(error),checks};}
};
`;
