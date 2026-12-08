import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  attachmentMenuDescription,
  botMenuPlugins,
  createMenuPluginStore,
  mergeMenuPlugins,
  nativeMenuPlugins,
  sameMenuPlugins,
} from '../frontend/src/attachment-menu-model.ts';
import { ATTACHMENT_MENU_MAX_WIDTH, attachmentMenuLayout } from '../frontend/src/attachment-menu-layout.ts';

function deferred() {
  let resolve, reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

test('menu lists enabled packages and native plugins as packages, not their individual skills', () => {
  const bot = botMenuPlugins([
    { id: 'notion', title: 'Notion', description: 'Notes and tasks', installed: true, enabled: true, status: 'enabled' },
    { id: 'old', title: 'Old', description: '', installed: true, enabled: false, status: 'disabled' },
    { id: 'broken', title: 'Broken', description: '', installed: true, enabled: true, status: 'failed' },
  ]);
  const native = nativeMenuPlugins([
    { id: 'native-notion', name: 'Notion', description: 'Native', source: 'codex' },
    { id: 'native-notion', name: 'Notion', description: 'Duplicate', source: 'codex' },
    { id: 'other', name: 'Other', description: '', source: 'caelis' },
  ]);
  assert.deepEqual(bot.map(item => item.id), ['bot-plugin:notion']);
  assert.deepEqual(native.map(item => item.id), ['codex-plugin:native-notion']);
  assert.equal(bot[0].source, 'bot');
  const merged = mergeMenuPlugins(bot, native);
  assert.deepEqual(merged.map(item => [item.id, item.source]), [
    ['bot-plugin:notion', 'bot'],
    ['codex-plugin:native-notion', 'codex'],
  ]);
});

test('Bot plugin display names follow the selected language without changing package IDs', () => {
  const items = [{ id: 'fixture-plugin', title: 'Computer Use', titleZh: '电脑操控', description: 'Desktop access', installed: true, enabled: true, status: 'enabled' }];
  assert.deepEqual(botMenuPlugins(items, 'zh-CN').map(item => [item.id, item.name]), [['bot-plugin:fixture-plugin', '电脑操控']]);
  assert.equal(botMenuPlugins(items, 'en-US')[0].name, 'Computer Use');
});

test('cold open waits for both async sources regardless of return order and emits one stable merged list', async () => {
  const botItems = [
    { id: 'calendar', title: 'Calendar', titleZh: '日历', description: 'Read schedule', installed: true, enabled: true, status: 'ready' },
  ];
  const codexItems = [
    { id: 'github', name: 'GitHub', description: 'Inspect pull requests', source: 'codex' },
  ];

  // Order A: Codex resolves first, Bot resolves later — must not settle until Bot finishes.
  const storeA = createMenuPluginStore();
  assert.equal(storeA.cached('zh-CN'), null);
  const botA = deferred(), nativeA = deferred();
  let settledA = false;
  const loadA = storeA.load('zh-CN', { loadBot: () => botA.promise, loadNative: () => nativeA.promise }).then(r => {
    settledA = true;
    return r;
  });
  nativeA.resolve(codexItems);
  await Promise.resolve();
  await Promise.resolve();
  assert.equal(settledA, false, 'Codex finishing first must not emit a partial batch');
  assert.equal(storeA.cached('zh-CN'), null);
  botA.resolve({ items: botItems });
  const resA = await loadA;
  assert.equal(resA.stale, false);

  // Order B: Bot resolves first, Codex resolves later — must produce the exact same order.
  const storeB = createMenuPluginStore();
  const botB = deferred(), nativeB = deferred();
  let settledB = false;
  const loadB = storeB.load('zh-CN', { loadBot: () => botB.promise, loadNative: () => nativeB.promise }).then(r => {
    settledB = true;
    return r;
  });
  botB.resolve({ items: botItems });
  await Promise.resolve();
  await Promise.resolve();
  assert.equal(settledB, false, 'Bot finishing first must not emit a partial batch');
  nativeB.resolve(codexItems);
  const resB = await loadB;
  assert.equal(resB.stale, false);

  assert.deepEqual(resA.plugins, resB.plugins);
  assert.deepEqual(resA.plugins.map(p => [p.id, p.name, p.source]), [
    ['bot-plugin:calendar', '日历', 'bot'],
    ['codex-plugin:github', 'GitHub', 'codex'],
  ]);
});

test('re-open uses cached merged snapshot immediately and refreshes atomically without stale overwrites', async () => {
  const store = createMenuPluginStore();
  const initialBot = [{ id: 'notes', title: 'Notes', description: 'Search notes', installed: true, enabled: true, status: 'enabled' }];
  const initialCodex = [{ id: 'linear', name: 'Linear', description: 'Track issues', source: 'codex' }];
  await store.load('en-US', {
    loadBot: async () => ({ items: initialBot }),
    loadNative: async () => initialCodex,
  });

  // Re-open reads the cached merged snapshot synchronously.
  const cached = store.cached('en-US');
  assert.ok(cached);
  assert.deepEqual(cached.map(p => p.id), ['bot-plugin:notes', 'codex-plugin:linear']);

  // Background refresh returning identical data compares equal (no flash/update).
  const refreshSame = await store.load('en-US', {
    loadBot: async () => ({ items: initialBot }),
    loadNative: async () => initialCodex,
  });
  assert.equal(sameMenuPlugins(cached, refreshSame.plugins), true);

  // Overlapping refreshes discard stale older responses.
  const slowBot = deferred(), slowNative = deferred();
  const staleLoad = store.load('en-US', { loadBot: () => slowBot.promise, loadNative: () => slowNative.promise });
  const freshLoad = await store.load('en-US', {
    loadBot: async () => ({ items: [] }),
    loadNative: async () => initialCodex,
  });
  assert.equal(freshLoad.stale, false);
  assert.deepEqual(freshLoad.plugins.map(p => p.id), ['codex-plugin:linear']);
  slowBot.resolve({ items: initialBot });
  slowNative.resolve(initialCodex);
  const late = await staleLoad;
  assert.equal(late.stale, true);
  assert.deepEqual(store.cached('en-US')?.map(p => p.id), ['codex-plugin:linear']);
});

test('single-source availability works cleanly when either Bot or Codex fails, is pending, or is empty', async () => {
  const botOnly = createMenuPluginStore();
  const resBotOnly = await botOnly.load('en-US', {
    loadBot: async () => ({
      items: [{ id: 'docs', title: 'Docs', description: 'Read docs', installed: true, enabled: true, status: 'enabled' }],
    }),
    loadNative: async () => { throw new Error('codex unavailable'); },
  });
  assert.deepEqual(resBotOnly.plugins.map(p => p.id), ['bot-plugin:docs']);

  const codexOnlyReject = createMenuPluginStore();
  const resCodexReject = await codexOnlyReject.load('en-US', {
    loadBot: async () => { throw new Error('bot store unavailable'); },
    loadNative: async () => [{ id: 'figma', name: 'Figma', description: 'Inspect frames', source: 'codex' }],
  });
  assert.deepEqual(resCodexReject.plugins.map(p => p.id), ['codex-plugin:figma']);

  const codexOnlyPending = createMenuPluginStore();
  const resCodexPending = await codexOnlyPending.load('en-US', {
    loadBot: async () => ({
      syncState: 'pending',
      items: [{ id: 'docs', title: 'Docs', description: 'Pending', installed: true, enabled: true, status: 'enabled' }],
    }),
    loadNative: async () => [{ id: 'figma', name: 'Figma', description: 'Inspect frames', source: 'codex' }],
  });
  assert.deepEqual(resCodexPending.plugins.map(p => p.id), ['codex-plugin:figma']);

  const neither = createMenuPluginStore();
  const resNeither = await neither.load('en-US', {
    loadBot: async () => { throw new Error('offline'); },
    loadNative: async () => { throw new Error('offline'); },
  });
  assert.deepEqual(resNeither.plugins, []);
});

test('popover widens up to 440px for single-row copy, clamps on narrow windows, and never overlaps the input', () => {
  const anchor = { left: 40, top: 568, bottom: 630, width: 560 };
  const menu = attachmentMenuLayout(anchor, { width: 640, height: 700 }, 360);
  assert.equal(menu.width, ATTACHMENT_MENU_MAX_WIDTH);
  assert.equal(menu.width, 440);
  assert.equal(menu.height, 360);
  assert.ok(menu.top + menu.height < anchor.top);
  assert.equal(menu.left, anchor.left);

  const narrowComposer = attachmentMenuLayout({ ...anchor, left: 20, width: 280 }, { width: 640, height: 700 }, 200);
  assert.equal(narrowComposer.width, 280);

  const narrow = attachmentMenuLayout({ ...anchor, left: 15, top: 90, bottom: 152, width: 270 }, { width: 300, height: 300 }, 360);
  assert.ok(narrow.left >= 12 && narrow.left + narrow.width <= 288);
  assert.equal(narrow.height, 70);
  assert.ok(narrow.top + narrow.height < 90);
  assert.ok(narrow.top >= 12);

  const fileOnly = attachmentMenuLayout(anchor, { width: 640, height: 700 }, 48);
  assert.equal(fileOnly.width, 440);
  assert.ok(fileOnly.top + fileOnly.height < anchor.top);
});

test('short descriptions remain a single useful preview', () => {
  assert.equal(attachmentMenuDescription('First sentence. Second sentence.'), 'First sentence.');
  assert.ok(attachmentMenuDescription('Long '.repeat(30)).length <= 72);
});
