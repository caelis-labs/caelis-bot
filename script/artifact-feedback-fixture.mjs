// Run the built chat with BOT_PREVIEW_SURFACE=history and BOT_PREVIEW_FIXTURE=artifact-feedback.
// Only synthetic file calls are settled here. The real Panel still polls for new messages.
export const artifactFeedbackFixture=String.raw`
const checkFeedback=async()=>{
 const file={id:'old-file',name:'result.pdf'};
 const reply=(id,text,artifacts=[])=>({id,turnKey:id,kind:'assistant',status:'completed',text,artifacts});
 const old={...reply('old','[Notes](notes.txt) · [Website](https://example.com/)',[file,{...file,id:'other-file'}]),
  links:[{destination:'notes.txt',file:{id:'notes',name:'notes.txt'}}]};
 Object.assign(snapshot,{phase:'completed',activity:null,canInterrupt:false,currentTurn:'',
  items:[old,reply('new','Later reply',[file])]});
 const original=Call.ByName,pending=[];
 Call.ByName=async(name,...args)=>{
  const method=name.split('.').at(-1);
  if(method==='OpenMessageLink')throw Error('synthetic link failure');
  if(['OpenArtifact','ShowArtifactPreview','RevealArtifact'].includes(method)){
   return new Promise((resolve,reject)=>pending.push({method,id:args[0],resolve,reject}));
  }
  return original(name,...args);
 };
 const check=(ok,label)=>{if(!ok)throw Error(label);};
 const tick=()=>new Promise(resolve=>setTimeout(resolve,30));
 const wait=async(read,label)=>{
  const deadline=performance.now()+8000;
  while(!read()){check(performance.now()<deadline,label);await tick();}
  return read();
 };
 const row=id=>document.querySelector('[data-message-id="'+id+'"]');
 const feedback=button=>button.parentElement.querySelector('.artifact-feedback');
 const click=async(button,method,id)=>{
  button.click();
  await wait(()=>pending.length,'missing '+method);
  const call=pending.shift();
  check(call.method===method&&call.id===id,'wrong file or action');
  return async success=>{
   if(success)call.resolve();else call.reject(Error('private-file-detail'));
   await tick();
  };
 };
 await wait(()=>row('new')&&row('old')?.querySelector('.artifact-link'),'history');
 const [first,second]=row('old').querySelectorAll('.artifact-link');
 const [notes,website]=row('old').querySelectorAll('.message-link');
 const open=()=>click(first,'ShowArtifactPreview',file.id);
 website.click();
 const panel=await wait(()=>document.querySelector('.chat-feedback'),'unrelated panel feedback');
 const panelText=panel.textContent;
 const failFirst=await open();
 snapshot.items.push(reply('latest','New message during file action'));
 await wait(()=>row('latest'),'appended reply');
 await failFirst(false);
 await wait(()=>feedback(first),'failure at original file');
 check(first.isConnected&&document.getElementById(first.getAttribute('aria-describedby'))===feedback(first).querySelector('[role=status]'),'file association');
 await (await open())(false);
 await (await click(second,'ShowArtifactPreview','other-file'))(false);
 await (await click(notes,'ShowArtifactPreview','notes'))(false);
 check(row('old').querySelectorAll('.artifact-feedback').length===3&&feedback(second)&&feedback(notes),'duplicate or misplaced feedback');
 check(!row('new').querySelector('.artifact-feedback')&&!row('latest').querySelector('.artifact-feedback'),'feedback escaped to later reply');
 const late=await open();
 feedback(first).querySelector('button').click();
 await late(false);
 check(!feedback(first)&&document.activeElement===first&&feedback(second),'dismissal did not isolate pending action');
 const staleFailure=await open();
 await (await open())(true);
 await staleFailure(false);
 check(!feedback(first),'old failure replaced success');
 const staleSuccess=await open();
 await (await open())(false);
 await staleSuccess(true);
 check(feedback(first),'old success cleared failure');
 await (await open())(true);
 check(!feedback(first)&&feedback(second)&&feedback(notes),'successful retry cleared the wrong feedback');
 second.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,button:2}));
 const reveal=await wait(()=>document.querySelectorAll('[role=menuitem]')[1],'file menu');
 await (await click(reveal,'RevealArtifact','other-file'))(true);
 check(!feedback(second)&&feedback(notes),'menu action did not clear its own feedback');
 check(panel.isConnected&&panel.textContent===panelText&&document.querySelectorAll('.chat-feedback').length===1,'panel error changed');
 check(!document.body.textContent.includes('private-file-detail')&&!pending.length,'raw failure or duplicate action');
 check(document.querySelectorAll('[data-message-id]').length===3&&snapshot.items.length===3,'history changed');
};
void checkFeedback().then(()=>({ok:true}),error=>({ok:false,error:String(error)})).then(result=>{
 window.fixtureExpected=result;
 document.title=result.ok?'Artifact feedback passed':result.error;
});
`;
