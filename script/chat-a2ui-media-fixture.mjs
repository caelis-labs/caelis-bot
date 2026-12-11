import {readFileSync} from 'node:fs';

const example = readFileSync(new URL('./fixtures/a2ui/media-sources.a2ui', import.meta.url), 'utf8');
export const companionImage = readFileSync(new URL('./fixtures/a2ui/companion-landscape.svg', import.meta.url));
export const remoteImage = '<svg xmlns="http://www.w3.org/2000/svg" width="180" height="96"><rect width="180" height="96" rx="6" fill="#e8dff3"/><circle cx="90" cy="48" r="27" fill="#8971b5"/><circle cx="91" cy="48" r="12" fill="#e8dff3"/></svg>';

export const a2uiMediaFixture = String.raw`
window.fixtureA2uiMedia = async () => {
 const id = 'a2ui-media-fixture';
 const remote = window.fixtureMediaOrigin + '/sample.svg';
 const opened = [];
 const reads = [];
 const checks = [];
 const initialSendCount = sendCount;
 const hostImages = {
  'local-chat-file:synthetic': {id:'local-chat-file:synthetic', name:'retained.png', width:180,height:180},
  'synthetic-generated': {id:'synthetic-generated',name:'output.png',width:180,height:180},
  'synthetic-upload': {id:'synthetic-upload',name:'upload.png',width:180,height:180},
  'other-turn': {id:'other-turn',name:'outside.png',width:180,height:180},
 };
 const text = ${JSON.stringify(example)}.replace('https://example.invalid/media-preview.png',remote);
 const block = body => '<a2ui>\n'+body+'\n</a2ui>';
 const confirmation = [
  '$/target = "'+remote+'"',
  'root = Card(Column([Text("Retained chat media",variant="heading"),',
  ' Row([Image("./files/retained.png",description="Authorized attachment",variant="icon"),',
  ' Image("output.png",description="Generated in this turn",variant="icon"),',
  ' Image("upload.png",description="Uploaded in this turn",variant="icon"),',
  ' Image("asset:caelis-avatar",description="Historic avatar",variant="icon"),',
  ' Image("file:///tmp/private.png",description="Private path"),',
  ' Image("other-turn",description="Outside turn"),',
  ' Image("/api/v1/artifacts/forbidden",description="Private API"),',
  ' Button(Icon("arrowForward"),label="Open synthetic link",action=openUrl($/target))],narrow="wrap",align="center")]))',
 ].join('\n');
 const assistant = {id,turnKey:id,kind:'assistant',status:'completed',text:block(text)+'\n\n'+block(confirmation),artifacts:[],
  links:[{destination:'files/retained.png',file:{id:'retained-attachment',name:'retained.png'},image:hostImages['local-chat-file:synthetic']}]};
 const result = (turnKey, media, kind = 'tool') => ({id:media.id,turnKey,kind,status:'completed',text:'',details:'',media:{images:[media]},artifacts:[]});
 const row = () => document.querySelector('[data-message-id="'+id+'"]');
 const card = index => row()?.querySelectorAll('.chat-a2ui-surface')[index];
 const button = label => row()?.querySelector('button[aria-label="'+label+'"]');
 const image = (alt,index = 0) => card(index)?.querySelector('.chat-a2ui-image[alt="'+alt+'"]');
 const wait = async (label,predicate) => {
  const deadline = performance.now()+4500;
  while (!predicate()) {
   if (performance.now()>deadline) throw Error(label);
   await new Promise(resolve => setTimeout(resolve,20));
  }
 };
 window.fixtureTarget = id;
 window.fixtureA2uiImageRead = (method, id, bytes) => {
  reads.push({method,id});
  if (!hostImages[id]) throw Error('Unknown synthetic media handle: '+id);
  return bytes[id === 'local-chat-file:synthetic' ? 0 : 1];
 };
 window.fixtureA2uiLinkOpen = url => { opened.push(url); };
 try {
  Object.assign(snapshot,{items:[result('previous-turn',hostImages['other-turn']),result(id,hostImages['synthetic-generated']),
   result(id,hostImages['synthetic-upload'],'user'),assistant],phase:'completed',currentTurn:'',activity:null,canSend:true});
  revision++;
  await wait('inline and relative sources decoded',() => image('Selected picture')?.naturalWidth === 144 &&
   image('Green mountain landscape')?.naturalWidth === 180);
  if (!image('Selected picture').src.startsWith('data:image/svg+xml,') ||
      new URL(image('Green mountain landscape').src).pathname !== '/companion-landscape.svg' ||
      !card(0).querySelector('.chat-a2ui-section-title strong') ||
      !button('Show inline sample')?.querySelector('path')) throw Error('Image source, Markdown or SVG path differs');
  checks.push('inline data, author relative URL, Text Markdown, icon-only accessible name and SVG path');
  const iconBefore = card(0).querySelector('.chat-a2ui-icon svg').outerHTML;
  button('Show remote sample').click();
  await wait('bound URL changed to cross-origin remote image',() => image('Selected picture')?.currentSrc === remote &&
   image('Selected picture')?.naturalWidth === 180);
  if (card(0).querySelector('.chat-a2ui-icon svg').outerHTML === iconBefore) throw Error('Bound named icon did not change');
  await wait('authorized media decoded in original chat',() => ['Authorized attachment','Generated in this turn',
   'Uploaded in this turn','Historic avatar'].every(alt => image(alt,1)?.naturalWidth > 0));
  if (!image('Historic avatar',1).currentSrc.startsWith('data:image/svg+xml')) throw Error('Historic avatar did not resolve');
  await wait('unowned reference shows unavailable media without discarding the surface',
   () => [...card(1).querySelectorAll('.chat-a2ui-image-fallback')].some(element=>element.textContent==='Outside turn'));
  if (image('Private path',1) || image('Outside turn',1) || image('Private API',1) ||
      !reads.some(call => call.method === 'LocalChatImage' && call.id === 'local-chat-file:synthetic') ||
      !reads.some(call => call.method === 'MediaImage' && call.id === 'synthetic-generated') ||
      reads.filter(call => call.id === 'other-turn').length !== 1) throw Error('Media authority was not respected');
  checks.push('cross-origin HTTP pixels, reactive URL and icon, retained link, generated image, user attachment, historic alias, file/API and cross-turn rejection');
  button('Open synthetic link').click();
  if (opened.length) throw Error('Synthetic click opened an external link');
  button('Open synthetic link').focus();
  window.webkit.messageHandlers.mediaKeyboard.postMessage('enter');
  await wait('trusted Enter activated existing link bridge',() => opened.length === 1 && opened[0] === remote);
  if (sendCount !== initialSendCount) throw Error('Example submitted a message');
  if (innerWidth < 500 && getComputedStyle(card(0).querySelector('[data-narrow=stack]')).flexDirection !== 'column') {
   throw Error('Media example did not stack at narrow width');
  }
  checks.push('native keyboard opened only a synthetic link through the bridge, no chat send');
  for (const old of document.querySelectorAll('[data-message-id]:not([data-message-id="'+id+'"])')) old.hidden = true;
  row().scrollIntoView({block:'start'});
  window.fixtureExpected = {ok:true,checks,viewport:innerWidth,reads,opened,decoded:[...row().querySelectorAll('.chat-a2ui-image')].map(
   img=>({alt:img.alt,width:img.naturalWidth,height:img.naturalHeight}))};
 } catch (error) {window.fixtureExpected = {ok:false,error:String(error),checks,reads,opened};}
};
`;
