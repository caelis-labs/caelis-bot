import assert from 'node:assert/strict';
import test from 'node:test';
import { AmbientPlaceholder, ambientRules, noAmbientTask, observeAmbientTask } from '../frontend/src/ambient-placeholder.ts';
import { translator } from '../frontend/src/i18n/core.ts';

function fixture(iso='2026-11-17T08:00:00Z', timeZone='UTC') {
 let date = new Date(iso), zone = timeZone, now = 0, random = 0;
 const picker = new AmbientPlaceholder({ date: () => date, timeZone: () => zone, elapsed: () => now, random: () => random });
 return { picker, date: value => { date = new Date(value); }, zone: value => { zone = value; },
  tick: ms => { now += ms; }, random: value => { random = value; }, match: (locale='en', task=noAmbientTask) => picker.match(locale, task) };
}

const ids = (match, category) => match.candidates.filter(rule => rule.category === category).map(rule => rule.id);

test('time bands use local time at every boundary, including both sides of midnight', () => {
 const f = fixture();
 for (const [time, prefix] of [
  ['00:00:00','night'], ['04:59:59','night'], ['05:00:00','dawn'], ['08:59:59','dawn'],
  ['09:00:00','morning'], ['10:59:59','morning'], ['11:00:00','midday'], ['13:59:59','midday'],
  ['14:00:00','afternoon'], ['17:59:59','afternoon'], ['18:00:00','evening'], ['22:59:59','evening'],
  ['23:00:00','night'], ['23:59:59','night'],
 ]) {
  f.date(`2026-11-17T${time}Z`);
  assert.deepEqual(ids(f.match(), 'time'), [1,2,3].map(i => `${prefix}-${i}`), time);
 }
 f.date('2026-11-17T23:59:59Z');
 assert.equal(f.match().day,'2026-11-17');
 f.date('2026-11-18T00:00:00Z');
 assert.equal(f.match().day,'2026-11-18');
});

test('weekday rules observe local day and start/end hours, including half-hour zones', () => {
 const f = fixture('2026-11-15T23:30:00Z','Asia/Kolkata');
 assert.deepEqual(ids(f.match(),'context'),['monday']);
 f.zone('America/New_York');
 assert.deepEqual(ids(f.match(),'context'),['weekend']);
 f.zone('UTC');
 for (const [date, expected] of [
  ['2026-11-16T04:59:59Z',[]],['2026-11-16T05:00:00Z',['monday']],['2026-11-16T11:00:00Z',[]],
  ['2026-11-20T13:59:59Z',[]],['2026-11-20T14:00:00Z',['friday']],['2026-11-20T18:00:00Z',[]],
  ['2026-11-21T00:00:00Z',['weekend']],['2026-11-22T23:59:59Z',['weekend']],
 ]) {
  f.date(date);
  assert.deepEqual(ids(f.match(),'context'),expected,date);
 }
});

test('fixed holidays are scoped by locale and local date and time', () => {
 const f = fixture();
 for (const [date,id,zhOnly] of [
  ['01-01','new-year'],['02-14','valentine'],['04-01','april-fools'],['05-01','labor-day',true],
  ['10-01','national-day',true],['10-31','halloween'],['12-24','christmas-eve'],['12-25','christmas'],
 ]) {
  f.date(`2026-${date}T12:00:00Z`);
  assert.ok(ids(f.match('zh-CN'),'holiday').includes(id),date);
  assert.equal(ids(f.match('en'),'holiday').includes(id),!zhOnly,date);
 }
 f.date('2026-12-31T17:59:59Z');
 assert.deepEqual(ids(f.match(),'holiday'),[]);
 f.date('2026-12-31T18:00:00Z');
 assert.deepEqual(ids(f.match(),'holiday'),['new-year-eve']);
 f.zone('Asia/Shanghai');
 assert.deepEqual(ids(f.match(),'holiday'),['new-year']);
});

