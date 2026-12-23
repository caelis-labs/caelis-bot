import assert from 'node:assert/strict';
import {after, test} from 'node:test';
import {createServer} from 'vite';
import React from 'react';
import {renderToStaticMarkup} from 'react-dom/server';
import {
 activeQuotaGroups,
 formatQuotaCredits,
 formatQuotaResetTime,
 formatQuotaWindowLabel,
 nextQuotaExpiryDelayMs,
 quotaCredits,
 quotaLevel,
 readSourceQuotas,
} from '../frontend/src/settings/runtime/source-quota.ts';

const server = await createServer({server: {middlewareMode: true, hmr: false}, appType: 'custom'});
const {SourceQuotaSummary} = await server.ssrLoadModule('/src/settings/runtime/SourceQuotaSummary.tsx');
const {translator} = await server.ssrLoadModule('/src/i18n/core.ts');
after(() => server.close());

test('activeQuotaGroups filters expired, malformed, and out-of-range windows while keeping 0% remaining', () => {
 const now = new Date('2026-12-18T01:12:08Z');
 const quota = {
  source: 'antigravity',
  observedAt: '2026-12-18T01:12:08Z',
  groups: [
   {
    name: 'Gemini Models',
    windows: [
     {id: 'gemini-5h', window: '5h', windowMinutes: 300, remainingPercent: 99, resetAt: '2026-12-18T06:11:01Z'},
     {id: 'expired', window: 'weekly', windowMinutes: 10080, remainingPercent: 50, resetAt: '2026-12-18T01:12:08Z'},
     {id: 'malformed', window: 'weekly', windowMinutes: 10080, remainingPercent: 50, resetAt: 'not-a-date'},
     {id: 'invalid-pct', window: '5h', windowMinutes: 300, remainingPercent: 105},
    ],
   },
   {
    name: 'Claude and GPT models',
    windows: [
     {id: '3p-5h', window: '5h', windowMinutes: 300, remainingPercent: 0},
     {id: '3p-weekly', window: 'weekly', windowMinutes: 10080, remainingPercent: 100},
    ],
   },
   {
    name: 'All Expired',
    windows: [{id: 'old', window: '5h', windowMinutes: 300, remainingPercent: 10, resetAt: '2026-12-17T00:00:00Z'}],
   },
  ],
 };
 const groups = activeQuotaGroups(quota, now);
 assert.equal(groups.length, 1);
 assert.equal(groups[0].name, 'Gemini Models');
 assert.equal(groups[0].windows.length, 1);
 assert.equal(groups[0].windows[0].remainingPercent, 99);
 assert.deepEqual(activeQuotaGroups({...quota,groups:quota.groups.slice(1)},now), []);
 assert.deepEqual(activeQuotaGroups({...quota,groups:[null,{name:'Gemini Models',windows:[null,{window:'monthly',remainingPercent:100}]}]},now), []);
 assert.deepEqual(activeQuotaGroups(null, now), []);
 assert.deepEqual(activeQuotaGroups({source: 'codex', groups: []}, now), []);
});

test('window labels, levels, reset formatting, and expiry delay stay localized and bounded', () => {
 const zh = translator('zh-CN').t;
 const en = translator('en').t;
 assert.equal(formatQuotaWindowLabel({window: '5h', windowMinutes: 300, remainingPercent: 80}, zh), '5 小时');
 assert.equal(formatQuotaWindowLabel({window: 'weekly', windowMinutes: 10080, remainingPercent: 66}, zh), '每周');
 assert.equal(formatQuotaWindowLabel({window: '5h', windowMinutes: 300, remainingPercent: 80}, en), '5h');
 assert.equal(formatQuotaWindowLabel({window: 'weekly', windowMinutes: 10080, remainingPercent: 66}, en), 'Weekly');
 assert.equal(quotaLevel(0), 'low');
 assert.equal(quotaLevel(10), 'low');
 assert.equal(quotaLevel(30), 'medium');
 assert.equal(quotaLevel(31), 'high');

 const now = new Date('2026-12-18T01:12:08Z');
 assert.equal(formatQuotaResetTime(undefined, 'zh-CN', now), '');
 assert.equal(formatQuotaResetTime('2026-12-18T01:12:08Z', 'zh-CN', now), '');
 assert.notEqual(formatQuotaResetTime('2026-12-18T03:00:00Z', 'zh-CN', now), '');
 assert.notEqual(formatQuotaResetTime('2026-12-20T02:23:53Z', 'en', now), '');

 const delay = nextQuotaExpiryDelayMs({
  codex: {source: 'codex', groups: [{id:'codex',name: 'Codex', windows: [{window: '5h', remainingPercent: 80, resetAt: '2026-12-18T01:13:08Z'}]}]},
  antigravity: {source: 'antigravity', groups: [{name: 'Gemini Models', windows: [{window: 'weekly', remainingPercent: 60, resetAt: '2026-12-20T01:12:08Z'}]}]},
 }, now.getTime());
 assert.equal(delay, 60500);
 assert.equal(nextQuotaExpiryDelayMs({antigravity:{source:'antigravity',groups:[{name:'Gemini Models',windows:[{window:'weekly',remainingPercent:0,resetAt:'2026-12-22T01:12:08Z'}]}]}},now.getTime()),86400000);
});

