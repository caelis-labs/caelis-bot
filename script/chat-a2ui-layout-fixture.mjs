import {readFileSync} from 'node:fs';

const names = ['telegram-connection', 'two-column-settings', 'list-detail'];
const files = Object.fromEntries(names.map(name =>
 [name, readFileSync(new URL('./fixtures/a2ui/'+name+'.a2ui', import.meta.url), 'utf8')]));

export const a2uiLayoutFixture = String.raw`
window.fixtureA2uiLayout = async mode => {
 const name = mode.startsWith('layout-telegram') ? 'telegram-connection' :
  mode === 'layout-settings' ? 'two-column-settings' : 'list-detail';
 const source = ${JSON.stringify(files)}[name];
 const id = 'fixture-a2ui-layout';
 const file = {id:'fixture-layout-file',name:name+'.a2ui',a2ui:true};
 const destination = file.name+'#sha256=fixture';
 const item = {id,turnKey:id,kind:'assistant',status:'completed',text:'['+file.name+']('+destination+')',
  links:[{destination,file}],artifacts:[]};
 const checks = [];
 const initialSendCount = sendCount;
 let submissions = 0;
 let reads = 0;
 window.fixtureAnswerDispatch = () => { submissions++; throw Error('The local example attempted a send'); };
 window.fixtureA2uiFileRead = handle => {
  if (handle !== file.id) throw Error('Unexpected artifact handle');
  reads++;
  return {text:source,truncated:false};
 };
 window.fixtureTarget = id;
 const row = () => document.querySelector('[data-message-id="'+id+'"]');
 const root = () => row()?.querySelector('.chat-a2ui-surface');
 const has = text => root()?.innerText.includes(text);
 const find = label => [...(root()?.querySelectorAll('button') ?? [])].find(el => el.textContent === label);
 const wait = async (label, condition) => {
  const deadline = performance.now() + 4500;
  while (!condition()) {
   if (performance.now() > deadline) throw Error(label);
   await new Promise(resolve => setTimeout(resolve, 20));
  }
 };
 const press = async label => {
  await wait('enabled button '+label, () => find(label) && !find(label).disabled);
  find(label).click();
 };
 const edit = (element, value) => {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(element, value);
  element.dispatchEvent(new Event('input',{bubbles:true}));
 };
 try {
  Object.assign(snapshot,{phase:'completed',currentTurn:'',canSend:true,canInterrupt:false,canSteer:false,activity:null,items:[item]});
  revision++;
  await wait('retained attachment rendered', () => root()?.querySelector('.chat-a2ui-card'));
  if (!row().querySelector('.chat-a2ui-file') || reads !== 1) throw Error('The example did not render from its retained file handle');
  if (name === 'telegram-connection') {
   const input = () => root()?.querySelector('.chat-a2ui-input');
   const connect = () => find('连接 Telegram');
   await wait('initial connection form and disabled button', () => input()?.value === '' && connect()?.disabled);
   edit(input(), 'wrong-example');
   if (!connect().disabled) throw Error('Invalid example code enabled connect');
   edit(input(), 'DEMO-CAELIS');
   await wait('sample code enabled connect', () => !connect()?.disabled);
   connect().focus();
   if (document.activeElement !== connect()) throw Error('Connect could not take keyboard focus');
   window.webkit.messageHandlers.mediaKeyboard.postMessage('enter');
   await wait('native Enter moved into verification', () => has('正在验证示例身份') && !input());
   await press('完成模拟验证');
   await wait('success with identity and actions', () => has('Telegram 已连接') && has('@caelis_example_bot') && has('示例 Bot 连接成功'));
   await press('预览模拟会话 ↗');
   await wait('local conversation preview', () => has('模拟会话 · 欢迎使用 Caelis Bot'));
   await press('断开连接');
   await wait('disconnect returns to the empty form', () => input()?.value === '' && connect()?.disabled);
   checks.push('invalid code disabled connect, native Enter verified, success and preview were local, disconnect cleared the field');
   if (mode !== 'layout-telegram-connect') {
    edit(input(), 'DEMO-CAELIS');
    await press('连接 Telegram');
    await wait('verification capture state', () => has('正在验证示例身份'));
    if (mode === 'layout-telegram-success') {
     await press('完成模拟验证');
     await wait('success capture state', () => has('示例 Bot 连接成功'));
    }
   }
  } else if (name === 'two-column-settings') {
   const box = () => root()?.querySelector('input[type=checkbox]');
   const radio = label => [...(root()?.querySelectorAll('label') ?? [])].find(el => el.textContent.trim() === label)?.control;
   await wait('initial selected panel', () => find('通知')?.getAttribute('aria-pressed') === 'true' && box()?.checked);
   box().click();
   await press('摘要');
   await wait('selected summary panel', () => find('摘要')?.getAttribute('aria-pressed') === 'true' && radio('每天')?.checked);
   radio('每周').click();
   await press('保存示例偏好');
   await wait('saved state', () => has('示例偏好已保存') && radio('每周')?.checked);
   radio('每天').click();
   await press('恢复上次保存');
   await wait('stored summary restored', () => radio('每周')?.checked && !has('示例偏好已保存'));
   await press('通知');
   await wait('previous section retained edit', () => box() && !box().checked);
   await press('摘要');
   await press('保存示例偏好');
   await wait('summary screenshot state', () => has('示例偏好已保存') && radio('每周')?.checked);
   checks.push('section selection, cross-section edits, local save and restore');
  } else {
   const image = () => root()?.querySelector('.chat-a2ui-image');
   await wait('list template and packaged image', () => find('发布清单') && has('从日常对话开始') && image()?.naturalWidth > 0);
   if (!image().src.startsWith('data:image/svg+xml')) throw Error('Packaged image was not inlined');
   await press('发布清单');
   await wait('selected item detail', () => has('检查包体') && find('发布清单')?.getAttribute('aria-pressed') === 'true');
   await press('标记为待读');
   await wait('selected mark', () => find('取消标记')?.getAttribute('aria-pressed') === 'true');
   await press('会议笔记');
   await wait('a different item has its own state', () => has('整理本周') && find('标记为待读'));
   await press('发布清单');
   await wait('mark remains after navigation', () => has('检查包体') && find('取消标记'));
   snapshot.items = [];
   revision++;
   await wait('old history row removed', () => !row());
   snapshot.items = [structuredClone(item)];
   revision++;
   await wait('history replay restores original list', () => reads === 2 && has('从日常对话开始') && find('标记为待读'));
   await press('发布清单');
   await press('标记为待读');
   await wait('list screenshot state', () => has('检查包体') && find('取消标记'));
   checks.push('related detail, selection, local mark, original file replay, packaged image');
  }
  const split = root().querySelector('[data-narrow=stack]');
  const contentWidth = root().closest('.chat-content').getBoundingClientRect().width;
  const direction = split && getComputedStyle(split).flexDirection;
  if (split && direction !== (contentWidth <= 480 ? 'column' : 'row')) throw Error('Unexpected split direction '+direction);
  const target = root().querySelector('[data-a2ui-width=compact]');
  const bounded = target?.getBoundingClientRect();
  const available = target?.parentElement.closest('.chat-a2ui-card, .chat-a2ui-column')?.getBoundingClientRect();
  if (bounded && (bounded.width > 337 || Math.abs((bounded.left+bounded.right)-(available.left+available.right)) > 2)) {
   throw Error('Compact group escaped its width or center');
  }
  if (root().scrollWidth > root().clientWidth+1 || row().scrollWidth > row().clientWidth+1) throw Error('Card overflowed its message');
  if (sendCount !== initialSendCount || submissions || snapshot.items.length !== 1 || snapshot.items[0].text !== item.text) throw Error('Local demo touched chat history or sent input');
  root().scrollIntoView({block:'nearest'});
  window.fixtureExpected = {ok:true,checks,mode,reads,viewport:innerWidth,theme:document.documentElement.dataset.mode,
   contentWidth,cardWidth:root().getBoundingClientRect().width,compactWidth:bounded?.width,direction};
 } catch (error) {window.fixtureExpected = {ok:false,error:String(error),mode,checks};}
};
`;