test('lunar festivals handle overlapping fixed dates, leap months and both lengths of lunar year-end', () => {
 const f = fixture('2024-02-09T20:00:00Z','America/Los_Angeles');
 for (const [date,expected] of [
  ['2024-02-08',[]], ['2024-02-09',['lunar-eve']], ['2025-01-27',[]], ['2025-01-28',['lunar-eve']],
  ['2025-01-29',['spring-festival']], ['2025-01-31',['spring-festival']], ['2025-02-01',[]],
  ['2025-02-12',['lantern']], ['2025-05-31',['dragon-boat']], ['2025-08-29',['qixi']], ['2025-10-06',['mid-autumn']],
  ['2020-06-25',['dragon-boat']], ['2009-05-28',['dragon-boat']], ['2009-06-27',[]], // leap fifth month
  ['2025-08-30',[]], ['2020-10-01',['mid-autumn','national-day']],
 ]) {
  f.date(`${date}T20:00:00Z`);
  assert.deepEqual(ids(f.match('zh-CN'),'holiday'),expected,date);
  assert.ok(ids(f.match('en'),'holiday').every(id => !expected.includes(id)),date);
 }
 f.date('2025-01-28T23:59:59+08:00'); f.zone('Asia/Shanghai');
 assert.deepEqual(ids(f.match('zh-CN'),'holiday'),['lunar-eve']);
 f.date('2025-01-29T00:00:00+08:00');
 assert.deepEqual(ids(f.match('zh-CN'),'holiday'),['spring-festival']);
});

test('invalid clock and zone fail closed; every rule resolves to localized copy', () => {
 const f = fixture();
 f.zone('missing-zone');
 assert.equal(f.match(),null);
 f.zone('UTC'); f.date('invalid');
 assert.equal(f.match('zh-CN'),null);
 f.date('2026-11-17T21:00:00Z');
 for (const locale of ['en','zh-CN']) {
  const { t } = translator(locale);
  for (const rule of ambientRules) assert.notEqual(t(rule.key), rule.key);
 }
});

test('category probabilities are independent of pool size and normalize over eligible categories', () => {
 const f = fixture('2026-11-21T08:00:00Z');
 const count = {};
 const match = f.match();
 for (let i=0; i<60; i++) {
  const fresh = fixture('2026-11-21T08:00:00Z');
  fresh.random((i+.5)/60);
  const { category } = fresh.picker.select(match);
  count[category] = (count[category] ?? 0) + 1;
 }
 assert.deepEqual(count,{time:30,context:20,generic:10});
 const holidayCount = {};
 for (let i=0; i<80; i++) {
  const fresh = fixture('2020-10-01T03:30:00Z','Asia/Shanghai');
  assert.equal(fresh.picker.select(fresh.match('zh-CN')).category,'holiday');
  fresh.tick(60_000);
  fresh.random((i+.5)/80);
  const { category } = fresh.picker.select(fresh.match('zh-CN'));
  holidayCount[category] = (holidayCount[category] ?? 0) + 1;
 }
 assert.deepEqual(holidayCount,{holiday:40,time:30,generic:10});
 f.date('2026-11-17T08:00:00Z');
 for (const [random,category] of [[0,'time'],[.749,'time'],[.75,'generic'],[.999,'generic']]) {
  const fresh=fixture();fresh.random(random);
  assert.equal(fresh.picker.select(f.match()).category,category);
 }
 f.random(0); assert.equal(f.picker.dwell(),8000);
 f.random(1); assert.equal(f.picker.dwell(),12000);
});

test('first daily festival wins, overlapping events stay eligible, and cooldown prevents immediate repeats', () => {
 const f = fixture('2020-10-01T03:30:00Z','Asia/Shanghai');
 f.random(.99);
 let first = f.picker.select(f.match('zh-CN'));
 assert.equal(first.id,'national-day');
 f.random(0); f.tick(8_000);
 assert.equal(f.picker.select(f.match('zh-CN'),first.key).id,'mid-autumn');
 f.tick(8_000);
 const next = f.picker.select(f.match('zh-CN'));
 assert.equal(next.category,'time');
 f.tick(8_000);
 assert.notEqual(f.picker.select(f.match('zh-CN'),next.key).key,next.key);
 f.tick(60_000);
 assert.equal(f.picker.select(f.match('zh-CN')).category,'holiday');
 f.date('2020-12-25T04:00:00Z');
 f.random(.99);
 assert.equal(f.picker.select(f.match('en')).id,'christmas');
});