test('readSourceQuotas resolves sources independently and absorbs errors silently', async () => {
 const agy = Promise.withResolvers();
 const updates = [];
 const controller = new AbortController();
 const task = readSourceQuotas(async (method, source) => {
  assert.equal(method, 'ModelSourceQuota');
  if (source === 'codex') {
   return {source: 'codex', groups: [{id: 'codex', name: 'Codex', windows: [{window: '5h', windowMinutes: 300, remainingPercent: 75}]}]};
  }
  return agy.promise;
 }, controller.signal, (source, quota) => updates.push([source, quota]));

 await new Promise(resolve => setImmediate(resolve));
 // Codex published immediately without waiting for slow Antigravity.
 assert.equal(updates.length, 1);
 assert.equal(updates[0][0], 'codex');
 assert.equal(updates[0][1].groups[0].windows[0].remainingPercent, 75);

 agy.reject(new Error('private CLI failure must stay silent'));
 await task;
 assert.equal(updates.length, 2);
 assert.deepEqual(updates[1], ['antigravity', null]);
});

test('SourceQuotaSummary renders group, window, remaining percent, and optional reset time cleanly', () => {
 const now = new Date('2026-12-18T01:12:08Z');
 const agyHtml = renderToStaticMarkup(React.createElement(SourceQuotaSummary, {
  now,
  quota: {
   source: 'antigravity',
   observedAt: '2026-12-18T01:12:08Z',
   groups: [
    {
     name: 'Gemini Models',
     windows: [
      {id: 'gemini-5h', window: '5h', windowMinutes: 300, remainingPercent: 99, resetAt: '2026-12-18T06:11:01Z'},
      {id: 'gemini-weekly', window: 'weekly', windowMinutes: 10080, remainingPercent: 66, resetAt: '2026-12-20T02:23:53Z'},
     ],
    },
    {
     name: 'Claude and GPT models',
     windows: [
      {id: '3p-5h', window: '5h', windowMinutes: 300, remainingPercent: 100},
      {id: '3p-weekly', window: 'weekly', windowMinutes: 10080, remainingPercent: 100},
     ],
    },
   ],
  },
 }));
 assert.match(agyHtml, /Gemini Models/);
 assert.doesNotMatch(agyHtml, /Claude|GPT/);
 assert.match(agyHtml, /5h 99% left/);
 assert.match(agyHtml, /Weekly 66% left/);
 assert.doesNotMatch(agyHtml, /100% left/);
 assert.match(agyHtml, /dateTime="2026-12-18T06:11:01Z"/i);
 assert.match(agyHtml, /dateTime="2026-12-20T02:23:53Z"/i);
 // Only the two windows with resetAt render <time>; 100% windows without resetAt do not fabricate reset times.
 assert.equal((agyHtml.match(/<time\b/g) || []).length, 2);
 // Must stay valid phrasing content inside the model-source <button>.
 assert.doesNotMatch(agyHtml, /<(?:div|ul|ol|li|p|button|a)\b/);

 // Extra meters never supply missing windows to the main Codex pool.
 const codexHtml = renderToStaticMarkup(React.createElement(SourceQuotaSummary, {
  now,
  quota: {
   source: 'codex',
   credits:{balance:'12.50',unlimited:false},
   observedAt: '2026-12-18T01:12:08Z',
   groups: [
    {id: 'codex', name: 'Codex', windows: [{id: 'codex:primary', window: '5h', windowMinutes: 300, remainingPercent: 80, resetAt: '2026-12-18T06:00:00Z'}]},
    {id: 'codex_spark', name: 'GPT-5.3-Codex-Spark', windows: [{id: 'codex_spark:primary', window: 'weekly', windowMinutes: 10080, remainingPercent: 5, resetAt: '2026-12-20T06:00:00Z'}]},
   ],
  },
 }));
 assert.match(codexHtml, /Credits 12\.5</);
 assert.doesNotMatch(codexHtml, /GPT-5\.3-Codex-Spark/);
 assert.match(codexHtml, /data-level="high"/);
 assert.doesNotMatch(codexHtml, /data-level="low"/);
 assert.match(codexHtml, /--quota-remaining:80%/);

 // Empty or expired quota renders nothing (no warning flash or fallback text).
 assert.equal(renderToStaticMarkup(React.createElement(SourceQuotaSummary, {now, quota: null})), '');
 assert.equal(renderToStaticMarkup(React.createElement(SourceQuotaSummary, {now, quota: {source: 'codex', groups: []}})), '');
});

