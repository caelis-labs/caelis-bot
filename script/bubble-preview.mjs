// Disposable UI fixture: serves the built React surfaces with synthetic facts.
// No application data, native backend connection or model requests.
import {previewCostume} from '../frontend/wardrobe.ts';
import {createServer} from 'node:http';
import {createHash} from 'node:crypto';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve,extname,sep} from 'node:path';
import {companionImage, remoteImage} from './chat-a2ui-media-fixture.mjs';
import {a2uiFixture} from './chat-a2ui-fixture.mjs';
import {localChatFilesFixture} from './chat-local-files-fixture.mjs';
import {artifactFeedbackFixture} from './artifact-feedback-fixture.mjs';
import {ambientPlaceholderFixture} from './ambient-placeholder-native-fixture.mjs';

const runtime=String.raw`
let revision=1,streamTimer=0,recordFrame=0,petState='idle';
const previewParams=new URLSearchParams(location.search);
let draftFiles=['attachments','quote-worker'].includes(previewParams.get('fixture'))?[{id:'fixture-image',name:'Pasted image.png',size:184320,type:'image/png',image:true,unavailable:false},{id:'fixture-file',name:'project-notes.pdf',size:2457600,type:'application/pdf',image:false,unavailable:false}]:[];
window.fixtureFrames=[];
// Fixture-only frame accounting verifies that completed portraits release RAFs.
const requestFrame=window.requestAnimationFrame.bind(window),cancelFrame=window.cancelAnimationFrame.bind(window);
const pendingFrames=new Set();
window.requestAnimationFrame=callback=>{const id=requestFrame(time=>{pendingFrames.delete(id);callback(time);});pendingFrames.add(id);return id;};
window.cancelAnimationFrame=id=>{pendingFrames.delete(id);cancelFrame(id);};
const short='钉好了 — 任务卡片现在是 **固定** 状态，\`pinned: true\`，会一直留在你脚底下。';
const long=short+'\n\n### 工作进展\n\n- 已读取 **README.md**\n- 已完成网络搜索\n- 正在更新说明文件\n\n> 悬浮可以阅读完整内容，移开后收起。\n\n| 操作 | 状态 |\n| --- | --- |\n| 阅读 | 完成 |\n| 编辑 | 完成 |\n\n\`\`\`go\nfmt.Println("Caelis Bot")\n\`\`\`\n\n'+Array.from({length:16},(_,i)=>(i+1)+'. 这是用于验证完整内容和屏幕高度限制的长段落。**格式保持可读**，滚动可继续阅读。').join('\n\n')+'\n\n**全文结束 END**\n\n[示例链接](https://example.com)';
const snapshot={connection:'ready',phase:'working',currentTurn:'fixture',canInterrupt:true,canSend:false,canSteer:true,quiet:false,items:[],approvals:[],reviews:[],references:[],message:'',previewKey:'fixture',previewDismissed:false,botStatus:'',hasEarlier:false,lastReceipt:{id:'',outcome:'',message:''}};
if(previewParams.get('fixture')==='attachment-menu')snapshot.references=[
 {id:'fixture-core',kind:'skill',name:'bot-core',description:'Resident guidance for the Bot.'},
 {id:'fixture-acpx',kind:'skill',name:'acpx',description:'Work with agent-to-agent communication through ACP.'},
 {id:'fixture-acpx-duplicate',kind:'skill',name:'acpx',description:'Work with agent-to-agent communication through ACP.'},
 {id:'fixture-doc',kind:'skill',name:'doc',description:'Create and edit documents with formatting checks.'},
 {id:'fixture-pdf',kind:'skill',name:'pdf',description:'Read and prepare PDF documents.'},
 {id:'fixture-plugin',kind:'plugin',name:'Desktop World',description:'Use desktop windows and controls when a task needs visual context.'},
 {id:'fixture-plugin-2',kind:'plugin',name:'Google Drive',description:'Find and work with files in your connected Drive.'}
];
window.fixtureSet=kind=>{
 clearInterval(streamTimer);
 Object.assign(snapshot,{quiet:false,maintenance:'',phase:'working',canInterrupt:true,activity:{kind:'read',target:'README.md'},approvals:[],reviews:[],previewDismissed:false});
 snapshot.items=[{id:'answer',turnKey:'fixture',kind:'assistant',text:kind==='short'?short:long,status:'completed',artifacts:[]}];
 if(['read','edit','web','execute'].includes(kind))snapshot.activity={kind,target:kind==='read'?'README.md':kind==='edit'?'notes.md':''};
 if(kind==='review')snapshot.reviews=[{id:'review',status:'inProgress',action:'',rationale:''}];
 if(kind==='approval')snapshot.approvals=[{id:'approval',title:'允许读取所选文件？',status:'pending',action:'cat README.md',details:'',target:'README.md',questions:[],choices:[{id:'allow',label:'允许一次',scope:'once'},{id:'deny',label:'拒绝',scope:'deny'}]}];
 if(kind==='completed')Object.assign(snapshot,{phase:'completed',canInterrupt:false,activity:null});
 if(kind==='stop')Object.assign(snapshot,{phase:'interrupting',activity:null});
 if(kind==='table'){
  Object.assign(snapshot,{phase:'completed',canInterrupt:false,activity:null});
  snapshot.items[0].text='两个 issue 都已开好并确认存在。\n\n### 已挂到 GitHub\n\n| # | 标题 | 链接 |\n| --- | --- | --- |\n| 36 | runtimeenv: HOME/ZDOTDIR 被私有化，环境探测读不到用户 dotfiles，工具链 PATH 丢失 | [https://github.com/caelis-labs/caelis-bot/issues/36](https://github.com/caelis-labs/caelis-bot/issues/36) |\n| 35 | care: 多源订阅 + 按「实际打扰」计量节流额度 | [https://github.com/caelis-labs/caelis-bot/issues/35](https://github.com/caelis-labs/caelis-bot/issues/35) |';
 }
 if(kind==='stream'){
  Object.assign(snapshot,{activity:null});
  const text='现在可以平滑地阅读流式回复了。中文、英文和 👩🏽‍💻 都会完整出现。'+long;
  const item=snapshot.items[0];item.id='stream-'+revision;item.text='';item.status='inProgress';
  let offset=0;window.fixtureFrames=[];
  const record=()=>{window.fixtureFrames.push(document.querySelector('.bubble-copy')?.textContent??'');if(offset<text.length)requestAnimationFrame(record);};requestAnimationFrame(record);
  streamTimer=setInterval(()=>{offset=Math.min(text.length,offset+36);item.text=text.slice(0,offset);if(offset===text.length){clearInterval(streamTimer);item.status='completed';snapshot.phase='completed';snapshot.canInterrupt=false;}},450);
 }

};
window.fixtureSet('short');
if(previewParams.get('fixture')==='stream-layout'){
 const history=Array.from({length:24},(_,i)=>({id:'history-'+i,kind:i%2?'assistant':'user',turnKey:'old-'+i,text:'Earlier message '+i,status:'completed',artifacts:[]}));
 Object.assign(snapshot,{currentTurn:'first',items:[...history,{id:'first-input',kind:'user',turnKey:'first',text:'A new question',status:'completed',artifacts:[]}],phase:'working',activity:null});
 window.fixtureStreamFrame=(frame,text='')=>{
  let reply=snapshot.items.find(item=>item.id==='fixture-stream');
  if(frame==='next'){Object.assign(snapshot,{currentTurn:'second',phase:'working',canInterrupt:true});snapshot.items.push({id:'second-input',kind:'user',turnKey:'second',text:'A follow-up',status:'completed',artifacts:[]});}
  else if(frame==='turn-complete'){Object.assign(snapshot,{phase:'completed',canInterrupt:false});}
  else{
   if(!reply){reply={id:'fixture-stream',kind:'assistant',turnKey:'first',artifacts:[]};snapshot.items.push(reply);}
   Object.assign(reply,{text,status:frame==='item-complete'?'completed':'inProgress'});
  }
  revision++;
 };
}
window.fixtureReviewApproval=()=>{fixtureSet('approval');snapshot.items[0].text='需要读取 README.md，继续前请确认访问权限。';revision++;};
if(previewParams.get('fixture')==='approval'){
 window.fixtureSet('approval');
 snapshot.approvals[0]={id:'synthetic-computer-use',title:'Allow Computer Use',action:'Allow Computer Use',status:'pending',description:'Synthetic window only',details:'',target:'',questions:[],choices:[
  {id:'once',label:'Allow once',scope:'allow_once'},
  {id:'session',label:'Allow this session',scope:'allow_always'},
  {id:'always',label:'Always allow',scope:'allow_always'},
  {id:'deny',label:'Deny',scope:'reject_once'}
 ]};
 snapshot.phase='waiting_approval';
}
if(draftFiles.length){Object.assign(snapshot,{phase:'idle',canSend:true,canSteer:false,canInterrupt:false,activity:null});}
// Runs against the mounted production Bubble, including its 450ms polling and
// real animation frames. Also callable from the native preview's regression button.
window.fixtureBubbleReplay=async()=>{
 const samples=[];
 const body=()=>document.querySelector('.bubble-copy .markdown-body');
 const visible=()=>body()?.getClientRects().length>0;
 const wait=async(label,condition)=>{
  const deadline=performance.now()+12000;
  while(!condition()){
   if(performance.now()>deadline)throw Error('Timed out: '+label);
   await new Promise(requestAnimationFrame);
  }
 };
 try{
  await wait('initial snapshot',()=>visible());
  window.fixtureSet('completed');
  const text='已经完成的说明文字不应在审批后重新打字。'.repeat(8);
  const item=snapshot.items[0];item.id='overlay-'+(++revision);item.text=text;
  await wait('reply fully revealed',()=>visible()&&body().textContent===text);
  // Current Bubble overlays are approvals and native notices. Review records
  // and raw transport messages no longer replace assistant content.
  for(const overlay of ['approval','notice']){
   if(overlay==='approval')snapshot.approvals=[{id:'overlay-approval',title:'允许读取所选文件？',status:'pending',action:'cat README.md',target:'README.md',details:'',questions:[],choices:[]}];
   if(overlay==='notice')window.dispatchEvent(new CustomEvent('terminal-notice',{detail:{message:'合成通知',pending:true}}));
   await wait(overlay+' shown',()=>!visible());
   snapshot.approvals=[];snapshot.reviews=[];snapshot.message='';
   if(overlay==='notice')window.dispatchEvent(new CustomEvent('terminal-notice',{detail:{message:'',pending:false}}));
   await wait(overlay+' dismissed',visible);
   samples.push({overlay,text:body().textContent});
   if(body().textContent!==text)throw Error(overlay+' replayed a fully revealed reply');
  }
  // A genuine in-progress tail survives an overlay. Its completion must drain
  // all received text immediately, rather than keep pacing a terminal message.
  item.status='inProgress';snapshot.phase='working';snapshot.currentTurn=item.turnKey;
  item.text=text+'生成中的末尾保持增量显示。'.repeat(30);
  await wait('queued tail',()=>visible()&&body().textContent.length>text.length&&body().textContent!==item.text);
  const before=body().textContent;
  window.dispatchEvent(new CustomEvent('terminal-notice',{detail:{message:'合成通知',pending:true}}));
  await wait('tail overlay',()=>!visible());
  window.dispatchEvent(new CustomEvent('terminal-notice',{detail:{message:'',pending:false}}));
  await wait('tail restored',visible);
  if(!body().textContent.startsWith(before)||body().textContent===item.text)throw Error('overlay restarted or flushed queued tail');
  item.status='completed';snapshot.phase='completed';snapshot.currentTurn='';
  await wait('terminal tail complete',()=>body().textContent===item.text);
  return window.fixtureReplayResult={ok:true,overlays:samples.map(s=>s.overlay),tailLength:item.text.length};
 }catch(error){return window.fixtureReplayResult={ok:false,error:String(error),samples};}
};
window.fixtureDream=kind=>{
 clearInterval(streamTimer);cancelAnimationFrame(recordFrame);
 window.fixtureSet(kind==='approval'?'approval':'completed');
 snapshot.items=[{id:'ordinary',turnKey:'ordinary',kind:'assistant',text:'已经整理好了今天的工作。你随时可以继续说。',status:'completed',artifacts:[]}];
 Object.assign(snapshot,{currentTurn:'dream',maintenance:kind==='running'?'dreaming':'',quiet:kind!=='approval',phase:kind==='done'?'completed':kind==='approval'?'waiting_approval':'working',canInterrupt:kind!=='done',canSend:kind==='done',canSteer:kind==='running',activity:null});
 petState=kind==='running'?'dreaming':kind==='approval'?'waiting':'idle';
 window.dispatchEvent(new CustomEvent('pet-activity',{detail:petState}));
};
if(new URLSearchParams(location.search).has('dream'))window.fixtureDream('running');

// Exercise the actual History component, polling bridge and Markdown renderer.
// These synthetic replies never reach an agent or the user's conversation.
window.fixtureChat=kind=>{
 clearInterval(streamTimer);cancelAnimationFrame(recordFrame);
 const id='chat-'+(++revision);
 const paragraph='这是一段用于检查聊天窗口打字效果的合成回复。文字应该连续出现，即使模型一次返回了较长的段落，也不应该整块跳出。';
 const text=paragraph.repeat(5)+'\n\n**完整结束** 👩🏽‍💻 é 🇨🇳\n\n| 项目 | 状态 |\n| --- | --- |\n| 中文 | 完成 |\n| Emoji | 完成 |\n\n\`\`\`js\nconst complete = true;\n\`\`\`';
 const item={id,turnKey:id,kind:'assistant',text:'',status:'inProgress',artifacts:[]};
 Object.assign(snapshot,{quiet:false,maintenance:'',items:[...snapshot.items,item],currentTurn:id,activity:null,phase:'working',canInterrupt:true,canSend:false,approvals:[],reviews:[]});
 window.fixtureFrames=[];window.fixtureExpected=text;window.fixtureTarget=id;
 const started=performance.now();
 const record=now=>{
  const element=document.querySelector('[data-message-id="'+id+'"] .markdown-body');
  const scroll=document.querySelector('.chat-scroll');
  window.fixtureFrames.push({time:now-started,text:element?.textContent??'',phase:snapshot.phase,stop:!!document.querySelector('[aria-label="停止工作"]'),bottom:scroll?scroll.scrollHeight-scroll.clientHeight-scroll.scrollTop:0});
  if(now-started<15000)recordFrame=requestAnimationFrame(record);
 };recordFrame=requestAnimationFrame(record);
 let offset=0;
 const push=()=>{
  offset=kind==='instant'||kind==='final'&&offset>0?text.length:Math.min(text.length,offset+(kind==='burst'?160:kind==='final'?12:36));
  item.text=text.slice(0,offset);
  if(offset===text.length){clearInterval(streamTimer);Object.assign(snapshot,{phase:'completed',currentTurn:'',canInterrupt:false,canSend:true});item.status='completed';}
 };
 if(kind==='instant')push();else streamTimer=setInterval(push,450);
};
window.fixtureReopen=()=>{window.dispatchEvent(new Event('history-close'));setTimeout(()=>window.dispatchEvent(new Event('history-open')),100);};
window.fixtureMedia=()=>{
 clearInterval(streamTimer);cancelAnimationFrame(recordFrame);
 Object.assign(snapshot,{items:[{id:'media-fixture',requestId:'media-fixture-request',turnKey:'fixture',kind:'user',text:'请看这两张图片。\nfirst.png\nsecond.png',status:'completed',artifacts:[],media:{caption:'请看这两张图片。',images:[{id:'media-fixture-one',name:'first.png',width:180,height:180},{id:'media-fixture-two',name:'second.png',width:180,height:180}]}}],phase:'completed',currentTurn:'',canInterrupt:false,canSend:true,activity:null});
};
const combinedChat=previewParams.get('fixture')==='chat-combined';
if(combinedChat||previewParams.get('fixture')==='chat-media'){
 window.fixtureMedia();
 const match=(id)=>document.querySelector('[data-message-id="'+id+'"]');
 const result=(id,name)=>({id,name,width:180,height:180});
 const localImage='/Notebook/设计 图.png';
 const imageLink='[预览设计稿](<'+localImage+'>)';
 const imageParagraph=combinedChat?imageLink:'设计稿如下：[!'+imageLink+'](https://example.com/outer)，请检查标题。';
 window.fixtureMediaActions=[];
 snapshot.items[0].artifacts=[{id:'fixture-upload',name:'notes.pdf'}];
 snapshot.items.push(
  {id:'media-generated',kind:'tool',status:'completed',text:'',artifacts:[],media:{images:[result('media-fixture-two','generated.png')]}},
  {id:'media-answer',kind:'assistant',status:'completed',artifacts:[],text:(combinedChat?'请确认交付格式和待验证平台。\n\n':'')+imageParagraph+'\n\n打开[原始说明](notes.txt)、[项目网页](https://example.com/design)或[旧稿](missing.txt)。\n\n![外部图片](https://example.com/preview.png)',links:[
   {destination:localImage,file:{id:'fixture-image',name:'设计 图.png'},image:result('media-fixture-one','设计 图.png')},
   {destination:'notes.txt',file:{id:'fixture-notes',name:'notes.txt'}},
   {destination:'missing.txt',file:{id:'',name:'missing.txt'}},
  ]},
 );
 const answerItem=snapshot.items.at(-1);
 if(combinedChat)answerItem.text+=[
  '', '', '<a2ui>',
  '$/answers = {format:[],platform:""}',
  'root = Form(child=questions,title="交付确认")',
  'questions = Column([format,platform])',
  'format = ChoicePicker(label="交付格式",displayStyle="chips",options=[{label:"可编辑稿",value:"editable"},{label:"最终稿",value:"final"}],value=$/answers/format,checks=[?required("请选择格式。")])',
  'platform = TextField("待验证平台",$/answers/platform,placeholder="例如 Windows",checks=[?required("请输入平台。")])',
  '</a2ui>',
 ].join('\n');
 const seek=async(probe,label='media fixture condition')=>{
  for(let attempt=0;attempt<90;attempt++){const value=probe();if(value)return value;await new Promise(resolve=>setTimeout(resolve,40));}
  throw Error(label+' timed out');
 };
 const complete=async()=>{
  const thumbnail=await seek(()=>{const node=match('media-answer')?.querySelector('.media-thumbnail');return node?.querySelector('img')?.naturalWidth?node:null;});
  const answer=match('media-answer');
  const checks=window.fixtureMediaChecks={
   sourcePosition:thumbnail.closest('p')?.textContent===(combinedChat?'预览设计稿':'设计稿如下：预览设计稿，请检查标题。'),
   generatedPosition:!!(match('media-generated')?.compareDocumentPosition(answer)&Node.DOCUMENT_POSITION_FOLLOWING),
   upload:match('media-fixture')?.querySelectorAll('.media-thumbnail').length===2&&match('media-fixture')?.querySelector('.sent-file')?.textContent==='PDF'&&match('media-fixture')?.querySelector('.sent-file')?.getAttribute('aria-label')==='notes.pdf',
   missing:answer.querySelector('.message-link-unavailable')?.textContent.includes('旧稿'),
   remoteBlocked:!answer.querySelector('img[src^="https:"]')&&[...answer.querySelectorAll('[role=link]')].some(link=>link.textContent==='外部图片'),
  };
  const nativeAction=async(action)=>await seek(()=>window.webkit?.messageHandlers.mediaKeyboard).then(handler=>handler.postMessage(action));
  match('media-fixture').querySelector('.sent-file').click();
  for(const [index,name] of ['原始说明','项目网页'].entries()){
   [...answer.querySelectorAll('[role=link]')].find(link=>link.textContent===name).focus({preventScroll:true});
   await nativeAction('enter');
   await seek(()=>window.fixtureMediaActions.length>=index+2);
  }
  checks.openActions=JSON.stringify(window.fixtureMediaActions)===JSON.stringify([['ShowArtifactPreview','fixture-upload'],['ShowArtifactPreview','fixture-notes'],['OpenMessageLink','https://example.com/design']]);
  thumbnail.focus({preventScroll:true});
  await nativeAction('enter');
  await seek(()=>document.querySelector('dialog[open] .screen-full-image')?.naturalWidth);
  checks.keyboardOpen=document.querySelector('dialog[open]')?.getAttribute('aria-label')==='预览设计稿';
  await nativeAction('escape');
  await seek(()=>!document.querySelector('dialog[open]')&&document.activeElement===thumbnail,'image closed and focus returned');
  checks.keyboardReturn=document.activeElement===thumbnail&&!window.fixtureMediaActions.some(action=>action[0]==='CloseHistory');
  const generated=match('media-generated');
  const generatedImage=generated.querySelector('.media-thumbnail');
  checks.imageNamesHidden=!/generated\.png/.test(generated.innerText)&&generatedImage.querySelector('img').alt==='generated.png'&&answer.innerText.includes('预览设计稿');
  const menu=()=>document.querySelector('.message-menu');
  const rightClick=node=>node.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:360,clientY:240,button:2}));
  const action=async title=>{
   const button=await seek(()=>[...(menu()?.querySelectorAll('button')??[])].find(button=>button.textContent===title));
   button.click();
  };
  const second=match('media-fixture').querySelectorAll('.media-thumbnail')[1];
  rightClick(second);
  await action('引用');
  await seek(()=>draft.quoted?.imageId==='media-fixture-two','second attachment quoted');
  checks.quotedImage=draft.quoted.localId==='media-fixture'&&draft.quoted.role==='user';
  document.querySelector('.composer-quote > button').click();
  await seek(()=>!draft.quoted,'quote cleared');
  generatedImage.dispatchEvent(new KeyboardEvent('keydown',{key:'F10',shiftKey:true,bubbles:true,cancelable:true}));
  await action('复制图片');
  rightClick(generatedImage);
  await action('在访达中显示');
  rightClick(generatedImage);
  await action('复制路径');
  generatedImage.click();
  const full=await seek(()=>document.querySelector('dialog[open] .screen-full-image'));
  rightClick(full);
  await action('复制图片');
  rightClick(full);
  await action('另存为…');
  rightClick(full);
  await seek(menu);
  await nativeAction('escape');
  await seek(()=>!menu()&&document.querySelector('dialog[open]'),'escape only closes the image menu');
  checks.imageActions=JSON.stringify(window.fixtureMediaActions.slice(3))===JSON.stringify([
   ['CopyChatImage','media-fixture-two'],['RevealChatImage','media-fixture-two'],['CopyChatImagePath','media-fixture-two'],
   ['CopyChatImage','media-fixture-two'],['SaveChatImageAs','media-fixture-two']
  ])&&!document.querySelector('.chat-image-viewer .screen-viewer-toolbar');
  await nativeAction('escape');
  await seek(()=>!document.querySelector('dialog[open]'),'viewer closed after menu');

  if(!combinedChat){
   rightClick(thumbnail);
   await action('复制图片');
   await seek(()=>window.fixtureMediaActions.at(-1)?.[1]==='media-fixture-one','nested image copied');
   checks.nestedImage=JSON.stringify(window.fixtureMediaActions.slice(8))===JSON.stringify([['CopyChatImage','media-fixture-one']]);
  }
  const site=[...answer.querySelectorAll('[role=link]')].find(link=>link.textContent==='项目网页');
  rightClick(site);
  await action('复制链接地址');
  await seek(()=>window.fixtureCopiedText==='https://example.com/design','link URL copied instead of the message');
  checks.linkMenu=document.activeElement===site&&window.fixtureMediaActions.filter(call=>call[0]==='OpenMessageLink').length===1;
  rightClick(match('media-fixture').querySelector('.sent-file'));
  await action('另存为…');
  await seek(()=>window.fixtureMediaActions.at(-1)?.[0]==='SaveArtifactAs','save uploaded file');
  checks.uploadMenu=JSON.stringify(window.fixtureMediaActions.at(-1))===JSON.stringify(['SaveArtifactAs','fixture-upload','notes.pdf']);
  const reopen=async()=>{
   window.fixtureMediaWindow=undefined;
   await nativeAction('reopen');
   await seek(()=>window.fixtureMediaHidden&&!document.querySelector('dialog[open]')&&!answer.querySelector('.chat-a2ui-surface:not([hidden])'),'history hidden');
   await nativeAction('reopen-ready');
   const lifecycle=await seek(()=>window.fixtureMediaWindow,'history visible again');
   return lifecycle.hidden&&lifecycle.visible;
  };
  thumbnail.click();
  await seek(()=>document.querySelector('dialog[open] .screen-full-image')?.naturalWidth);
  checks.reopened=await reopen()&&document.querySelectorAll('[data-message-id="media-generated"]').length===1&&answer.querySelectorAll('.media-thumbnail').length===1;
  if(combinedChat)await checkCombinedForm(checks,answerItem,match,seek,reopen,nativeAction);
  if(previewParams.get('viewer')==='1'){
   (match('combined-capture')??match('media-answer')).querySelector('.media-thumbnail').click();
   await seek(()=>document.querySelector('dialog[open] .screen-full-image')?.naturalWidth);
  }
  const ok=Object.values(checks).every(value=>value===true);
  window.fixtureExpected={ok,checks,theme:document.documentElement.dataset.mode,viewport:innerWidth};
  if(!ok)window.fixtureExpected.error='Failed checks: '+Object.keys(checks).filter(key=>!checks[key]).join(', ');
 };
 void complete().catch(error=>{
  window.fixtureExpected={ok:false,checks:window.fixtureMediaChecks,error:String(error)};
 });
}
async function checkCombinedForm(checks,item,match,seek,reopen,nativeAction){
 const answer=match(item.id);
 const editor=await seek(()=>document.querySelector('.composer-editor[contenteditable="true"]'),'composer ready');
 const draftText='稍后补充交付说明。';
 editor.textContent=draftText;
 editor.dispatchEvent(new Event('input',{bubbles:true}));
 await seek(()=>draft.text===draftText,'composer draft persisted');
 const fill=async(row)=>{
  const button=await seek(()=>row.querySelector('.chat-a2ui-submit:not(:disabled)'),'form ready');
  row.querySelector('input[type=radio]').click();
  const input=row.querySelector('.chat-a2ui-input');
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(input,'Windows');
  input.dispatchEvent(new Event('input',{bubbles:true}));
  await seek(()=>row.querySelector('.chat-a2ui-heading span')?.textContent.includes('2 / 2'),'form filled');
  return {button,input};
 };
 const {button,input}=await fill(answer);
 const file=item.links.find(link=>link.destination==='notes.txt');
 file.file.name='delivery-notes.txt';
 revision++;
 await seek(()=>answer.querySelector('[title="delivery-notes.txt"]'),'updated file handle rendered');
 checks.formSurvivedMediaUpdate=answer.querySelector('.chat-a2ui-input')===input&&input.value==='Windows';
 const formCalls=[];
 let accept;
 window.fixtureAnswerDispatch=(id,text)=>{
  formCalls.push({id,text});
  return new Promise(resolve=>{accept=resolve;});
 };
 const before=sendCount;
 button.focus({preventScroll:true});
 await nativeAction('enter');
 await seek(()=>formCalls.length===1&&button.disabled,'one form request in flight');
 button.click();
 const original=formCalls[0];
 const expected='交付确认\n\n交付格式\n可编辑稿\n\n待验证平台\nWindows';
 checks.oneVisibleAnswerMessage=formCalls.length===1&&original.text===expected;
 const user={id:'native:'+original.id,requestId:original.id,kind:'user',status:'completed',text:original.text,artifacts:[]};
 snapshot.items.push(user);
 snapshot.lastReceipt={id:original.id,outcome:'accepted',message:''};
 revision++;
 accept(snapshot.lastReceipt);
 await seek(()=>match(user.id)&&answer.textContent.includes('答案已发送'),'accepted receipt and one user bubble');
 checks.composerPreserved=editor.innerText===draftText&&draft.text===draftText&&sendCount===before;
 checks.formHistoryReopened=await reopen();
 const persisted=structuredClone(snapshot.items);
 snapshot.items=[];
 revision++;
 await seek(()=>!match(item.id),'history removed before replay');
 snapshot.items=persisted;
 revision++;
 await seek(()=>match(item.id)?.textContent.includes('答案已发送')&&match(user.id),'history replayed original receipt');
 checks.replayDidNotSend=formCalls.length===1&&sendCount===before&&editor.innerText===draftText&&
  document.querySelectorAll('[data-message-id="'+user.id+'"]').length===1&&
  !match(item.id).querySelector('.chat-a2ui-submit')&&match(item.id).querySelectorAll('.media-thumbnail').length===1;
 const submitted=previewParams.get('submitted')==='1';
 const captureID=submitted?item.id:'combined-capture';
 snapshot.items=submitted?persisted.filter(entry=>entry.id===item.id||entry.id===user.id):[{...item,id:captureID}];
 revision++;
 const capture=await seek(()=>!match('media-generated')&&match(captureID)?.querySelector('.media-thumbnail img')?.naturalWidth&&match(captureID),'joint capture rendered');
 if(!submitted)await fill(capture);
 const body=capture.querySelector('.markdown-body');
 const form=capture.querySelector('.chat-a2ui-form');
 checks.narrowLayout=body.scrollWidth<=body.clientWidth+1&&form.scrollWidth<=form.clientWidth+1;
 document.querySelector('.chat-scroll').scrollTop=0;
 window.fixtureTarget=captureID;
}
if(previewParams.get('fixture')==='sent-files'){
 window.fixtureMedia();
 snapshot.items[0].artifacts=[{id:'fixture-summary',name:'review-notes.txt'}];
 snapshot.items.unshift({id:'long-user',kind:'user',text:[
  '先核对这份隔离验收材料，再处理以下问题。',
  '1. 在宽窗和窄窗查看同一条历史消息。',
  '2. 确认展开后保留当前阅读位置。',
  '3. 保留原始换行、顺序和完整结尾。',
  '4. 查看片段，确认附件可以打开。',
  '5. 刷新后重新查阅这条完整消息。',
  '这段结尾用于核对原文。',
 ].join('\n'),status:'completed'});
 snapshot.items.push({id:'file-only',kind:'user',text:'',status:'completed',artifacts:[
  {id:'fixture-long',name:'华东区域季度合规审查与风险评估补充材料—2026年第十一期最终交付版本—附完整明细和审批记录.pdf'},
  {id:'fixture-sheet',name:'costs.csv'},{id:'fixture-package',name:'handoff.zip'},
 ]},{id:'previous-file',kind:'user',text:'昨天发的版本。',status:'completed',artifacts:[{id:'fixture-old',name:'archive-notes.txt'}]});
 const match=id=>document.querySelector('[data-message-id="'+id+'"]');
 const frame=()=>new Promise(requestAnimationFrame);
 void (async()=>{
  const until=performance.now()+6000;
  while(performance.now()<until&&(!match('long-user')?.querySelector('.user-message-toggle')||!match('media-fixture')?.querySelector('.media-thumbnail img')?.naturalWidth))await frame();
  const row=match('long-user'),button=row?.querySelector('.user-message-toggle'),clamped=row?.querySelector('.user-message-clamped');
  if(!button||!clamped){window.fixtureExpected={ok:false,error:'The long user message did not collapse.'};return;}
  const visibleLines=clamped.clientHeight/parseFloat(getComputedStyle(clamped).lineHeight);
  const viewport=document.querySelector('.chat-scroll');
  if(viewport.scrollTop>0){
   viewport.dispatchEvent(new WheelEvent('wheel',{deltaY:-viewport.scrollTop}));
   viewport.scrollTop=0;await frame();await frame();
  }
  button.focus({preventScroll:true});
  const top=viewport.scrollTop;
  button.click();await frame();await frame();
  const expandedTop=viewport.scrollTop;
  const retained=Math.abs(expandedTop-top)<=1;
  const expanded=button.getAttribute('aria-expanded')==='true'&&clamped.clientHeight>visibleLines*parseFloat(getComputedStyle(clamped).lineHeight)+1;
  button.click();await frame();
  const checks={
   collapsed:Math.abs(visibleLines-5)<0.1&&button.getAttribute('aria-expanded')==='false',
   expanded,retained,short:!match('previous-file').querySelector('.user-message-toggle'),
   namesHidden:!match('file-only').innerText.includes('handoff.zip')&&!match('media-fixture').innerText.includes('first.png'),
   imageOpenable:!!match('media-fixture').querySelector('button.media-thumbnail img')?.naturalWidth,
  };
  window.fixtureExpected={ok:Object.values(checks).every(Boolean),checks,visibleLines,scroll:{before:top,expanded:expandedTop},viewport:innerWidth};
 })();
}
window.fixtureAvatar=kind=>{
 clearInterval(streamTimer);cancelAnimationFrame(recordFrame);
 if(kind==='stream'){
  window.fixtureChat('stream');
  snapshot.activity={kind:'read',target:'README.md'};
  return;
 }
 if(kind==='done'){
  for(const item of snapshot.items)if(item.kind==='assistant')item.status='completed';
  Object.assign(snapshot,{phase:'completed',currentTurn:'',canInterrupt:false,canSend:true,activity:null});return;
 }
 window.fixtureSet(kind==='approval'?'approval':'read');
 Object.assign(snapshot,{currentTurn:'fixture',message:'',canSend:false,quiet:false,maintenance:''});
 snapshot.items=[{id:'avatar-history',kind:'assistant',turnKey:'old',status:'completed',text:'头像会跟着我正在做的事情变化。历史消息里的头像保持安静。',artifacts:[]}];
 snapshot.activity=kind==='thinking'?null:{kind:kind==='search'?'web':'read',target:kind==='search'?'':'README.md'};
};
window.fixtureAvatarRegression=async()=>{
 const wait=async(condition)=>{const until=performance.now()+8000;while(!condition()){if(performance.now()>until)throw Error('avatar fixture timeout');await new Promise(r=>setTimeout(r,50));}};
 const samples=[];
 try{
  for(const [kind,clip]of [['thinking','think'],['search','scan'],['read','focus']]){
   window.fixtureAvatar(kind);
   await wait(()=>document.querySelector('.working-message [data-portrait="'+clip+'"] canvas')?.dataset.frame>='1');
   const row=document.querySelector('.working-message'),canvas=row.querySelector('canvas');
   const first=canvas.toDataURL();await new Promise(r=>setTimeout(r,700));
   if(first===canvas.toDataURL())throw Error(kind+' portrait did not move');
   if(!row.querySelector('.working-label')?.textContent)throw Error(kind+' has no visible label');
   if(document.querySelector('.history-messages canvas'))throw Error('history animated');
   samples.push({kind,clip,label:row.textContent});
  }
  window.fixtureAvatar('stream');
  await wait(()=>document.querySelector('[data-portrait="listen"] canvas')?.dataset.frame>='1'&&!document.querySelector('.working-message'));
  samples.push({kind:'stream',dots:false});
  window.fixtureAvatar('done');
  await wait(()=>document.querySelector('[data-portrait="delight"] canvas')?.dataset.frame>='1');
  samples.push({kind:'done',clip:'delight'});
  await new Promise(r=>setTimeout(r,6500));
  if(document.querySelector('.history-messages canvas'))throw Error('completion still animates after expiry');
  await wait(()=>pendingFrames.size===0);
  samples.push({kind:'expired',clip:'still',pendingFrames:pendingFrames.size});
  // A later tool-only turn must not reanimate the preceding reply.
  Object.assign(snapshot,{phase:'working',currentTurn:'tool-only',activity:{kind:'read'},canInterrupt:true});
  await wait(()=>!!document.querySelector('.working-message'));
  Object.assign(snapshot,{phase:'completed',currentTurn:'',activity:null,canInterrupt:false});
  await wait(()=>!document.querySelector('.working-message'));
  if(document.querySelector('.history-messages canvas'))throw Error('tool-only completion replayed an old portrait');
  samples.push({kind:'tool-only',clip:'still'});
  window.fixtureAvatar('approval');
  await wait(()=>document.querySelector('.state-message [data-portrait="waiting"] canvas')?.dataset.frame>='1');
  if(document.querySelector('.working-message'))throw Error('approval duplicated waiting row');
  samples.push({kind:'approval',clip:'waiting'});
  return window.fixtureAvatarResult={ok:true,samples};
 }catch(error){return window.fixtureAvatarResult={ok:false,error:String(error),samples};}
};
// Exercise actual typing, submission, delayed receipts and the draft/outbox
// handoff. All bridge facts and input are disposable synthetic data.
let draft={text:'',referenceIds:[],notice:'',revision:1},sendMode='',sendCount=0,draftReads=0,acceptedReads=0,staleHeld=false;
if(previewParams.get('fixture')==='quote-worker'){
 const quote={localId:'fixture-original',role:'assistant',text:'Runtime 允许了沙箱外执行，date 已完成：Sun Oct 11 08:50:12 CST 2026'};
 const now=Date.now()*1000;
 draft={...draft,quoted:quote};
 snapshot.items=[
  {id:'fixture-original',turnKey:'fixture',kind:'assistant',text:quote.text,status:'completed',artifacts:[],seenAt:now-120000000},
  {id:'fixture-user',requestId:'fixture-user',turnKey:'fixture',kind:'user',text:'我引用的信息是什么？',quoted:quote,status:'completed',artifacts:[],seenAt:now-90000000},
  {id:'fixture-task',turnKey:'fixture',kind:'assistant',text:'Worker 已开始：处理 Bot Issue 152',task:{title:'处理 Bot Issue 152',status:'working'},status:'completed',artifacts:[],seenAt:now-60000000}
 ];
 Object.assign(snapshot,{phase:'idle',activity:null,canSend:true,canSteer:false,canInterrupt:false});
 if(previewParams.has('openQuote')){
  const open=setInterval(()=>{const button=document.querySelector('.sent-quote');if(button){clearInterval(open);button.click();}},50);
 }
}
if(previewParams.get('fixture')==='worker-tabs'){
 const tasks=[
  {id:'native-a',title:'核对报告时间格式',status:'completed',statusCurrent:true,runtime:'codex',modelName:'gpt-fixture',createdAt:new Date().toISOString()},
  {id:'native-b',title:'整理发布说明与本轮验收记录',status:'running',statusCurrent:true,runtime:'codex',modelName:'gpt-fixture',modelProvider:'OpenAI'},
 ];
 localStorage.removeItem('caelis.chat.split');
 snapshot.items=tasks.map(task=>({id:'capsule-'+task.id,kind:'assistant',text:task.title,task,status:'completed',artifacts:[]}));
 snapshot.workerStatuses=Object.fromEntries(tasks.map(task=>[task.id,task.status]));
 window.fixtureWorkerDrawer={
  list:()=>tasks,
  observation:id=>({task:tasks.find(task=>task.id===id),revision:'worker-tabs',items:[],canContinue:true}),
  conversation:id=>({status:'completed',messages:[
   {id:id+'-prompt',role:'user',text:id==='native-a'?'请统一报告中的日期及时间格式。':'请整理本轮发布说明。'},
   {id:id+'-reply',role:'assistant',text:id==='native-a'?'时间戳已统一为 UTC，跨时区回归通过。':'正在核对变更记录、已知限制和验收结果。'},
  ]}),
 };
 const waitFor=async read=>{
  const deadline=performance.now()+10000;
  while(performance.now()<deadline){
   const value=read();if(value)return value;
   await new Promise(resolve=>requestAnimationFrame(resolve));
  }
  throw Error('Worker tab did not reach the expected state');
 };
 const find=id=>document.querySelector(id);
 const tabs=()=>[...document.querySelectorAll('.worker-tab [role=tab]')];
 const editor=()=>find('.desktop-worker-detail:not([hidden]) textarea');
 const type=(node,text)=>{
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(node,text);
  node.dispatchEvent(new InputEvent('input',{bubbles:true,data:text}));
 };
 void (async()=>{
  try{
   (await waitFor(()=>find('.desktop-split-toggle'))).click();
   const row=task=>[...document.querySelectorAll('.desktop-worker-list:not([hidden]) .desktop-worker-row')]
    .find(node=>node.querySelector('strong')?.textContent===task.title);
   (await waitFor(()=>row(tasks[0]))).click();
   type(await waitFor(editor),'保留任务 A 的草稿');
   find('.worker-tab-add').click();
   (await waitFor(()=>row(tasks[1]))).click();
   type(await waitFor(editor),'保留任务 B 的草稿');
   tabs()[0].click();
   await waitFor(()=>editor()?.value==='保留任务 A 的草稿');
   const close=()=>find('.worker-tab[data-active] .worker-tab-close');
   close().click();
   await waitFor(()=>tabs().length===1&&editor()?.value==='保留任务 B 的草稿');
   window.dispatchEvent(new CustomEvent('history-open',{detail:{section:'worker:'+tasks[0].id}}));
   await waitFor(()=>tabs().length===2&&editor()?.value==='保留任务 A 的草稿');
   const backgroundTab=()=>tabs().find(tab=>tab.getAttribute('aria-label')===tasks[1].title&&tab.getAttribute('aria-selected')==='false');
   await waitFor(()=>backgroundTab()?.querySelector('.worker-tab-progress'));
   snapshot.workerStatuses={};
   snapshot.revision++;
   await waitFor(()=>backgroundTab()&&!backgroundTab().querySelector('.worker-tab-progress')&&
    !find('.task-message-action[data-state]'));
   const strip=find('.worker-tab-strip').getBoundingClientRect();
   const fullyVisible=tabs().every(tab=>{
    const rect=tab.parentElement.getBoundingClientRect();
    return rect.left>=strip.left-1&&rect.right<=strip.right+1;
   });
   if(innerWidth>=1100&&!fullyVisible)throw Error('Two tabs should fit in the wide strip');
   window.fixtureExpected={ok:true,view:'native WKWebView',titles:tabs().map(tab=>tab.getAttribute('aria-label')),draftsRestored:true,closeSelectedNeighbor:true,
    fullyVisible,backgroundStatusWithdrawn:true,viewport:[innerWidth,innerHeight]};
  }catch(error){window.fixtureExpected={ok:false,error:error.message};}
 })();
}
if(previewParams.get('fixture')==='interaction-drawer'){
 const time=Date.now()*1000;
 const task={id:'fixture-drawer-worker',title:'Neon 独立验收',status:'running',runtime:'acp'};
 const item=(id,text,offset,extra={})=>({id,kind:'assistant',text,status:'completed',seenAt:time+offset,artifacts:[],...extra});
 const history=Array.from({length:23},(_,i)=>item('fixture-drawer-message-'+i,i<21?'验收记录 '+(i+1)+'。环境、结果与原请求均来自隔离 fixture。':i===21?'我会核对原 Neon Worker 的接单回执。':'已确认原 Neon Worker 接单，独立验收正在进行。',i));
 const layout=previewParams.get('drawerLayout');
 const inbox=previewParams.get('questionCase')==='inbox'||!!layout;
 if(layout){
  sessionStorage.removeItem('fixture-approval-inbox');
  localStorage.removeItem('caelis.chat.split');
 }
 if(layout==='split'){
  draftFiles=[{id:'fixture-image',name:'布局验证.png',size:1800,type:'image/png',image:true,unavailable:false}];
  draft={...draft,text:'第一行合成草稿。\n第二行用于核对附件与多行输入框的位置。'};
 }
 const other={id:'fixture-drawer-other',title:'其他任务',status:'running'};
 const commandLine=layout==='long'?'git -c fixture='+('synthetic-long-argument-'.repeat(24))+' status --short':inbox?'git push --dry-run fixture HEAD':'pnpx modern-web-guidance@latest search "toolbar button icons accessibility"';
 const choices=[{id:'fixture-allow',label:'允许这一次',scope:'allow_once'},{id:'fixture-deny',label:'拒绝',scope:'reject_once'}];
 const command={id:'fixture-drawer-command',owner:'task',taskTitle:task.title,action:'permission',title:commandLine,status:'pending',choices,questions:[],
  command:{tool:'run_command',line:commandLine,bypassSandbox:true,directory:'/fixture/neon',waitMsBeforeAsync:10000},
  sections:[{titleKey:'chat.approvalDetails',text:JSON.stringify({kind:'execute',name:'run_command',rawInput:{CommandLine:commandLine,BypassSandbox:true,WaitMsBeforeAsync:10000},toolCallId:'fixture-tool'},null,2)}]};
 const form={id:'fixture-drawer-form',owner:'task',taskTitle:task.title,title:'填写测试服务凭据',status:'pending',questions:[{id:'fixture-password',title:'访问令牌',required:true,secret:true,type:'string',options:[]}],
  choices:[{id:'accept',label:'提交',scope:'once'},{id:'cancel',label:'取消',scope:'deny'}]};
 const url={id:'fixture-drawer-url',title:'连接测试服务',url:'https://fixture.invalid/authorize',status:'pending',choices:[{id:'accept',label:'授权完成',scope:'once'},{id:'cancel',label:'取消',scope:'deny'}],questions:[]};
 const question=(id,title,options)=>({shortId:id,binding:'fixture-drawer-generation-'+id,answerScope:'preview',taskTitle:task.title,title,options,state:'',expiresAt:Math.floor(Date.now()/1000)+3600});
 const otherApproval={id:'fixture-drawer-other-approval',owner:'task',taskTitle:other.title,title:'确认另一项操作',status:'pending',choices,questions:[]};
 const completed=inbox?JSON.parse(sessionStorage.getItem('fixture-approval-inbox')||'{}'):{};
 if(inbox)window.fixtureRememberApproval=(id,choice)=>{
  completed[id]=choice;
  sessionStorage.setItem('fixture-approval-inbox',JSON.stringify(completed));
 };
 const rawQuestions=[question('Q1','验收记录用哪种格式？',['简洁摘要','完整记录']),question('Q2','需要补充哪一项验证？',[])];
 window.fixtureInteractions=(approvals,cards=[])=>{
  snapshot.connection='ready';
  snapshot.approvals=approvals;
  snapshot.interactionQuestions=cards;
  snapshot.items=[...history,item('fixture-questions','',31,{questionCards:cards})];
  revision++;
  window.dispatchEvent(new Event('conversation-reset'));
 };
 window.fixtureInteractionStage=stage=>{
  const cards=structuredClone(rawQuestions);
  const retained=stage.startsWith('retained-');
  window.fixtureInteractionReadFailed=stage==='retained-read-failed';
  snapshot.connection=stage==='offline'||retained?'disconnected':'ready';
  if(stage==='expired')cards[0].expiresAt=Math.floor(Date.now()/1000)+1;
  if(stage==='unknown')cards[0].state='unknown';
  if(stage.startsWith('receipts-')){
   const old=['Q16','Q17'].map(id=>({...question(id,'',[]),taskTitle:'',workerSource:true,state:'unknown',reason:'deadline',expiresAt:Math.floor(Math.min(Date.UTC(2026,9,21),Date.now()-3600000)/1000)}));
   if(stage==='receipts-expired')cards.splice(0,cards.length,...old);
   else cards.splice(1,cards.length,...old,{...question('Q18','',[]),taskTitle:task.title,state:'unknown',receiptKey:['receipts-retry','receipts-expiring-fresh'].includes(stage)?'fixture-second-attempt':'fixture-first-attempt'});
   if(stage.startsWith('receipts-expiring'))cards.at(-1).expiresAt=Math.floor(Date.now()/1000)+4;
  }
  if(stage==='closed')cards.forEach(card=>card.state='expired');
  if(stage==='history-unknown'||stage==='inbox'||retained)cards.length=0;
  if(stage==='answered'){cards.length=1;cards[0].state='answered';}
  const approvals=retained?[{...structuredClone(command),available:stage!=='retained-offline'}]:
   stage==='history-unknown'?[{id:command.id,taskTitle:task.title,owner:'task',status:'unknown',historyOnly:true,choices:[],questions:[]}]:
   stage==='empty'||stage==='offline'||stage==='answered'||stage==='closed'?[]:
   stage==='inbox'?structuredClone([command,form,{...url,owner:'conversation'},otherApproval]).map(a=>completed[a.id]?{...a,status:'resolved',historyOnly:true}:a):
   stage==='all'?structuredClone([command,form,url]):structuredClone([command,form,url]).map(a=>({...a,status:'resolved'}));
  snapshot.approvals=approvals;
  snapshot.items=stage==='empty'?history:[...history,item('fixture-command-notice','approval',30,{kind:'approvalNotice',status:approvals[0]?.status??'pending'}),
   item('fixture-question-notice','[Q1] 原请求',31,{questionCards:cards}),item('fixture-later-message','继续核对另一项验收结果。',32)];
  if(stage==='pet'||stage==='pet-side'){
   const line=stage==='pet-side'?'git diff -- '+('directory/'.repeat(54))+'notes.md':'git diff -- docs/approval.md';
   snapshot.approvals=[{...command,title:line,description:'核对文档改动，保留本地草稿。',command:{line,directory:'/fixture/neon'},
    sections:[],choices:[choices[0],{id:'fixture-always',label:'对此项目始终允许',scope:'allow_always'},choices[1]]}];
   cards.length=0;
  }
  if(stage==='sent-receipt'){
   snapshot.approvals=[{...command,status:'sent',available:false}];
   snapshot.items=history;
   cards.length=0;
  }
  if(stage.startsWith('question-wrap')){
   const outcome=stage.slice('question-wrap-'.length);
   const heading='隔离环境的历史回放需要验证完整的提问和回答引用。';
   const context='合成标识 '+('isolatedhistorytoken'.repeat(16))+' 是否完整保留，能否在窄分栏继续阅读？';
   const original=question('Q32',heading,[]);
   original.context=context;
   original.state=outcome==='accepted'?'answered':outcome==='pending'?'':outcome==='sending'?'dispatching':outcome==='unknown'?'unknown':'';
   cards.splice(0,cards.length,original);
   snapshot.items=[item('fixture-wrap-question','[Q32] 原请求',-3,{questionCards:cards})];
   if(outcome!=='pending'){
    const answer='保留隔离测试的完整记录。';
    snapshot.items.push(item('fixture-wrap-answer',answer,-2,{kind:'user',status:outcome,
     questionReply:{shortId:original.shortId,binding:original.binding,title:heading+' '+context,answer,outcome}}));
   }
  }
  if(stage==='inbox')snapshot.items=[
   item('fixture-command-notice','approval',-3,{kind:'approvalNotice',status:approvals[0].status}),
   item('fixture-user','请核对这次发布演练。',-2,{kind:'user'}),
   item('fixture-bot','Neon 正在核对演练仓库。我会整理随后返回的结果。',-1),
  ];
  snapshot.interactionQuestions=stage==='empty'?[]:cards;
  revision++;
 };
 window.fixtureWorkerDrawer={
  selected:task.id,list:()=>[task,other],
  observation:id=>({task:window.fixtureWorkerDrawer.list().find(t=>id===t.id),revision:String(revision),items:id===task.id?
   [...(inbox?[
    item('fixture-worker-progress','已核对演练分支，准备检查推送计划。',-2),
    item('fixture-worker-command',commandLine,-1,{kind:'tool',workerTool:{kind:'execute',title:'检查演练仓库',target:commandLine}}),
    item('fixture-worker-approval-row','approval',0,{kind:'approvalNotice',status:snapshot.approvals[0].status}),
   ]:history.slice(-2)),...snapshot.approvals.filter(a=>a.historyOnly).map(a=>item(a.id,'approval',30,{kind:'approvalNotice',status:a.status})),
    ...snapshot.interactionQuestions.filter(q=>q.state==='answered').map(q=>item(q.binding,'question',31,{kind:'approvalNotice',status:q.state}))]:[],canContinue:true,
   approvals:id===task.id?snapshot.approvals.filter(a=>a.taskTitle===task.title):[],questions:id===task.id?snapshot.interactionQuestions:[]}),
  conversation:()=>({status:'running',messages:[]}),
 };
 Object.assign(snapshot,{phase:'idle',canSend:true,canInterrupt:false,canSteer:false});
 window.fixtureInteractionStage(layout?'inbox':previewParams.get('questionCase')||'all');
 if(layout){
  const rect=node=>{
   const box=node?.getBoundingClientRect();
   return box?[box.x,box.y,box.width,box.height]:null;
  };
  const visibility=el=>el?.getClientRects().length&&getComputedStyle(el).visibility==='visible';
  const geometry=()=>({
   viewport:[innerWidth,innerHeight],
   composers:[...document.querySelectorAll('.compose-area')].filter(visibility).map(el=>({
    outer:rect(el),editor:rect(el.querySelector('.composer-editor')),
    buttons:[...el.querySelectorAll('.composer-actions button')].map(rect),
    attachment:rect(el.querySelector('.attachments > li')),
    text:el.querySelector('.composer-editor')?.textContent,
   })),
  });
  const waitFor=async predicate=>{
   const deadline=performance.now()+10000;
   while(performance.now()<deadline){const result=predicate();if(result)return result;await new Promise(resolve=>setTimeout(resolve,30));}
   throw Error('Drawer layout fixture did not reach the requested state');
  };
  const visiblePanel=()=>document.querySelector('.approval-dock-panel:not([hidden])');
  window.fixtureDrawerGeometry=geometry;
  window.fixtureDrawerLayout=async()=>{
   try{
    await waitFor(()=>document.querySelector('.composer-editor[contenteditable=true]'));
    if(layout==='split'||layout==='narrow')window.dispatchEvent(new CustomEvent('history-open',{detail:{section:'worker:'+task.id}}));
    if(layout==='split')await waitFor(()=>document.querySelector('.desktop-chat-panels[data-split] .worker-compose')&&document.querySelector('.compose-area.compose-expanded .attachments li'));
    if(layout==='narrow')await waitFor(()=>visibility(document.querySelector('.worker-compose')));
    const settle=async()=>{
     let last='',stable=0;
     await waitFor(()=>{
      const current=JSON.stringify(geometry());
      stable=current===last?stable+1:0;
      last=current;
      return stable>=3&&!document.querySelector('[data-interaction-drawer][data-guarded]')&&
       !document.querySelector('[data-interaction-drawer]')?.getAnimations().length;
     });
    };
    await settle();
    const before=geometry();
    const state=previewParams.get('drawerState');
    if(state==='open'||state==='collapsed'){
     if(!visiblePanel())(await waitFor(()=>document.querySelector('.interaction-trigger'))).click();
     await waitFor(()=>visiblePanel()?.querySelector('.interaction-form:not([hidden]) [data-approval-id]'));
     if(state==='collapsed'){
      visiblePanel().querySelector('.interaction-collapse').click();
      await waitFor(()=>!visiblePanel());
     }
    }else if(state==='empty'){
     window.fixtureInteractionStage('empty');
     await waitFor(()=>!document.querySelector('[data-interaction-drawer]'));
    }
    await settle();
    const panel=visiblePanel();
    const command=panel?.querySelector('.interaction-form:not([hidden]) pre code');
    const lines=command?(()=>{
     const r=new Range();
     r.selectNodeContents(command);
     const limit=command.parentElement.getBoundingClientRect();
     const boxes=[...r.getClientRects()];
     return {count:boxes.length,within:boxes.every(b=>b.left>=limit.left-.5&&b.right<=limit.right+.5),length:command.textContent.length};
    })():null;
    return {ok:true,layout,state:previewParams.get('drawerState'),before,after:geometry(),panel:rect(panel),lines,
     panelControls:[...(panel?.querySelectorAll('.interaction-navigation button, .interaction-form:not([hidden]) .approval-choices button')??[])].map(rect)};
   }catch(error){return {ok:false,error:String(error)};}
  };
  void window.fixtureDrawerLayout().then(result=>{window.fixtureExpected=result;});
 }
 if(previewParams.has('openNotices')){
  const show=new MutationObserver(()=>{
   const bell=document.querySelector('.interaction-trigger');
   if(!bell)return;
   bell.click();show.disconnect();
   if(previewParams.get('openNotices')==='receipt')requestAnimationFrame(()=>document.querySelector('.interaction-navigation button[aria-label="下一项"]')?.click());
  });
  show.observe(document.documentElement,{childList:true,subtree:true});
 }
}
if(['control-ux','control-ux-question'].includes(previewParams.get('fixture'))){
 const now=Date.now()*1000;
 snapshot.items=[
  {id:'fixture-request',turnKey:'fixture',kind:'user',text:'请检查 Calculator，并问我选哪项。',status:'completed',artifacts:[],seenAt:now-180000000},
  {id:'fixture-explanation',turnKey:'fixture',kind:'assistant',text:'我会核对当前可用选项。',status:'completed',artifacts:[],seenAt:now-120000000},
  {id:'fixture-question',turnKey:'fixture',kind:'assistant',text:'[Q5] 测试题：请选择一个字。',questionCards:[{shortId:'Q5',answerScope:'preview',binding:'preview-control-q5',title:'测试题：请选择一个字。',options:['甲','乙','丙'],state:''},{shortId:'Q6',answerScope:'preview',binding:'preview-control-q6',title:'测试题：输入一句简短说明。',options:[],state:''}],status:'completed',artifacts:[],seenAt:now-60000000}
 ];
 snapshot.approvals=[
  {id:'fixture-approval-one',turnKey:'fixture',title:'Allow Computer Use to use "Calculator"?',action:'cua_repl',taskTitle:'检查 Calculator',status:'pending',target:'Calculator',questions:[],choices:[{id:'allow-once',label:'允许这一次',scope:'once'},{id:'allow-session',label:'允许本次会话',scope:'session'},{id:'allow-always',label:'总是允许',scope:'always'},{id:'deny',label:'拒绝',scope:'deny'}]},
  {id:'fixture-approval-two',turnKey:'fixture',title:'另一个待处理请求',action:'read file',status:'pending',target:'notes.txt',questions:[],choices:[{id:'allow',label:'允许',scope:'once'},{id:'deny',label:'拒绝',scope:'deny'}]}
 ];
 Object.assign(snapshot,{phase:'waiting_approval',activity:{kind:'read',target:'Calculator'},canSend:false,canSteer:false,canInterrupt:true});
}

window.fixtureQuestionSetup=()=>{
 revision++;
 const now=Date.now()*1000;
 Object.assign(snapshot,{phase:'idle',activity:null,canSend:true,canSteer:false,canInterrupt:false,approvals:[],items:[
  {id:'question-request',kind:'user',text:'准备新版 Bot 的演示视频。',status:'completed',seenAt:now-60000000,artifacts:[]},
  {id:'question-explanation',kind:'assistant',text:'素材已准备好，还需要确认演示时的连接方式。',status:'completed',seenAt:now-30000000,artifacts:[]},
  {id:'question-item',kind:'assistant',text:'选择演示连接方式',status:'completed',seenAt:now,artifacts:[],questionCards:[{shortId:'Q7',answerScope:'preview',binding:'original-fixture-question-'+revision,title:'演示视频使用哪个模型连接？',context:'仅用于隔离演示，无需密码或密钥；已有连接请提供位置，暂不配置则先录免登录片段。',taskTitle:'新版 Bot 演示视频',expiresAt:Math.floor(Date.now()/1000)+86400,options:['手动登录','使用已有连接','暂不配置'],state:''}]}
 ]});
};
window.fixtureReviewMulti=()=>{
 fixtureQuestionSetup();
 snapshot.items.find(i=>i.id==='question-item').questionCards.push({shortId:'Q8',answerScope:'preview',binding:'review-second-'+revision,title:'演示视频发布到哪里？',context:'只使用脱敏后的演示材料；公开发布需要你确认。',taskTitle:'新版 Bot 演示视频',expiresAt:Math.floor(Date.now()/1000)+86400,options:['仅保存在本机','公开到项目网站','先发给我审阅'],state:''});
};
window.fixtureReviewLong=()=>{
 fixtureQuestionSetup();
 Object.assign(snapshot.items.find(i=>i.id==='question-item').questionCards[0],{title:'新版 Bot 视频中的真实对话需要可用的演示模型连接。你希望如何提供？会先继续准备素材和录制无需登录的流程，无需在这里发送密码或 API Key。',context:'',options:['我在隔离演示 Bot 中手动登录或配置模型','使用已有独立演示 Runtime，我提供位置','暂不配置，先完成无需登录的片段']});
};
window.fixtureReviewCombined=()=>{fixtureReviewMulti();const second=snapshot.items.find(i=>i.id==='question-item').questionCards[1];fixtureReviewLong();snapshot.items.find(i=>i.id==='question-item').questionCards.push(second);};
window.fixtureReviewFree=()=>{fixtureQuestionSetup();Object.assign(snapshot.items.find(i=>i.id==='question-item').questionCards[0],{title:'独立演示连接位于哪里？',context:'填写本机位置即可，无需密码或密钥。',options:[]});};
if(previewParams.get('fixture')==='question-lifecycle'){
 const mode=previewParams.get('questionCase');
 if(mode==='combined')fixtureReviewCombined();else if(mode==='long')fixtureReviewLong();else if(mode==='multiple')fixtureReviewMulti();else if(mode==='free')fixtureReviewFree();else fixtureQuestionSetup();
}

window.fixtureQuestionLayout=()=>{
 const card=document.querySelector('.interaction-form:not([hidden]) .question-prompt'),composer=document.querySelector('.compose-area');
 const rect=e=>{const r=e?.getBoundingClientRect();return r?{x:r.x,y:r.y,width:r.width,height:r.height,bottom:r.bottom}:null;};
 return {viewport:{width:innerWidth,height:innerHeight},cards:Array.from(document.querySelectorAll('.interaction-form:not([hidden]) .question-prompt')).map(e=>({title:e.querySelector('h3')?.textContent,rect:rect(e),controls:Array.from(e.querySelectorAll('button,input')).map(rect)})),card:rect(card),composer:rect(composer),decisions:Array.from(card?.querySelectorAll('button,input')??[]).map(e=>({text:e.textContent||e.getAttribute('placeholder'),...rect(e)})),accordions:card?.querySelectorAll('details,summary').length??0,questionTray:!!document.querySelector('[data-interaction-drawer]'),internalScroll:!!card&&[card,...card.querySelectorAll('*')].some(e=>/auto|scroll/.test(getComputedStyle(e).overflowY)&&e.scrollHeight>e.clientHeight+1)};
};
window.fixtureQuestionRegression=async()=>{
 const wait=ms=>new Promise(resolve=>setTimeout(resolve,ms)),checks=[];
 const open=()=>{const bell=document.querySelector('.interaction-trigger[aria-expanded="false"]');bell?.click();};
 const check=(name,ok)=>{checks.push({name,ok:!!ok});if(!ok)throw Error(name);};
 try{
  fixtureQuestionSetup();await wait(600);open();await wait(40);
  const layout=fixtureQuestionLayout();check('question opens from the bell',layout.accordions===0&&layout.questionTray&&document.querySelector('.interaction-trigger')?.getAttribute('aria-expanded')==='true');
  check('all decisions visible above composer',layout.card.y>=0&&layout.card.bottom<layout.composer.y&&layout.decisions.every(d=>d.y>=0&&d.bottom<=layout.composer.y));
  check('no internal scrolling',!layout.internalScroll);
  const options=Array.from(document.querySelectorAll('.question-prompt-options button'));
  check('short complete object question',document.querySelector('.question-prompt-title').textContent==='演示视频使用哪个模型连接？');
  options[0].focus();options[0].dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowRight',bubbles:true}));check('arrow navigation',document.activeElement===options[1]);
  options[1].click();await wait(400);check('selected original index',window.fixtureQuestionResult?.[0]==='Q7'&&window.fixtureQuestionResult?.[2]==='2');
  check('answered leaves a brief nonactionable row',!document.querySelector('.question-prompt,[data-message-id="question-item"] button')&&document.querySelector('[data-message-id="question-item"] .interaction-history'));
  check('answer state stays in authoritative snapshot',snapshot.items.find(i=>i.id==='question-item').questionCards[0].state==='answered');
  window.dispatchEvent(new Event('history-close'));window.dispatchEvent(new Event('history-open'));await wait(400);
  check('reopen does not restore answered controls',!document.querySelector('.question-prompt,[data-message-id="question-item"] button'));
  fixtureReviewMulti();await wait(600);open();await wait(40);document.querySelector('.question-prompt-options button').click();await wait(400);
  check('answering Q1 keeps Q2 only',document.querySelectorAll('.question-prompt').length===1&&document.querySelector('.question-prompt-title')?.textContent==='演示视频发布到哪里？'&&!document.querySelector('.question-result'));
  check('ordinary messages stay once each',document.querySelectorAll('[data-message-id="question-request"]').length===1&&document.querySelectorAll('[data-message-id="question-explanation"]').length===1);
  fixtureQuestionSetup();await wait(600);open();await wait(40);document.querySelector('.question-dismiss').click();await wait(400);
  check('dismissed has no decision controls',!document.querySelector('.question-prompt')&&snapshot.items.find(i=>i.id==='question-item').questionCards[0].state==='dismissed');
  window.dispatchEvent(new Event('history-close'));window.dispatchEvent(new Event('history-open'));await wait(400);
  check('reopen stays closed',!document.querySelector('.question-prompt'));
  for(const setup of [fixtureReviewLong,fixtureReviewMulti,fixtureReviewCombined]) {
   setup();await wait(600);open();await wait(40);const view=fixtureQuestionLayout();
   check(setup===fixtureReviewLong?'legacy full text decisions visible':'all questions and close actions visible',view.cards.every(c=>c.rect.y>=0&&c.rect.bottom<view.composer.y&&c.controls.every(r=>r.y>=0&&r.bottom<view.composer.y)));
   check('no internal scroll in long/multiple scenes',!view.internalScroll);
  }
 }catch(error){checks.push({error:String(error)});}finally{window.fixtureQuestionChecks=checks;fixtureQuestionSetup();}
};
const delay=ms=>new Promise(resolve=>setTimeout(resolve,ms));
window.fixtureSendSetup=mode=>{
 clearInterval(streamTimer);cancelAnimationFrame(recordFrame);sendMode=mode;sendCount=0;draftReads=0;acceptedReads=0;staleHeld=false;
 draftFiles=mode.startsWith('attachments-')?[{id:'send-fixture-file',name:'review-notes.pdf',size:1024,type:'application/pdf',image:false,unavailable:false}]:[];
 draft={text:'',referenceIds:[],notice:'',revision:draft.revision+1};
 const history=mode.startsWith('history-')?[{id:'send-history:'+mode,requestId:'',turnKey:'earlier',kind:'assistant',text:'这是一条已有的历史消息。',status:'completed',artifacts:[],seenAt:Date.now()*1000-(mode==='history-gap-accepted'?600e6:mode==='history-boundary-accepted'?295e6:60e6)}]:[];
 Object.assign(snapshot,{items:history,phase:'idle',currentTurn:'',activity:null,canInterrupt:false,canSteer:false,canSend:true,approvals:[],reviews:[],message:'',quiet:false,maintenance:'',lastReceipt:{id:'',outcome:'',message:''}});
 window.dispatchEvent(new Event('history-close'));setTimeout(()=>window.dispatchEvent(new Event('history-open')),50);
 window.dispatchEvent(new Event('files-changed'));
};
window.fixtureSendRegression=async(modes=['accepted','attachments-accepted','attachments-rejected','rejected','unknown','history-gap-accepted','history-recent-accepted','history-boundary-accepted','draft-failure'])=>{
 const results=[];let activeCase;
 const wait=async(test)=>{const deadline=performance.now()+8000;while(!test()){if(performance.now()>deadline)throw Error('send fixture timeout');await delay(20);}};
 try{
  for(const mode of modes){
   window.fixtureSendSetup(mode);
   await wait(()=>!!document.querySelector('.composer-editor[contenteditable=true]')&&snapshot.canSend);
   await delay(550);
   const editor=document.querySelector('.composer-editor');
   const text='检查发送体验。\n多行内容也应稳定。';
   editor.textContent=text;editor.dispatchEvent(new Event('input',{bubbles:true}));
   await wait(()=>!!document.querySelector('.send:not(:disabled)'));
   const frames=[],started=performance.now();let recording=true;activeCase={mode,frames};
   const record=()=>{
    const users=[...document.querySelectorAll('.message-row.user')],reply=document.querySelector('[data-message-id^="reply:"] .markdown-body');
    const composer=document.querySelector('.compose-area'),capsule=document.querySelector('.capsule'),group=users[0]?.closest('.history-message-group'),divider=group?.querySelector('.history-time-divider'),spinner=composer.querySelector('.composer-progress,.setup-spinner'),button=document.querySelector('.send');
    const spinnerRect=spinner?.getBoundingClientRect(),buttonRect=button.getBoundingClientRect();
    const spinnerInButton=!spinner||button.contains(spinner)&&parseFloat(getComputedStyle(spinner).width)<=18&&parseFloat(getComputedStyle(spinner).height)<=18&&spinnerRect.left>=buttonRect.left&&spinnerRect.right<=buttonRect.right&&spinnerRect.top>=buttonRect.top&&spinnerRect.bottom<=buttonRect.bottom;
    frames.push({time:performance.now()-started,users:users.length,userHeight:users[0]?.getBoundingClientRect().height??0,userTop:users[0]?.getBoundingClientRect().top??0,groupHeight:group?.getBoundingClientRect().height??0,divider:divider?.querySelector('time')?.dateTime??'',dividerBeforeUser:!divider||!!(divider.compareDocumentPosition(users[0])&Node.DOCUMENT_POSITION_FOLLOWING),dividers:document.querySelectorAll('.history-time-divider').length,composerExtraHeight:composer.getBoundingClientRect().height-52,spinner:!!spinner,spinnerInButton,emptyReply:!!reply&&!reply.textContent,editor:editor.innerText,files:document.querySelectorAll('.composer-context .attachments li').length,disabled:(editor.contentEditable!=='true'),stop:!!document.querySelector('.composer-stop'),loading:!!document.querySelector('.working-message .loading-dots'),delivery:document.querySelector('.message-row.user .message-delivery')?.textContent??'',reply:reply?.textContent??''});
    if(recording)requestAnimationFrame(record);
   };requestAnimationFrame(record);
   document.querySelector('.send').click();
   await delay(3500);recording=false;
   if(sendCount!==1)throw Error(mode+' dispatched '+sendCount+' submissions');
   if(frames.some(frame=>frame.users>1))throw Error(mode+' duplicated the outgoing message');
   const first=frames.find(frame=>frame.users);
   if(!first||first.editor!==''||first.files||!first.loading||first.delivery)throw Error(mode+' did not hand off editor/message/loading in the first visible frame');
   if(frames.filter(frame=>frame.time<500&&frame.users).some(frame=>frame.editor!==''||frame.files||!frame.loading||frame.delivery))throw Error(mode+' flashed the original draft or sending status before receipt');
   const heights=frames.filter(frame=>frame.users&&(mode.endsWith('accepted')||mode==='draft-failure'||frame.time<500)).map(frame=>frame.userHeight);
   if(Math.max(...heights)-Math.min(...heights)>1)throw Error(mode+' acknowledgement resized the outgoing bubble');
   if(frames.some(frame=>frame.emptyReply))throw Error(mode+' showed an empty reply bubble');
   const visible=frames.filter(frame=>frame.users),expectedDividers=mode==='history-gap-accepted'?1:0;
   if(visible.some(frame=>frame.dividers!==expectedDividers||!frame.dividerBeforeUser||frame.divider!==first.divider))throw Error(mode+' inserted, removed or relabelled a time divider after the first user frame');
   if(frames.some(frame=>!frame.spinnerInButton||frame.stop&&frame.spinner))throw Error(mode+' misplaced progress or obscured Stop');
   if(mode.endsWith('accepted')||mode==='draft-failure'){
    if(visible.some(frame=>frame.composerExtraHeight>3))throw Error(mode+' draft reconciliation added composer height');
    if(Math.max(...visible.map(frame=>frame.userTop))-Math.min(...visible.map(frame=>frame.userTop))>1)throw Error(mode+' late acknowledgement shifted the message list');
   }
   if(mode.endsWith('accepted')){
    if(acceptedReads!==1)throw Error('accepted draft read '+acceptedReads+' times');
    if(editor.innerText!=='')throw Error('accepted draft was restored');
    const settled=frames.findIndex(frame=>frame.editor==='');
    if(frames.slice(settled).some(frame=>frame.editor!==''))throw Error('cleared draft flashed back');
    if(!frames.some(frame=>frame.stop&&!frame.disabled))throw Error('stop action never became available');
    if(!document.querySelector('[data-message-id^="reply:"] .markdown-body')?.textContent.includes('合成回复'))throw Error('reply missing');
    if(document.querySelector('.composer-context .attachments li'))throw Error('accepted attachments reappeared');
   }else if(mode==='draft-failure'){
    if((editor.contentEditable!=='true')||document.querySelector('.input-error')||document.querySelector('.compose-area .setup-spinner,.compose-area .composer-progress')||!document.querySelector('.composer-stop'))throw Error('accepted draft recovery interrupted the composer or exposed a technical alert');
   }else if(editor.innerText!==text)throw Error(mode+' lost the unaccepted draft');
   if(mode==='attachments-rejected'&&document.querySelectorAll('.composer-context .attachments li').length!==1)throw Error('rejected attachment was not restored');
   if(mode==='unknown'){
    if(document.querySelector('.send:not(:disabled)'))throw Error('unknown request can be sent again');
    document.querySelector('.compose-area > .quiet')?.click();await delay(350);
    if(document.querySelector('.send:not(:disabled)')||sendCount!==1)throw Error('local cleanup unlocked an uncertain native request');
    // A later authoritative rejection ends uncertainty without another send.
    snapshot.lastReceipt={...snapshot.lastReceipt,outcome:'rejected'};
    await wait(()=>!!document.querySelector('.send:not(:disabled)'));
    if(sendCount!==1||editor.innerText!==text)throw Error('late refusal replayed or lost the original draft');
   }
   results.push({mode,sendCount,acceptedReads,frames});
  }
  return window.fixtureSendResult={ok:true,results};
 }catch(error){return window.fixtureSendResult={ok:false,error:String(error),results,failed:activeCase};}
};
const longWorkerReply=(method,stage,before,value)=>{
 const reads=window.fixtureLongWorkerReads??=[];
 reads.push({method,stage,before,bytes:new TextEncoder().encode(JSON.stringify(value)).length,at:performance.now()});
 return structuredClone(value);
};
export const Call={ByName:async(name,...args)=>{
 const method=name.split('.').at(-1);
 if(window.fixtureLongWorker&&previewParams.get('fixture')==='worker-long-history'){
  const stage=Number(sessionStorage.getItem('fixture-long-worker-stage')||0);
  const frame=window.fixtureLongWorker[stage];
  const approval={id:'fixture-long-approval',owner:'task',taskId:frame.observation.task.id,taskTitle:frame.observation.task.title,
   title:'检查隔离记录',status:'pending',questions:[],choices:[{id:'reject',label:'拒绝',scope:'reject_once'}]};
  if(method==='WorkerTasks')return [{...frame.observation.task,result:undefined}];
  if(method==='WorkerTaskObservation'){return longWorkerReply(method,stage,undefined,{...frame.observation,approvals:[approval]});}
  if(method==='WorkerTaskUpdates'){
   const known=args[1];
   const rows=[];
   const items=frame.observation.items.filter(item=>{
    const revision=window.fixtureLongWorkerHashes[stage][item.id];
    rows.push({id:item.id,revision});return known[item.id]!==revision;
   });
   return longWorkerReply(method,stage,undefined,{observation:{...frame.observation,task:{...frame.observation.task,result:undefined},approvals:[approval],items},rows});
  }
  if(method==='WorkerTaskConversation')return longWorkerReply(method,stage,undefined,frame.full);
  if(method==='WorkerTaskHistory'){
   const before=args[1]||'',index=before?frame.pages.findIndex(page=>page.history.before===before)+1:0;
   if((before&&index===0)||!frame.pages[index])throw Error('fixture cursor not available');
   if(before&&window.fixtureHoldWorkerPage)await new Promise(resolve=>{window.fixtureReleaseWorkerPage=resolve;});
   return longWorkerReply(method,stage,before,frame.pages[index]);
  }
  snapshot.approvals=[approval];
 }
 if(window.fixtureToolReplay&&['WorkerTasks','WorkerTaskObservation','WorkerTaskConversation','WorkerTaskHistory'].includes(method)){
  const stage=Number(sessionStorage.getItem('fixture-tool-replay-stage')||0);
  const frame=window.fixtureToolReplay[stage];
  if(method==='WorkerTasks')return [frame.observation.task];
  if(args[0]!==frame.observation.task.id)throw Error('wrong original Worker target');
  if(method==='WorkerTaskObservation')return structuredClone(frame.observation);
  (window.fixtureToolReplayReads??=[]).push(frame.name);
  if(sessionStorage.getItem('fixture-tool-replay-hold-history')==='1'){
   await new Promise(resolve=>{window.fixtureReleaseToolHistory=resolve;});
  }
  return structuredClone(window.fixtureToolReplay[stage<3?0:stage].conversation);
 }
 if(previewParams.get('fixture')==='document-reader'){
  if(method==='CurrentArtifactPreview'){
   const name=window.fixtureFile||'notes.md';
   return {id:name,name};
  }
  if(method==='PreviewArtifact'){
   const sample=window.fixtureSamples??=await fetch('/document-samples.json').then(r=>r.json());
   if(!sample[args[0]])throw Error('missing document');
   return sample[args[0]];
  }
 }
 if(method==='PreviewArtifact'&&window.fixtureA2uiFileRead)return window.fixtureA2uiFileRead(args[0]);
 if(method==='LanguagePreferences')return {preference:previewParams.get('lang')==='en'?'en':'zh-CN',locale:previewParams.get('lang')==='en'?'en':'zh-CN',revision:1};
 if(method==='Appearance')return {revision:1,selection:{character:'builtin:caelis',avatar:'follow'},model:'',avatar:'',basic:false,key:'builtin:caelis'};
 if(method==='CharacterActivity')return petState;
 if(method==='Placement')return {visible:true,x:0,y:0,scale:1};
 if(method==='PetSnapshot'||method==='Snapshot'||method==='ComposerSnapshot')return structuredClone({...snapshot,revision:++revision});
 if(method==='ChatSnapshot'||method==='LocalChatSnapshot'||method==='PetSnapshotUpdate'){
  if(window.fixtureInteractionReadFailed)throw Error('fixture original host disconnected');
  const value=structuredClone({...snapshot,revision:sendMode?revision:++revision});
  if(sendMode==='accepted'&&sendCount&&!staleHeld){staleHeld=true;await delay(1200);}
  return {changed:true,snapshot:value};
 }
 if(method==='SaveDraft'){draft={...args[0],revision:draft.revision+1,notice:''};return {...draft};}
 if(method==='SubmitChatAnswers')return window.fixtureAnswerDispatch(...args);
 if(method==='Submit'){
  sendCount++;const history=[...snapshot.items],input=args[0],selected=draftFiles.filter(file=>input.fileIds.includes(file.id)),outgoing={id:'outgoing:'+input.id,requestId:input.id,turnKey:'',kind:'user',text:input.text,quoted:input.quoted,status:'sending',artifacts:selected.map(file=>({id:file.id,name:file.name}))};snapshot.items=[...history,outgoing];
  if(sendMode.startsWith('attachments-')){if(selected.length!==1)throw Error('original attachment missing');setTimeout(()=>window.dispatchEvent(new Event('files-changed')),100);}
  await delay(600);
  const outcome=sendMode.endsWith('rejected')?'rejected':sendMode==='unknown'?'unknown':'accepted';
  snapshot.lastReceipt={id:input.id,outcome,message:outcome==='accepted'?'':'合成发送未确认'};outgoing.status=outcome;
  if(outcome==='accepted'){
   draftFiles=draftFiles.filter(file=>!input.fileIds.includes(file.id));
   draft={text:'',referenceIds:[],notice:'',revision:draft.revision+1};
   Object.assign(snapshot,{phase:'working',currentTurn:input.id,canInterrupt:true,canSend:false,canSteer:true});
   const confirmed={...outgoing,id:'native-user:'+input.id,status:'completed'};
   snapshot.items=[...history,confirmed];
   // Timestamp enrichment intentionally arrives after the native row. The
   // boundary case crosses five minutes only at acknowledgement, not at send.
   setTimeout(()=>{confirmed.seenAt=sendMode==='history-boundary-accepted'?history[0].seenAt+301e6:Date.now()*1000;},1000);
   setTimeout(()=>{snapshot.items.push({id:'reply:'+input.id,turnKey:input.id,kind:'assistant',text:'这是合成回复。发送和首段回复现在可以连续衔接。',status:'inProgress',artifacts:[]});},2000);
  }
  await delay(300);return {...snapshot.lastReceipt};
 }
 if(method==='Draft'){draftReads++;if(sendCount&&snapshot.lastReceipt.outcome==='accepted'){acceptedReads++;await delay(200);if(sendMode==='draft-failure')throw Error('Synthetic draft read failure');}return {...draft};}
 if(method==='DraftFiles')return draftFiles;
 if(method==='DraftImage')return '__MEDIA_ONE__';
 if(method==='RemoveFile'){draftFiles=draftFiles.filter(file=>file.id!==args[0]);return draftFiles;}
 if(method==='PickFiles')return draftFiles;
 if(method==='PasteAttachments')return {handled:true,files:draftFiles};
 if(method==='ArtifactExcerpt')return '本轮使用独立配置核对历史消息、原始附件与浏览器刷新恢复。\n\n另一段内容不会出现在摘要。';
 if(window.fixtureA2uiImageRead&&['MediaImage','LocalChatImage'].includes(method))return window.fixtureA2uiImageRead(method,args[0],['__MEDIA_ONE__','__MEDIA_TWO__']);
 if(method==='OpenMessageLink'&&window.fixtureA2uiLinkOpen)return window.fixtureA2uiLinkOpen(args[0]);
 if(method==='MediaImage')return args[0]==='media-fixture-one'?'__MEDIA_ONE__':'__MEDIA_TWO__';
 if(method==='LocalChatImage')return window.localChatFileData?.images[args[0]]?.[args[1]?0:1];
 if(method==='ShowArtifactPreview'&&window.localChatFileOpens){window.localChatFileOpens.push(args[0]);return;}
 if(window.localChatActions&&['RevealLocalChatFile','CopyLocalChatFilePath','SaveLocalChatFileAs'].includes(method)){window.localChatActions.push([method,...args]);return;}
 if(method==='HistoryVisible')return true;
 if(window.fixtureMediaActions&&['CloseHistory','OpenArtifact','ShowArtifactPreview','OpenMessageLink','CopyChatImage','RevealChatImage','CopyChatImagePath','SaveChatImageAs','SaveArtifactAs'].includes(method)){window.fixtureMediaActions.push([method,...args]);return;}
 if(method==='CopyText'){window.fixtureCopiedText=args[0];return;}
 if(window.fixtureBubbleCalls){
  if(method==='OpenWorkerTask'){
   window.fixtureBubbleCalls.push([method,...args]);
   if(window.fixtureWorkerUnavailable==='delayed')return new Promise((_,reject)=>{window.fixtureRejectWorker=()=>reject(Error('fixture task expired'));});
   if(window.fixtureWorkerUnavailable)throw Error('fixture task unavailable');
   return;
  }
  if(['OpenHistory','OpenMessageLink','DismissPreview','Interrupt','ToggleTaskDock','ToggleWorkerTask','OpenTaskTerminal','OpenWorkerTerminal'].includes(method))window.fixtureBubbleCalls.push(method);
 }
 if(method==='Interrupt')window.fixtureSet('stop');
 if(method==='DismissPreview')snapshot.previewDismissed=true;
 if(window.fixtureWorkerDrawer){
  if(method==='WorkerTaskSelection')return window.fixtureWorkerDrawer.selected;
  if(method==='WorkerTasks')return window.fixtureWorkerDrawer.list();
  if(method==='WorkerTaskObservation')return structuredClone(window.fixtureWorkerDrawer.observation(args[0]));
  if(method==='WorkerTaskConversation'||method==='WorkerTaskHistory')return window.fixtureWorkerDrawer.conversation(args[0]);
 }
 if(method==='ContinueWorkerTask'&&window.fixtureWorkerDrawer){window.fixtureWorkerContinue=args;return {id:args[1],outcome:'accepted'};}
 if(method==='Decide'){(window.fixtureDecisions??=[]).push(args[0]);window.fixtureDecision=args[0];const p=snapshot.approvals.find(p=>p.id===args[0].id);if(p){window.fixtureRememberApproval?.(p.id,args[0].choice);p.status='sent';revision++;await new Promise(r=>setTimeout(r,900));p.status='resolved';p.resolution={choiceId:args[0].choice,outcome:args[0].choice.includes('deny')?'declined':'allowed',scope:'once'};revision++;}return;}
 if(method==='ReadQuestionReceipt'){
  (window.fixtureReceiptReads??=[]).push(args);
  return snapshot.items.flatMap(item=>item.questionCards??[]).find(card=>card.shortId===args[0]&&card.binding===args[1])?.state??'';
 }
 if(method==='AnswerQuestion'||method==='DismissQuestion'){
  const card=snapshot.items.flatMap(item=>item.questionCards??[]).find(card=>card.shortId===args[0]&&card.binding===args[1]);
  if(!card)return '这条问题卡片已失效，请使用最新卡片。';
  window.fixtureQuestionResult=args;
  if(method==='AnswerQuestion'){
   if(!args[3]?.startsWith(card.answerScope+'.'))return '这次提交的卡片已失效，请刷新后重新作答。';
   const selected=card.options[Number(args[2])-1]??args[2],requestId=args[3];
   const reply={id:'control-input:'+requestId,requestId,kind:'user',text:selected,status:'sending',seenAt:Date.now()*1000,questionReply:{shortId:card.shortId,binding:card.binding,title:card.title,answer:selected,outcome:'sending'}};
   snapshot.items.push(reply);revision++;await new Promise(r=>setTimeout(r,600));
   reply.status=reply.questionReply.outcome=window.fixtureReplyOutcome||previewParams.get('replyOutcome')||'accepted';
   card.state=reply.status==='accepted'?'answered':reply.status==='unknown'?'unknown':'';
  }else card.state='dismissed';revision++;
  return method==='AnswerQuestion'?(card.state==='unknown'?'回答投递结果待核对，不会自动重发。':card.state==='answered'?'回答已提交，等待后续回复。':'回答未提交。'):'问题已关闭，未提供答案。';
 }

 if(method==='OpenApproval')window.dispatchEvent(new Event('bubble-expand'));
 if(method==='CollapseBubble')window.dispatchEvent(new Event('bubble-collapse'));
 window.webkit?.messageHandlers.preview?.postMessage({method,args});
}};
if(previewParams.get('fixture')==='artifact-feedback'){
 ${artifactFeedbackFixture}
}
`;
const root=resolve(process.env.BOT_PREVIEW_ASSETS||'frontend/dist');
const localFiles=process.env.BOT_PREVIEW_FIXTURE==='chat-local-files'
 ? '\nwindow.localChatFileData='+JSON.stringify(JSON.parse(readFileSync(process.env.BOT_CHAT_FILE_CAPTURE_INPUT,'utf8')))+';\n'+localChatFilesFixture
 : '';
