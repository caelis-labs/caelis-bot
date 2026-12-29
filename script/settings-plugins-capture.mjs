import {readFileSync as read,mkdirSync} from 'node:fs';
import assert from 'node:assert/strict';

// Opt-in desktop-settings-preview regression. Start script/desktop-settings-preview.mjs
// with a URL file, then pass that file, a Playwright module path and its headless shell.
// Only the synthetic Wails transport on loopback is used.
const [urlFile,playwright,shell,out='.cache/settings-images']=process.argv.slice(2);
if(!shell)throw Error('Expected preview URL file, Playwright module and headless shell');
const {chromium}=await import(playwright);
mkdirSync(out,{recursive:true});
const url=read(urlFile,'utf8').trim();
assert.match(url,/^http:\/\/(127\.0\.0\.1|localhost):\d+\/desktop-settings-preview\.html$/);
assert.match(shell,/\/(chrome-headless-shell|headless_shell)$/);
const browser=await chromium.launch({headless:true,executablePath:shell});
try{
const page=await browser.newPage({viewport:{width:1040,height:735}});
page.setDefaultTimeout(5500);
const errors=[];
page.on('pageerror',error=>errors.push(error));
await page.route('**/*',route=>new URL(route.request().url()).origin===new URL(url).origin?route.continue():route.abort());
const items=['brave-search','github','notion','obsidian','amap','tencent-docs','demo'].map((id,i)=>{
 const dir='internal/plugins/packages/'+id;
 const {description,version}=i===6?{description:'A local skill',version:'1.0'}:JSON.parse(read(dir+'/plugin.json'));
 const title=['Brave Search','GitHub','Notion','Obsidian','高德地图','腾讯文档','Demo'][i];
 const connection=[
  {kind:'api-key',trustCA:true},
  {kind:'oauth-or-token',oauthAvailable:true,installUrl:'https://example.org/install',mode:'oauth',state:'configured',stored:true},
  {kind:'oauth',state:'configured',stored:true},null,{kind:'api-key'},{kind:'token'},{kind:'oauth'}][i];
 return {id,title,description,version,
  icon:i<6?'data:image/png;base64,'+read(dir+'/assets/logo.png','base64'):undefined,
  installed:i<6,enabled:i<6,status:i===6?'available':connection&&!connection.stored?'needs_connection':'enabled',
  publisher:title,publisherUrl:'https://example.org/',sourceUrl:'https://example.org/',
  connection:connection&&{state:'not_configured',helpUrl:'https://example.org/help',...connection},
  skills:i===3?[{id,name:'Notes',description}]:[],mcpServers:i===3?[]:[{id,name:id,description}]
 };
});
await page.addInitScript(items=>{
 Object.defineProperty(navigator,'platform',{value:'MacIntel'});
 let revision=1;
 const snapshot=()=>structuredClone({items,revision:revision++});
 const prefs={enabled:true,includeBot:true},shortcuts=[{enabled:true,key:'KeyS',meta:true,shift:true},{enabled:true,key:'KeyP',meta:true,shift:true}];
 const save=(i,k)=>{if(k.enabled&&k.key===shortcuts[1-i].key)throw Error('synthetic conflict');shortcuts[i]=k;return state(i)};
 const state=i=>({shortcut:shortcuts[i],registered:shortcuts[i].enabled});
 const update=(id,props)=>{Object.assign(items.find(i=>i.id===id).connection,props);return snapshot()};
 window.fixtureProfileMethods={
  Plugins:snapshot,
  PluginOAuthStart:id=>update(id,{state:'pending',userCode:id==='github'?'TEST-ONLY':undefined}),
  PluginOAuthCancel:id=>update(id,{state:items.find(i=>i.id===id).connection.stored?'configured':'not_configured',userCode:undefined}),
  PluginConnection:(id,key,ca,clear)=>{
   if(id==='brave-search')throw Error('synthetic failure');
   return update(id,{state:clear?'not_configured':'configured',mode:'token',stored:!clear});
  },
  PluginSkillDetail:()=>({body:'Test skill'}),
  PluginServerDetail:()=>({state:'connected',tools:[{name:'Read notes'}]}),
  PluginAction:(id,a)=>{const item=items.find(i=>i.id===id);item.enabled=item.installed=a==='install';item.status=item.installed?'needs_connection':'available';return snapshot()},
  CapturePreferences:()=>({...prefs}),
  FeatureCapabilities:()=>({capture:{available:true,enabled:prefs.enabled}}),
  SetCaptureEnabled:v=>{prefs.enabled=v;return {...prefs}},
  SetCaptureIncludeBot:v=>{prefs.includeBot=v;return {...prefs}},
  CaptureShortcutSettings:()=>state(0),PasteShortcutSettings:()=>state(1),
  SaveCaptureShortcut:v=>save(0,v),SavePasteShortcut:v=>save(1,v)
 };
},items);
const l=s=>page.locator(s),click=s=>l(s).click(),key=k=>page.keyboard.press(k),row=id=>'.plugin-row-open[data-id="'+id+'"]';
const go=async(section,theme='light',lang='zh-CN',width=1040,height=735)=>{
 await page.setViewportSize({width,height});
 await page.goto(url+'?section='+section+'&theme='+theme+'&lang='+lang);
 await l(section==='plugins'?row('github'):'kbd').first().waitFor()};
async function shot(name){
 await page.evaluate(()=>document.fonts.ready);
 await page.screenshot({path:out+'/'+name+'.png',animations:'disabled'});
 assert.deepEqual(await page.evaluate(()=>[...document.querySelectorAll('.settings-content,.settings-toolbar,.setting-row,.plugin-row-open,.plugin-connect,.plugin-detail')].filter(el=>el.scrollWidth>el.clientWidth+1).map(el=>el.className)),[],name);
}
 await go('plugins');
 await click('.plugin-filter input');
 await shot('list');
 await click(row('github'));
 await shot('github');
 await go('plugins','dark','zh-CN',640,680);
 await click(row('notion'));
 await shot('notion');
 await click('.plugin-connect > button');
 await page.getByText('等待浏览器授权').waitFor();
 assert.equal(await l('.plugin-device-code').count(),0);
 await click('.plugin-connect button:not(.plugin-link)');
 await go('plugins','light','en',640,620);
 await click(row('brave-search'));
 await click('.plugin-connect-start');
 await l('.plugin-ca-input textarea').waitFor();
 await shot('key');
 await l('input[type=password]').fill('fixture');
 await click('.plugin-connect-editor-actions .primary');
 await l('.plugin-connect [role=alert]').waitFor();
 assert.equal(await l('input[type=password]').inputValue(),'fixture');
 assert(!(await l('.plugin-connect').innerText()).includes('synthetic failure'));
 await go('extras');
 await shot('capture');
 await go('extras','dark','en',600,620);
 await shot('narrow');
 const focus=selector=>l(selector).evaluate(e=>document.activeElement===e);
 const scroll=()=>l('.settings-content').evaluate(e=>e.scrollTop);

 // Both keyboard and breadcrumb returns preserve the originating filtered list.
 await go('plugins','light','en',640,350);
 await l('.plugin-filter input').press('Space');
 assert.equal(await l('.plugin-row').count(),6);
 assert.equal(await l('.plugin-row-status').count(),3);
 const target=row('tencent-docs');
 await l(target).focus();const pos=await scroll();
 assert(pos>0);
 await key('Enter');
 await l('.plugin-detail h1').waitFor();
 assert(await focus('.plugin-detail h1'));
 assert.equal(await scroll(),0);
 await key('Escape');
 await l(target).waitFor();
 assert(await focus(target));
 assert.equal(await scroll(),pos);
 assert(await l('.plugin-filter input').isChecked());
 await click(target);
 await click('.settings-breadcrumbs li:nth-child(2) button');
 assert.equal(await scroll(),pos);

 // An installed package can change authorization without reinstalling.
 await go('plugins');
 await click(row('github'));
 assert.equal(await l('.plugin-contribution small').count(),0);
 await click('.plugin-info summary');
 assert.equal(await l('.plugin-info button').count(),2);
 await l('.plugin-more').press('Enter');
 await l('.settings-action-menu [role=menu]').waitFor();
 await key('ArrowDown');
 await key('Escape');
 await l('.settings-action-menu [role=menu]').waitFor({state:'hidden'});
 assert(await l('.plugin-detail').isVisible());
 await click('.plugin-connect-start');
 await l('input[type=password]').fill('fixture');
 await key('Escape');
 assert(await l('input[type=password]').isVisible());
 await click('.plugin-connect-editor-actions button:first-child');
 await page.waitForSelector('.plugin-connect-start:focus');
 await click('.plugin-connect > button:not(.plugin-connect-start)');
 await l('.plugin-device-code').waitFor();
 await click('.plugin-connect button:not(.plugin-link)');
 await click('.plugin-info summary');
 await click('.plugin-more');
 await page.getByRole('menuitem',{name:'移除授权'}).click();
 await page.getByText('在浏览器中连接',{exact:true}).waitFor();
 await shot('github-setup');
 await click('.plugin-connect-start');
 await l('input[type=password]').fill('fixture');
 await click('.plugin-connect-editor-actions .primary');
 await l('.plugin-tool').waitFor();
 await key('Escape');
 await l('.plugin-credential-row small').waitFor();
 await click('.plugin-more');
 await page.getByRole('menuitem',{name:'移除凭据'}).click();
 await l('.plugin-credential-row small').waitFor({state:'hidden'});
 await key('Escape');
 await click(row('obsidian'));
 await click('.plugin-contribution');
 await l('.plugin-skill-body').waitFor();
 await key('Escape');
 await key('Escape');
 await click(row('demo'));
 assert.equal(await l('.plugin-connect button.primary').count(),0);
 await click('.plugin-primary');
 await click('.plugin-connect .primary');
 await click('.plugin-connect button:not(.plugin-link)');
 await click('.plugin-more');
 await page.getByRole('menuitem',{name:'卸载'}).click();
 await page.getByRole('dialog').getByRole('button',{name:'卸载',exact:true}).click();
 await l(row('demo')).waitFor();

 // Rejected shortcut edits must leave both saved bindings intact.
 await go('extras');const edits=l('.shortcut-inline button:first-of-type');
 await edits.first().press('Enter');
 await key('Shift+Meta+p');
 await l('.shortcut-setting [role=status]').waitFor();
 assert.deepEqual(await l('kbd').allTextContents(),['⇧⌘S','⇧⌘P']);
 await edits.first().press('Enter');
 await key('Shift+Meta+x');
 await page.getByText('⇧⌘X').waitFor();
 await edits.last().press('Enter');
 await key('Shift+Meta+v');
 await page.getByText('⇧⌘V').waitFor();
 // Keep Space down through the next paint while a shortcut has just been saved.
 await l('#capture-include-bot').focus();
 await page.keyboard.down('Space');
 await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(resolve)));
 assert(await focus('#capture-include-bot'));
 await page.keyboard.up('Space');
 await l('#capture-include-bot:not(:checked):enabled').waitFor();
 await l('#capture-enabled').press('Space');
 await l('.capture-options').waitFor({state:'hidden'});
 await shot('off');
 await l('#capture-enabled').press('Space');
 await page.getByText('⇧⌘V').waitFor();
 assert.equal(await l('#capture-include-bot').isChecked(),false);
 assert.deepEqual(await l('kbd').allTextContents(),['⇧⌘X','⇧⌘V']);
 await shot('custom');
 await l('.shortcut-inline button:last-child').last().press('Enter');
 await l('.shortcut-unset').waitFor();
 await edits.first().press('Enter');
 await key('Escape');
 await page.waitForSelector('.shortcut-icon:focus');
 assert(!(await l('.capture-options').innerText()).match(/F[13]/));
 assert.deepEqual(errors,[]);
 console.log('Plugin and screenshot settings passed');
}finally{await browser.close()}