test('credits format to at most two trimmed decimals while preserving the raw balance',async()=>{
 const cases = [
  ['4949.7996827500', '4949.8'],
  ['12.50', '12.5'],
  ['12.00', '12'],
  ['0', '0'],
  ['0.00', '0'],
  ['0.004', '0'],
  ['0.005', '0.01'],
  ['12.34', '12.34'],
  ['12.344', '12.34'],
  ['12.345', '12.35'],
  ['99.999', '100'],
  ['999999999999999999.999', '1000000000000000000'],
 ];
 for (const [raw, expected] of cases) {
  assert.equal(formatQuotaCredits(raw), expected, raw);
 }
 const rawQuota = {source: 'codex', credits: {balance: '4949.7996827500', unlimited: false}, groups: []};
 assert.equal(quotaCredits(rawQuota), '4949.7996827500');
 const html = renderToStaticMarkup(React.createElement(SourceQuotaSummary, {quota: rawQuota}));
 assert.match(html, /Credits 4949\.8</);
 assert.doesNotMatch(html, /4949\.7996827500/);
 assert.equal(rawQuota.credits.balance, '4949.7996827500');
});

test('credits stay independent with no windows, weekly only, and unknown balance',async()=>{
 const render=(credits,groups=[],source='codex')=>renderToStaticMarkup(React.createElement(SourceQuotaSummary,{quota:{source,groups,credits}}));
 const zero={balance:'0',unlimited:false};
 assert.match(render(zero),/Credits 0</);
 assert.doesNotMatch(render(zero),/%|<time/);
 assert.match(render({unlimited:true,balance:'50'}),/Credits Unlimited</);
 for(const credits of [null,{}, {balance:'private-token'}, {balance:'80%'}, {balance:100}])assert.equal(render(credits),'');
 assert.equal(render(zero,[],'antigravity'),'');
 const weekly=render(zero,[{id:'codex',name:'Codex',windows:[{window:'weekly',remainingPercent:0}]}]);
 assert.match(weekly,/Weekly 0% left/);
 assert.doesNotMatch(weekly,/5h|<time/);
 assert.match(weekly,/Credits 0</);
 const quota={source:'codex',credits:zero,groups:[]};
 const updates=[];
 await readSourceQuotas(async()=>quota,new AbortController().signal,(source,q)=>updates.push([source,q]));
 assert.deepEqual(updates,[['codex',quota],['antigravity',null]]);
});

test('late replies cannot repopulate the previous settings scope',async()=>{
 const pending=Promise.withResolvers(),controller=new AbortController(),updates=[];
 const task=readSourceQuotas(()=>pending.promise,controller.signal,(...u)=>updates.push(u));
 controller.abort();
 pending.resolve({source:'codex',credits:{unlimited:true},groups:[]});
 await task;
 assert.deepEqual(updates,[]);
});
