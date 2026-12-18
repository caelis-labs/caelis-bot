import assert from 'node:assert/strict';
import {after, test} from 'node:test';
import {createServer} from 'vite';
import React from 'react';
import {renderToStaticMarkup} from 'react-dom/server';
import {
 activeQuotaGroups,
 formatQuotaResetTime,
 formatQuotaWindowLabel,
 nextQuotaExpiryDelayMs,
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
 assert.equal(groups.length, 2);
 assert.equal(groups[0].name, 'Gemini Models');
 assert.equal(groups[0].windows.length, 1);
 assert.equal(groups[0].windows[0].remainingPercent, 99);
 assert.equal(groups[1].name, 'Claude and GPT models');
 assert.deepEqual(groups[1].windows.map(w => w.remainingPercent), [0, 100]);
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
 assert.equal(formatQuotaWindowLabel({window: '1h', windowMinutes: 60, remainingPercent: 50}, en), '1h');
 assert.equal(formatQuotaWindowLabel({window: 'monthly', remainingPercent: 42}, en), 'monthly');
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
  codex: {source: 'codex', groups: [{name: 'Codex', windows: [{window: '5h', remainingPercent: 80, resetAt: '2026-12-18T01:13:08Z'}]}]},
  antigravity: {source: 'antigravity', groups: [{name: 'Gemini Models', windows: [{window: 'weekly', remainingPercent: 60, resetAt: '2026-12-20T01:12:08Z'}]}]},
 }, now.getTime());
 assert.equal(delay, 60500);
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
 assert.match(agyHtml, /Claude and GPT models/);
 assert.match(agyHtml, /5h 99% left/);
 assert.match(agyHtml, /Weekly 66% left/);
 assert.match(agyHtml, /5h 100% left/);
 assert.match(agyHtml, /dateTime="2026-12-18T06:11:01Z"/i);
 assert.match(agyHtml, /dateTime="2026-12-20T02:23:53Z"/i);
 // Only the two windows with resetAt render <time>; 100% windows without resetAt do not fabricate reset times.
 assert.equal((agyHtml.match(/<time\b/g) || []).length, 2);
 // Must stay valid phrasing content inside the model-source <button>.
 assert.doesNotMatch(agyHtml, /<(?:div|ul|ol|li|p|button|a)\b/);

 // Multi-bucket Codex renders each bucket group cleanly.
 const codexHtml = renderToStaticMarkup(React.createElement(SourceQuotaSummary, {
  now,
  quota: {
   source: 'codex',
   observedAt: '2026-12-18T01:12:08Z',
   groups: [
    {id: 'codex', name: 'Codex', windows: [{id: 'codex:primary', window: '5h', windowMinutes: 300, remainingPercent: 80, resetAt: '2026-12-18T06:00:00Z'}]},
    {id: 'codex_spark', name: 'GPT-5.3-Codex-Spark', windows: [{id: 'codex_spark:primary', window: 'weekly', windowMinutes: 10080, remainingPercent: 5, resetAt: '2026-12-20T06:00:00Z'}]},
   ],
  },
 }));
 assert.match(codexHtml, /Codex/);
 assert.match(codexHtml, /GPT-5\.3-Codex-Spark/);
 assert.match(codexHtml, /data-level="high"/);
 assert.match(codexHtml, /data-level="low"/);
 assert.match(codexHtml, /--quota-remaining:5%/);

 // Empty or expired quota renders nothing (no warning flash or fallback text).
 assert.equal(renderToStaticMarkup(React.createElement(SourceQuotaSummary, {now, quota: null})), '');
 assert.equal(renderToStaticMarkup(React.createElement(SourceQuotaSummary, {now, quota: {source: 'codex', groups: []}})), '');
});