test('a multiday holiday has first-display priority after local midnight', () => {
 const f = fixture('2025-01-29T23:59:42+08:00','Asia/Shanghai');
 const first=f.picker.select(f.match('zh-CN'));
 assert.equal(first.id,'spring-festival');
 f.date('2025-01-29T23:59:51+08:00'); f.tick(9000);
 const second=f.picker.select(f.match('zh-CN'),first.key);
 assert.notEqual(second.key,first.key);
 f.date('2025-01-30T00:00:00+08:00'); f.tick(9000); f.random(.99);
 assert.equal(f.picker.select(f.match('zh-CN'),second.key).id,'spring-festival');
});

const ready = { processEpoch:'host', connection:'ready', phase:'idle', currentTurn:'', canSend:true, canSteer:false };
const resident = { ...ready, phase:'working', currentTurn:'one', canSend:false, canSteer:true };
const worker = { ...ready, workerStatuses:{one:'running'} };

test('busy copy needs authoritative running work and independent resident admission', () => {
 assert.deepEqual(observeAmbientTask(null,worker,noAmbientTask,0),{active:true,completedUntil:0});
 for (const sample of [
  resident, {...worker, canSend:false}, {...worker, connection:'offline'}, {...worker, maintenance:'dreaming'},
  {...ready, workerStatuses:{one:'sending'}}, {...ready, workerStatuses:{one:'unknown'}},
  {...ready, workerStatuses:{one:'approval'}},
 ]) assert.deepEqual(observeAmbientTask(null,sample,noAmbientTask,0),noAmbientTask);
});

test('completion is a verified transition and expires without replay after 30 seconds', () => {
 const f = fixture();
 const complete = {...ready,workerStatuses:{one:'completed'}};
 const task = observeAmbientTask(worker,complete,{active:true,completedUntil:0},100);
 assert.deepEqual(task,{active:false,completedUntil:30_100});
 assert.equal(observeAmbientTask(complete,complete,task,29_000),task);
 assert.equal(observeAmbientTask(complete,complete,task,30_100),noAmbientTask);
 f.tick(30_099);
 assert.ok(ids(f.match('en',task),'context').includes('completed'));
 assert.equal(f.match('en',task).expiry,30_100);
 f.tick(1);
 assert.ok(!ids(f.match('en',task),'context').includes('completed'));
 const residentDone={...ready,phase:'completed',currentTurn:'one',workerStatuses:{}};
 const observedResident={...resident,workerStatuses:{}};
 assert.deepEqual(observeAmbientTask(observedResident,residentDone,noAmbientTask,100),task);
 for (const [before,next] of [
  [null,complete],[null,residentDone],[resident,residentDone],[observedResident,{...residentDone,workerStatuses:undefined}],
  [observedResident,{...residentDone,currentTurn:''}],
  [observedResident,{...residentDone,currentTurn:'another'}],[observedResident,{...residentDone,phase:'interrupted'}],
  [observedResident,{...residentDone,phase:'failed'}],[observedResident,{...residentDone,processEpoch:'replacement'}],
  [{...observedResident, maintenance:'dreaming'},residentDone],[resident,ready],[worker,ready],
  [worker,{...complete,workerStatuses:{one:'cancelled'}}],[worker,{...complete,workerStatuses:{one:'failed'}}],
  [worker,{...complete,workerStatuses:{one:'completed',two:'attention'}}],
  [{...worker, workerStatuses:{one:'running',two:'running'}},complete],
  [{...worker, workerStatuses:{one:'running',two:'sending'}},complete],
 ]) assert.equal(observeAmbientTask(before,next,noAmbientTask,100),noAmbientTask);
 assert.equal(observeAmbientTask(complete,ready,task,200),noAmbientTask,'unknown Worker view withdraws displayed completion');
 assert.deepEqual(observeAmbientTask(complete,worker,task,200),{active:true,completedUntil:0});
});
