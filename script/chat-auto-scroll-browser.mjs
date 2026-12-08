// Production History / ContextWindow / WebApp auto-scroll regression check.
// Uses synthetic snapshots and transport only; no Worker or model is started.
// Usage:
//   WORKER_PEER_PLAYWRIGHT_MODULE=/path/to/playwright/index.mjs node script/chat-auto-scroll-browser.mjs
// Optional:
//   CHAT_SCROLL_BROWSERS=webkit,chromium
//   CHAT_SCROLL_SURFACES=desktop,web
//   CHAT_SCROLL_BASELINE=1 (report failures without exiting non-zero)
//   CHAT_SCROLL_TRACE=1 (print measurements as they happen)
import {createServer} from 'vite';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {pathToFileURL} from 'node:url';

const pwModule = process.env.WORKER_PEER_PLAYWRIGHT_MODULE;
if (!pwModule) {
 throw new Error('Set WORKER_PEER_PLAYWRIGHT_MODULE to a local Playwright index.mjs path');
}
const pw = await import(pathToFileURL(pwModule).href);
const browsers = (process.env.CHAT_SCROLL_BROWSERS || 'webkit,chromium').split(',').map(s => s.trim()).filter(Boolean);
const surfaces = (process.env.CHAT_SCROLL_SURFACES || 'desktop,web').split(',').map(s => s.trim()).filter(Boolean);
const baseline = process.env.CHAT_SCROLL_BASELINE === '1';
const image = `data:image/png;base64,${readFileSync('frontend/public/portraits/caelis-sage-v2/poster.png').toString('base64')}`;

const syntheticRuntime = `
export const Call = {
 ByName: (name, ...args) => window.__fixtureCall(name.split('.').pop(), args)
};
export const Events = { On: () => () => {}, Emit: () => {} };
export const Window = {};
export const System = {};
`;

const server = await createServer({
 root: resolve('frontend'),
 configFile: resolve('vite.config.ts'),
 cacheDir: resolve('.cache/chat-auto-scroll-vite'),
 server: { host: '127.0.0.1', port: 0, strictPort: false, hmr: false },
 plugins: [{
  name: 'chat-auto-scroll-fixture',
  configureServer(s) {
   s.middlewares.use((req, res, next) => {
    if (req.url?.split('?')[0] === '/wails/runtime.js') {
     res.setHeader('Content-Type', 'application/javascript');
     res.end(syntheticRuntime);
     return;
    }
    next();
   });
  },
 }],
});

await server.listen();
const origin = `http://127.0.0.1:${server.httpServer.address().port}`;