const toolReplay=process.env.BOT_WORKER_TIMELINE_REPLAY
 ? '\nwindow.fixtureToolReplay='+JSON.stringify(JSON.parse(readFileSync(process.env.BOT_WORKER_TIMELINE_REPLAY,'utf8')).frames)+';'
 : '';
const longFrames=process.env.BOT_WORKER_LONG_HISTORY_REPLAY
 ? JSON.parse(readFileSync(process.env.BOT_WORKER_LONG_HISTORY_REPLAY,'utf8')).frames
 : null;
const longWorker=longFrames?'\nwindow.fixtureLongWorker='+JSON.stringify(longFrames)+
 ';window.fixtureLongWorkerHashes='+JSON.stringify(longFrames.map(frame=>Object.fromEntries(frame.observation.items.map(item=>
  [item.id,createHash('sha256').update(JSON.stringify(item)).digest('hex')]))))+';':'';
const mediaCase = process.env.BOT_PREVIEW_FIXTURE === 'a2ui' && process.env.BOT_PREVIEW_A2UI_CASE === 'media';
const mediaServer = mediaCase && createServer((req,res)=>{
 if(req.url !== '/sample.svg'){res.writeHead(404);res.end();return;}
 res.setHeader('Content-Type','image/svg+xml');
 res.setHeader('Cache-Control','no-store');
 res.end(remoteImage);
});
if(mediaServer) await new Promise(resolve=>mediaServer.listen(0,'127.0.0.1',resolve));
const mediaSetup = mediaServer ? '\nwindow.fixtureMediaOrigin='+JSON.stringify('http://127.0.0.1:'+mediaServer.address().port)+';\n' : '';
const server=createServer((req,res)=>{
 const path=new URL(req.url,'http://127.0.0.1').pathname;
 if(path==='/document-samples.json'&&process.env.BOT_READER_SAMPLES){
  res.setHeader('Content-Type','application/json');res.end(readFileSync(process.env.BOT_READER_SAMPLES));return;
 }
 if(mediaCase && path==='/companion-landscape.svg'){res.setHeader('Content-Type','image/svg+xml');res.end(companionImage);return;}
 if(path==='/wails/runtime.js'){res.setHeader('Content-Type','text/javascript');res.end(runtime.replaceAll('__MEDIA_ONE__','data:image/png;base64,'+readFileSync('frontend/public/portraits/caelis-sage-v3/poster.png').toString('base64')).replaceAll('__MEDIA_TWO__','data:image/png;base64,'+readFileSync('frontend/public/icons/caelis-avatar.png').toString('base64'))+(process.env.BOT_PREVIEW_FIXTURE==='a2ui'?mediaSetup+a2uiFixture:'')+localFiles+toolReplay+longWorker+(process.env.BOT_PREVIEW_FIXTURE==='ambient-placeholder'?ambientPlaceholderFixture:''));return;}
 const file=resolve(root,'.'+(path==='/'?'/index.html':path));
 if(!file.startsWith(root+sep)){res.writeHead(403);res.end();return;}
 try {const data=previewCostume(path)??readFileSync(file);res.setHeader('Content-Type',({'.mjs':'text/javascript','.js':'text/javascript','.css':'text/css','.html':'text/html','.png':'image/png'})[extname(file)]??'application/octet-stream');res.end(data);}
 catch{res.writeHead(404);res.end();}
});
server.listen(0,'127.0.0.1',()=>{const url='http://127.0.0.1:'+server.address().port+'/?surface='+(process.env.BOT_PREVIEW_SURFACE||'bubble')+'&lang='+(process.env.BOT_PREVIEW_LANG||'zh-CN')+'&fixture='+(process.env.BOT_PREVIEW_FIXTURE||'')+(process.env.BOT_PREVIEW_OPEN_QUOTE?'&openQuote=1':'')+(process.env.BOT_PREVIEW_OPEN_NOTICES?'&openNotices='+encodeURIComponent(process.env.BOT_PREVIEW_OPEN_NOTICES):'')+'&questionCase='+(process.env.BOT_PREVIEW_QUESTION_CASE||'')+'&width='+(process.env.BOT_PREVIEW_WIDTH||760)+'&height='+(process.env.BOT_PREVIEW_HEIGHT||672)+(process.env.BOT_PREVIEW_MEDIA_VIEWER?'&viewer=1':'')+(process.env.BOT_PREVIEW_COMBINED_SUBMITTED?'&submitted=1':'')+(process.env.BOT_PREVIEW_LOCAL_PROJECT?'&project=1':'')+(process.env.BOT_PREVIEW_DRAWER_LAYOUT?'&drawerLayout='+encodeURIComponent(process.env.BOT_PREVIEW_DRAWER_LAYOUT)+'&drawerState='+encodeURIComponent(process.env.BOT_PREVIEW_DRAWER_STATE||'open'):'');writeFileSync(process.argv[2],url);console.log(url);});
