// Runs in the built History with the synthetic bridge from the scroll fixture.
export async function exerciseRecovery({source, fragment}, surface) {
 const {snapshot} = window.fixture;
 const wrap = body => `<a2ui>\n${body}\n</a2ui>`;
 const destination = 'library.a2ui' + fragment;
 const link = '[资料库](' + destination + ')';
 const row = () => document.querySelector('[data-message-id=quiet] .markdown-body');
 const query = selector => row()?.querySelector(selector);
 const count = selector => row()?.querySelectorAll(selector).length;
 const frame = () => new Promise(requestAnimationFrame);
 async function wait(label, ready) {
  const end = performance.now() + 6000;
  while (!ready()) {
   if (performance.now() > end) throw Error(surface + ' ' + label + ' ' + row()?.innerText + ' slots=' + count('.chat-a2ui-slot'));
   await frame();
  }
 }
 const emit = () => { snapshot.revision++; window.dispatchEvent(new Event('conversation-reset')); };
 function show(text, id, status = 'completed') {
  const links = id === undefined ? [] : [{destination,file:{id,name:'library.a2ui',a2ui:true}}];
  snapshot.items = [{kind:'assistant',id:'quiet',turnKey:'sample',status,text,links,artifacts:[]}];
  snapshot.currentTurn = status === 'inProgress' ? 'sample' : '';
  snapshot.phase = snapshot.currentTurn ? 'working' : 'completed';
  emit();
 }
 const bridge = window.fixtureCall;
 let preview, reads = 0;
 window.fixtureCall = (method,args) => {
  if (method !== 'PreviewArtifact') return bridge(method,args);
  reads++;
  return preview();
 };
 const verify = expected => {
  const actual = row().textContent.replace(/\s+/g,'');
  if (actual !== expected || query('.chat-a2ui-source,details,.chat-a2ui-failure,.chat-a2ui-slot,.chat-a2ui-file,button,a,input'))
   throw Error('Unexpected fallback: ' + actual);
 };
 for (const [index,tail] of ['<a2ui>\nroot = Text("unfinished")',link.slice(0,-6),link].entries()) {
  const prefix = '接收中'+index;
  show(prefix+'\n\n'+tail,'stream','inProgress');
  await wait('stream',()=>row()?.textContent.includes(prefix));
  await frame();
  verify(prefix);
 }
 if (reads) throw Error('Stream opened a file');
 for (const [index,id] of [undefined,'','truncated','failed','invalid','partial'].entries()) {
  const prefix = '检查'+index;
  const prior = reads;
  preview = () => {
   if (id === 'failed') return Promise.reject(Error('synthetic read failure'));
   return {text:id === 'invalid' ? 'root = ???' : 'root = Column([Text("已核对"),missing])',truncated:id === 'truncated'};
  };
  show([prefix,link,'结束'].join('\n\n'),id);
  const expected = prefix+(id === 'partial'?'已核对':'')+'结束';
  await wait('file '+id,()=>row()?.textContent.includes(prefix) && !query('.chat-a2ui-file') && reads-prior === (id==='failed'?3:id?1:0));
  verify(expected);
 }
 show(wrap('root = ???'));
 await wait('no empty bubble',()=>row()?.closest('article').getBoundingClientRect().height===0);
 show(['开头','','<a2ui>','root = Text("unfinished")','','保留后文。'].join('\n'));
 await wait('unclosed prose',()=>row()?.textContent.includes('保留后文。'));
 verify('开头保留后文。');
 const stage = HTMLDivElement.prototype.getBoundingClientRect;
 let threw = false;
 HTMLDivElement.prototype.getBoundingClientRect = function() {
  if (this.classList.contains('chat-a2ui-chart-stage')) {threw=true;throw Error('synthetic chart failure');}
  return stage.call(this);
 };
 try {
  const chart = 'root = Column([Text("合计七人"),BarChart(categories=["A"],values=[7])])';
  preview = () => ({text:chart,truncated:false});
  for (const id of [undefined,'chart']) {
   threw = false;
   show(['图表前',id ? link : wrap(chart),'图表后'].join('\n\n'),id);
   await wait('render exception',()=>threw && query('.chat-a2ui-static'));
   verify('图表前合计七人图表后');
  }
 } finally {HTMLDivElement.prototype.getBoundingClientRect = stage;}
 show('打开原文件：'+link,'explicit');
 await wait('explicit file link',()=>query('.artifact-inline [role=link]')?.textContent==='资料库');
 if (query('.chat-a2ui-slot')) throw Error('Explicit file link became a card');
 const report = ['资料已整理好，可以切换条目查看详情。',link,
  '复核进度',wrap('root = Column([Text("三份资料中，一份待复核。"),missing])'),
  wrap('root = ???'),wrap('$/digits = "words"\nroot = Text(formatNumber(42,$/digits))'),
  '<a2ui>\nroot = Text("unfinished")','## 下一步','先检查发布清单。'].join('\n\n');
 preview = () => ({text:source,truncated:false});
 const prior = reads;
 for (let attempt=1;attempt<=2;attempt++) {
  show(report,'checked');
  await wait('checked version',()=>query('.chat-a2ui-file .chat-a2ui-surface') && count('.chat-a2ui-slot')===1 && query('.chat-a2ui-static'));
  if (reads-prior!==attempt || !/整理好[\s\S]*欢迎手册[\s\S]*复核进度[\s\S]*三份资料[\s\S]*下一步[\s\S]*发布清单/.test(row().textContent) ||
      /unfinished|root =|formatNumber/.test(row().textContent) || query('.chat-a2ui-failure,.chat-a2ui-source')) throw Error('Replay or order changed');
  const file = query('.chat-a2ui-file');
  if (file.querySelector('.artifact-item') || file.textContent.includes('library.a2ui') ||
      getComputedStyle(file.querySelector('.chat-a2ui-slot')).marginTop !== '0px' ||
      Math.abs(file.getBoundingClientRect().top - file.querySelector('.chat-a2ui-surface').getBoundingClientRect().top) > 1)
   throw Error('Embedded card kept its file heading or reserved space');
  const choice = [...row().querySelectorAll('.chat-a2ui-button')].find(el=>el.textContent==='发布清单');
  if (!row().textContent.includes('从日常对话开始')) throw Error('Replay retained local edits');
  choice.click();
  await wait('local interaction',()=>row().textContent.includes('检查包体'));
  if (attempt===1) {snapshot.items=[];emit();await wait('clear',()=>!row());}
 }
 if (window.fixture.sends || window.fixture.errors.length) throw Error('Unexpected request or error');
 await frame();
 return {surface,reads,threw,fragment,replays:1,sends:window.fixture.sends,slots:count('.chat-a2ui-slot'),static:count('.chat-a2ui-static')};
}

export async function exerciseDiagnostics() {
 const input = document.querySelector('input[accept=".a2ui"]');
 const files = new DataTransfer();
 const body = 'root = Column([Text("Partial"),missing])';
 files.items.add(new File([body],'broken.a2ui'));
 input.files = files.files;
 input.dispatchEvent(new Event('change',{bubbles:true}));
 const end = performance.now()+4000;
 while (!document.querySelector('.chat-a2ui-failure details[open] .chat-a2ui-source')) {
  if (performance.now()>end) throw Error('Authoring diagnostic missing');
  await new Promise(requestAnimationFrame);
 }
 if (document.querySelector('.chat-a2ui-source').textContent !== body || document.querySelector('.chat-a2ui-static'))
  throw Error('Authoring preview lost the broken definition');
}