async function runCase(browserName, surface) {
 const web = surface === 'web';
 const browser = await pw[browserName].launch({ headless: true });
 const context = await browser.newContext({ viewport: { width: 1120, height: 640 }, deviceScaleFactor: 2 });
 const page = await context.newPage();
 page.setDefaultTimeout(15000);
 const pageErrors = [];
 page.on('pageerror', err => pageErrors.push(err.message));

 const msg = (id, kind, text, fields = {}) => ({
  id, kind, text, turnKey: 'old', status: 'completed', artifacts: [], seenAt: 1700000000000000, ...fields,
 });
 const history = Array.from({ length: 24 }, (_, i) =>
  msg(`hist-${i}`, i % 2 ? 'assistant' : 'user', `历史消息 #${i}：用于撑开主聊天区域滚动高度的合成会话记录。`)
 );

 let draft = { revision: 1, text: '', referenceIds: [], referencePositions: [], notice: '' };
 let state = {
  revision: 1, processEpoch: `auto-scroll-${browserName}-${surface}`, connection: 'ready', phase: 'idle', currentTurn: '',
  canInterrupt: false, canSteer: false, canSend: true, activity: null,
  items: [...history], approvals: [], reviews: [], references: [], hasEarlier: false,
  lastReceipt: { id: '', outcome: '', message: '' }, botStatus: '', message: '',
 };
 let reads = 0;
 let turnSeq = 0;
 let submitGate;
 let imageGate;

 const saveDraft = (req) => {
  draft = { ...draft, revision: draft.revision + 1, text: req.text ?? '', referenceIds: req.referenceIds ?? [], referencePositions: req.referencePositions ?? [], quoted: req.quoted ?? null };
  return structuredClone(draft);
 };

 const submitReq = async (req) => {
  await submitGate;
  const turnKey = `turn-submit-${++turnSeq}`;
  const userItem = msg(`user-${req.id}`, 'user', req.text, { requestId: req.id, turnKey, status: 'completed' });
  draft = { ...draft, revision: draft.revision + 1, text: '', referenceIds: [], referencePositions: [], quoted: null };
  state = {
   ...state, revision: state.revision + 1, phase: 'working', currentTurn: turnKey,
   canInterrupt: true, canSteer: true, canSend: false,
   activity: { kind: 'read', target: 'frontend/src/Panel.tsx' },
   items: [...state.items, userItem],
   lastReceipt: { id: req.id, outcome: 'accepted', message: '' },
  };
  return { id: req.id, outcome: 'accepted', message: '' };
 };

 if (web) {
  await page.addInitScript(() => { window.EventSource = class extends EventTarget { close() {} }; });
  await page.route('**/api/v1/**', async route => {
   const path = new URL(route.request().url()).pathname;
   const json = value => route.fulfill({ json: { value } });
   if (path === '/api/v1/bootstrap') return route.fulfill({ json: { csrf: 'fixture', version: 'FIXTURE-auto-scroll', capabilities: {} } });
   if (path === '/api/v1/composer/claim') return route.fulfill({ json: { editing: true, epoch: 'fixture' } });
   if (path === '/api/v1/connections/setup-overview') return json({ hasRuntimeChoice: true });
   if (path === '/api/v1/preferences/language-preferences') return json({ preference: 'zh-CN', locale: 'zh-CN', revision: 1 });
   if (path === '/api/v1/preferences/appearance') return json({ revision: 1, selection: { character: 'builtin:caelis', avatar: 'follow' }, model: '', avatar: '', key: 'builtin:caelis' });
   if (path === '/api/v1/preferences/display-preferences') return json({ theme: 'dark', motion: 'system', revision: 1 });
   if (path === '/api/v1/plugins/plugins') return json({ items: [] });
   if (path === '/api/v1/conversation/draft') return json(structuredClone(draft));
   if (path === '/api/v1/conversation/save-draft') return json(saveDraft(route.request().postDataJSON().args[0]));
   if (path === '/api/v1/files/draft-files') return json([]);
   if (path === '/api/v1/tasks/worker-list') return json([]);
   if (path === '/api/v1/conversation/chat-snapshot') { reads++; return json({ changed: true, snapshot: structuredClone(state) }); }
   if (path === '/api/v1/conversation/composer-snapshot') return json(structuredClone(state));
   if (path === '/api/v1/conversation/submit') return json(await submitReq(route.request().postDataJSON().args[0]));
   if (path === '/api/v1/connections/media-image') { await imageGate; return json(image); }
   return json({});
  });
 } else {
  await page.exposeFunction('__fixtureCall', (method, args) => {
   switch (method) {
    case 'HistoryVisible': return true;
    case 'SurfaceMounted': case 'SurfaceReady': case 'FallbackAppearance': case 'OpenWorkerTask': return null;
    case 'LanguagePreferences': return { preference: 'zh-CN', locale: 'zh-CN', revision: 1 };
    case 'Appearance': return { revision: 1, selection: { character: 'builtin:caelis', avatar: 'follow' }, model: '', avatar: '', key: 'builtin:caelis' };
    case 'DisplayPreferences': return { theme: 'dark', motion: 'system', revision: 1 };
    case 'Draft': return structuredClone(draft);
    case 'SaveDraft': return saveDraft(args[0]);
    case 'DraftFiles': case 'NativePlugins': case 'WorkerList': return [];
    case 'Plugins': return { items: [] };
    case 'LocalChatSnapshot': case 'ChatSnapshot': reads++; return { changed: true, snapshot: structuredClone(state) };
    case 'Snapshot': return structuredClone(state);
    case 'Submit': return submitReq(args[0]);
    case 'MediaImage': return Promise.resolve(imageGate).then(() => image);
    default: return {};
   }
  });
 }

 await page.goto(web ? `${origin}/web.html#/chat` : `${origin}/?surface=context`);
 await page.locator('[data-message-id="hist-23"]').waitFor();
 await page.waitForFunction(() => {
  const el = document.querySelector('.chat-scroll');
  return el && el.hasAttribute('data-following') && Math.abs(el.scrollHeight - el.clientHeight - el.scrollTop) <= 1;
 });

 const waitReads = async (n = 2) => {
  const target = reads + n;
  const deadline = Date.now() + 7000;
  while (reads < target) {
   if (Date.now() > deadline) throw new Error('snapshot poll timeout');
   await page.waitForTimeout(40);
  }
  await page.waitForTimeout(100);
 };

 const settleFrame = () => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => setTimeout(resolve, 0))));

 const measure = async (step) => {
  await settleFrame();
  return page.evaluate((step) => {
   const el = document.querySelector('.chat-scroll');
   const lastMsg = [...document.querySelectorAll('.chat-content [data-message-id]')].at(-1);
   const lastBlock = lastMsg?.querySelector('.markdown-body > *:last-child') ?? lastMsg;
   const anchor = document.querySelector('[data-message-id="hist-18"]');
   const sr = el.getBoundingClientRect();
   const lr = lastBlock?.getBoundingClientRect();
   const btn = document.querySelector('.new-messages');
   return {
    step,
    top: Number(el.scrollTop.toFixed(1)),
    max: Number((el.scrollHeight - el.clientHeight).toFixed(1)),
    gap: Number((el.scrollHeight - el.clientHeight - el.scrollTop).toFixed(1)),
    following: el.hasAttribute('data-following'),
    unreadBtn: !!btn,
    lastVisible: lr ? lr.bottom > sr.top && lr.bottom <= sr.bottom + 1 : null,
    lastClipPx: lr ? Number((lr.bottom - sr.bottom).toFixed(1)) : null,
    anchorY: anchor ? Number(anchor.getBoundingClientRect().top.toFixed(1)) : null,
   };
  }, step);
 };

 const failures = [];
 const steps = [];
 const check = (cond, label) => { if (!cond) failures.push(label); };
 const record = async (label, expectFollow = true) => {
  const m = await measure(label);
  steps.push(m);
  if (process.env.CHAT_SCROLL_TRACE === '1') console.log(browserName, surface, JSON.stringify(m));
  if (expectFollow) {
   check(m.following, `${label}: expected data-following=true`);
   check(Math.abs(m.gap) <= 1.5, `${label}: scroll gap ${m.gap}px > 1.5px`);
   check(!m.unreadBtn, `${label}: unexpected new-messages button`);
   check(m.lastVisible === true, `${label}: last paragraph clipped by ${m.lastClipPx}px`);
  }
  return m;
 };

 // 1. Multiline draft at bottom must stay pinned.
 const editor = page.locator('.composer-editor');
 await editor.waitFor();
 await editor.click();
 await page.keyboard.type(
  '这个机制目前看没有意义，干扰作用偏大，完全清理掉注入以及相关逻辑。后续如果需要取名字或者强调风格，实际上可以直接跟Bot对话存放到MEMORY.md即可，不需要单独维护，目前的注入也非常不合适，也不需要给Bot默认名字。',
  { delay: 1 }
 );
 await page.waitForTimeout(120);
 await record('1-multiline-draft', true);

 // 2. Send message -> working progress.
 await page.keyboard.press('Enter');
 await waitReads(2);
 await record('2-send-working', true);
 const firstTurn = state.currentTurn;

 // 3. Progress message 1 + Worker card.
 const prog1 = msg('prog-1', 'assistant', '我会把初始化表单、首次介绍消息和三个后端的名字注入一起清理，并验证新用户能直接开始聊天、已有用户升级后不会重发介绍。', { turnKey: firstTurn, status: 'completed' });
 const workerCard = msg('task-start:w1', 'assistant', '移除 Bot 命名初始化及身份注入', {
  turnKey: firstTurn, status: 'completed', task: { id: 'w1', title: '移除 Bot 命名初始化及身份注入', status: 'working' },
 });
 state = { ...state, revision: state.revision + 1, items: [...state.items, prog1, workerCard] };
 await waitReads(2);
 await record('3-progress-and-worker-card', true);

 // 4. Multi-paragraph streaming reply -> same-line completion -> final bubble growth.
 const p1 = 'Worker 已接单，正在移除首次命名和描述表单、自动发送的介绍消息，以及 Codex、Caelis、ACP 三个后端的名字注入。新用户配置好连接后即可直接聊天，Bot 没有默认名字。';
 const p2 = '已有用户升级后，旧介绍不会补发，旧名字也不会自动写入 `MEMORY.md`，历史聊天和已有记忆保留。以后想取名或约定风格，直接对话写入即可。';
 const p3 = '完成后会自动核验首聊体验、历史聊天保留以及三个后端的指令构造，确认无多余提示。';
 const full2 = `${p1}\n\n${p2}`;

 for (const len of [40, p1.length, p1.length + 25, full2.length - 5]) {
  state = {
   ...state, revision: state.revision + 1,
   items: [...state.items.filter(i => i.id !== 'reply-2'), msg('reply-2', 'assistant', full2.slice(0, len), { turnKey: firstTurn, status: 'inProgress' })],
  };
  await waitReads(1);
 }
 await page.locator('[data-message-id="reply-2"]').getByText('约定风格').waitFor();
 await page.waitForTimeout(160);
 await record('4-stream-multiparagraph', true);

 // Same-line finalization + turn completion (triggers the WebKit <p> unmount clamp on unfixed main).
 state = {
  ...state, revision: state.revision + 1, phase: 'completed', currentTurn: '', canInterrupt: false, canSteer: false, canSend: true, activity: null,
  items: [...state.items.filter(i => i.id !== 'reply-2'), msg('reply-2', 'assistant', full2, { turnKey: firstTurn, status: 'completed' })],
 };
 await waitReads(2);
 await record('5-same-line-complete', true);

 // Final bubble grows with a 3rd paragraph.
 state = {
  ...state, revision: state.revision + 1,
  items: [...state.items.filter(i => i.id !== 'reply-2'), msg('reply-2', 'assistant', `${full2}\n\n${p3}`, { turnKey: firstTurn, status: 'completed' })],
 };
 await waitReads(2);
 await record('6-final-bubble-growth', true);

 // 5. Manual scroll up -> reading position stable + unread button appears on new content.
 const scroller = page.locator('.chat-scroll');
 await scroller.hover({ position: { x: 60, y: 80 } });
 await page.mouse.wheel(0, -420);
 await page.waitForFunction(() => !document.querySelector('.chat-scroll').hasAttribute('data-following'));
 const scrolledUp = await record('7-manual-scroll-up', false);
 check(!scrolledUp.following && scrolledUp.gap > 100 && !scrolledUp.unreadBtn, `7-manual-scroll-up: unexpected state ${JSON.stringify(scrolledUp)}`);

 const followUp1 = msg('reply-3', 'assistant', '后台 Worker 已更新进度：正在核验历史兼容并准备补充回归用例。\n\n这一段到达时，正在上翻阅读历史的用户视角不应被拉回底部。', { turnKey: 'turn-2', status: 'inProgress' });
 state = { ...state, revision: state.revision + 1, phase: 'working', currentTurn: 'turn-2', items: [...state.items, followUp1] };
 await waitReads(2);
 const whileReading = await record('8-new-message-while-reading', false);
 check(!whileReading.following, '8-new-message-while-reading: unexpectedly resumed following');
 check(whileReading.unreadBtn, '8-new-message-while-reading: missing new-messages button');
 check(Math.abs(whileReading.top - scrolledUp.top) <= 1 && Math.abs(whileReading.anchorY - scrolledUp.anchorY) <= 1,
  `8-new-message-while-reading: reading position shifted (top ${scrolledUp.top}->${whileReading.top}, anchorY ${scrolledUp.anchorY}->${whileReading.anchorY})`);

 // 6. Click "查看新消息 ↓" -> returns to bottom and resumes following future growth.
 await page.locator('.new-messages').click();
 await page.locator('[data-message-id="reply-3"]').getByText('不应被拉回底部').waitFor();
 await page.waitForFunction(() => {
  const el = document.querySelector('.chat-scroll');
  return el && el.hasAttribute('data-following') && Math.abs(el.scrollHeight - el.clientHeight - el.scrollTop) <= 1 && !document.querySelector('.new-messages');
 });
 await record('9-clicked-new-messages', true);

 state = {
  ...state, revision: state.revision + 1, phase: 'completed', currentTurn: '', canInterrupt: false, canSteer: false, canSend: true,
  items: [...state.items.slice(0, -1), { ...followUp1, text: followUp1.text + '\n\n点击“查看新消息”回到底部后，后续新增段落应自动跟随到底部并完整显示在可见区内。', status: 'completed' }],
 };
 await waitReads(2);
 await record('10-resumed-following-growth', true);

 // 7 & 8. Scrolled up + unread button visible -> edit multiline draft (position stable) ->
 // submit new prompt via Enter / Send button without clicking "查看新消息" ->
 // immediately pins to bottom, clears button, and keeps following streaming, Worker card & completion.
 for (const [index, submitMode] of [[11, 'enter'], [12, 'click']]) {
  const tag = `${index}-${submitMode}`;
  await scroller.hover({ position: { x: 60, y: 80 } });
  await page.mouse.wheel(0, -480);
  await page.waitForFunction(() => !document.querySelector('.chat-scroll').hasAttribute('data-following'));
  const upBeforeDraft = await record(`${tag}-scroll-up`, false);
  check(!upBeforeDraft.following && upBeforeDraft.gap > 100 && !upBeforeDraft.unreadBtn,
   `${tag}-scroll-up: unexpected state ${JSON.stringify(upBeforeDraft)}`);

  // Trigger unread prompt while scrolled up so we explicitly verify clearing the button on submit.
  const unreadNotice = msg(`unread-${submitMode}`, 'assistant', `后台同步完成（${submitMode} 场景前置新消息），此时应显示“查看新消息 ↓”且阅读位置不变。`, { turnKey: `pre-${submitMode}`, status: 'completed' });
  state = { ...state, revision: state.revision + 1, items: [...state.items, unreadNotice] };
  await waitReads(2);
  const unreadShown = await record(`${tag}-unread-shown`, false);
  check(!unreadShown.following && unreadShown.unreadBtn, `${tag}-unread-shown: expected detached + unread button`);
  check(Math.abs(unreadShown.top - upBeforeDraft.top) <= 1 && Math.abs(unreadShown.anchorY - upBeforeDraft.anchorY) <= 1,
   `${tag}-unread-shown: reading position shifted (top ${upBeforeDraft.top}->${unreadShown.top}, anchorY ${upBeforeDraft.anchorY}->${unreadShown.anchorY})`);

  // Edit a multiline draft while scrolled up; reading position and unread button must remain stable.
  await editor.click();
  await page.keyboard.type(
   `通过 ${submitMode} 提交的新 prompt：第一行确认编辑草稿时阅读位置稳定。`,
   { delay: 1 }
  );
  await page.keyboard.press('Shift+Enter');
  await page.keyboard.type(
   `第二行确认扩展多行输入框后不回弹，直接提交应无需点查看新消息即置底并清除按钮。`,
   { delay: 1 }
  );
  await page.waitForTimeout(120);
  const composerExpanded = await page.evaluate(() => !!document.querySelector('.compose-area.compose-expanded'));
  const afterDraft = await record(`${tag}-draft-kept-position`, false);
  check(composerExpanded && afterDraft.max > unreadShown.max, `${tag}-draft-kept-position: expected multiline composer expansion`);
  check(!afterDraft.following && afterDraft.unreadBtn, `${tag}-draft-kept-position: draft edit changed follow/unread state`);
  check(Math.abs(afterDraft.top - unreadShown.top) <= 1 && Math.abs(afterDraft.anchorY - unreadShown.anchorY) <= 1,
   `${tag}-draft-kept-position: draft edit shifted reading position (top ${unreadShown.top}->${afterDraft.top}, anchorY ${unreadShown.anchorY}->${afterDraft.anchorY})`);

  // Submit without clicking .new-messages (either via Enter or clicking the Send button).
  let releaseSubmit;
  submitGate = new Promise(resolve => { releaseSubmit = resolve; });
  if (submitMode === 'enter') {
   await page.keyboard.press('Enter');
  } else {
   const sendButton = page.locator('.composer-actions .send');
   await sendButton.waitFor();
   await sendButton.click();
  }
  await page.locator('[data-message-id^="outgoing:"]').waitFor();
  await record(`${tag}-submit-immediate-bottom`, true);
  releaseSubmit();

  await waitReads(2);
  check(await page.locator('.working-message').count() === 1, `${tag}-working-pinned: missing working indicator`);
  await record(`${tag}-working-pinned`, true);

  const activeTurn = state.currentTurn;
  const streamID = `stream-${submitMode}`;
  const cardID = `task-start:w-${submitMode}`;
  const s1 = `已收到 ${submitMode} 提交的新任务，正在启动后台 Worker 并同步流式进度。`;
  const s2 = `第二段流式内容用于验证从上翻态直接提交后，新回复与内联代码 \`ChatScroll\` 增长时底部始终贴齐可见区。`;
  const s3 = `最终段落与完成态到达后，末段保持完全可见且不误现“查看新消息 ↓”。`;

  // Stream initial progress -> Worker card -> multi-paragraph reply -> same-line complete -> final growth.
  state = {
   ...state, revision: state.revision + 1,
   items: [...state.items, msg(`${streamID}-prog`, 'assistant', s1, { turnKey: activeTurn, status: 'inProgress' })],
  };
  await page.locator(`[data-message-id="${streamID}-prog"]`).getByText('同步流式进度').waitFor();
  await record(`${tag}-stream-progress`, true);

  state = {
   ...state, revision: state.revision + 1,
   items: [
    ...state.items.slice(0, -1),
    msg(`${streamID}-prog`, 'assistant', s1, { turnKey: activeTurn, status: 'completed' }),
    msg(cardID, 'assistant', `核验 ${submitMode} 提交流程`, {
     turnKey: activeTurn, status: 'completed', task: { id: `w-${submitMode}`, title: `核验 ${submitMode} 提交流程`, status: 'working' },
    }),
   ],
  };
  await waitReads(2);
  await record(`${tag}-worker-card`, true);

  let reply = '';
  const start = await measure(`${tag}-before-reply`);
  for (let part = 1; part <= 8; part++) {
   const marker = `流式第 ${part} 段`;
   reply += `${reply ? '\n\n' : ''}${s2.repeat(3)} ${marker}`;
   state = {
    ...state, revision: state.revision + 1,
    items: [...state.items.filter(i => i.id !== streamID), msg(streamID, 'assistant', reply, { turnKey: activeTurn, status: 'inProgress' })],
   };
   await page.locator(`[data-message-id="${streamID}"]`).getByText(marker, {exact: false}).waitFor();
   await record(`${tag}-stream-${part}`, true);
   if (part === 3) {
    const clamp = await scroller.evaluate(async el => {
     // Flush the scroll write, then let the browser clamp the offset on an
     // intermediate layout that has reverted by the time scroll is delivered.
     for (let i = 0; i < 3; i++) await new Promise(requestAnimationFrame);
     const footer = el.parentElement.querySelector('footer');
     const before = el.scrollTop, height = el.clientHeight, display = footer.style.display;
     footer.style.display = 'none';
     const clamped = el.scrollTop;
     footer.style.display = display;
     return {before, clamped, height, restored: el.clientHeight};
    });
    check(clamp.clamped < clamp.before - 1 && clamp.height === clamp.restored,
     `${tag}-layout-clamp: fixture did not clamp and restore viewport: ${JSON.stringify(clamp)}`);
    await record(`${tag}-layout-clamp`, true);
   }
  }
  const streamed = await measure(`${tag}-stream-end`);
  check(streamed.max - start.max > await scroller.evaluate(el => el.clientHeight),
   `${tag}-stream-end: reply did not grow by more than one viewport`);

  state = {
   ...state, revision: state.revision + 1, phase: 'completed', currentTurn: '', canInterrupt: false, canSteer: false, canSend: true, activity: null,
   items: [...state.items.filter(i => i.id !== streamID), msg(streamID, 'assistant', reply, { turnKey: activeTurn, status: 'completed' })],
  };
  await waitReads(2);
  await record(`${tag}-completed-same-line`, true);

  state = {
   ...state, revision: state.revision + 1,
   items: [...state.items.filter(i => i.id !== streamID), msg(streamID, 'assistant', `${reply}\n\n${s3}`, { turnKey: activeTurn, status: 'completed' })],
  };
  await waitReads(2);
  await record(`${tag}-completed-final-growth`, true);

  let releaseImage;
  imageGate = new Promise(resolve => { releaseImage = resolve; });
  const imageID = `image-${submitMode}`;
  state = { ...state, revision: state.revision + 1, items: [...state.items, msg(imageID, 'tool', '', {
   turnKey: activeTurn, media: { images: [{ id: imageID, name: 'preview.png', width: 0, height: 0 }] },
  })] };
  const imageRow = page.locator(`[data-message-id="${imageID}"]`);
  await imageRow.locator('.media-thumbnail-loading').waitFor();
  const loading = await record(`${tag}-image-loading`, true);
  releaseImage();
  await imageRow.locator('img[alt="preview.png"]').evaluate(img => img.decode());
  const loaded = await record(`${tag}-image-loaded`, true);
  check(loaded.max > loading.max + 1, `${tag}-image-loaded: image did not increase scroll height`);
 }

 await scroller.focus();
 await page.keyboard.press('PageUp');
 await page.waitForFunction(() => {
  const el = document.querySelector('.chat-scroll');
  return !el.hasAttribute('data-following') && el.scrollHeight - el.clientHeight - el.scrollTop > el.clientHeight * 0.8;
 });
 await record('13-keyboard-page-up', false);
 await scroller.hover({ position: { x: 60, y: 80 } });
 await page.mouse.wheel(0, 1200);
 await page.waitForFunction(() => document.querySelector('.chat-scroll').hasAttribute('data-following'));
 await record('14-wheel-return-to-bottom', true);

 check(pageErrors.length === 0, `page errors: ${pageErrors.join('; ')}`);
 await browser.close();
 return { browserName, surface, steps, failures };
}

const summary = [];
try {
 for (const b of browsers) {
  for (const s of surfaces) {
   const res = await runCase(b, s);
   summary.push(res);
   console.log(`\n=== ${b} (${s}) ${res.failures.length ? 'FAIL' : 'PASS'} ===`);
   for (const step of res.steps) console.log(' ', JSON.stringify(step));
   if (res.failures.length) {
    console.log('  FAILURES:');
    for (const f of res.failures) console.log('   -', f);
   }
  }
 }
} finally {
 await server.close();
}

const totalFailures = summary.reduce((n, r) => n + r.failures.length, 0);
if (totalFailures > 0 && !baseline) process.exit(1);
