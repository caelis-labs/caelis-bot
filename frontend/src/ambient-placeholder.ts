import type { Snapshot } from './backend/contract';
import type { MessageKey } from './i18n/catalogs';
import type { Locale } from './i18n/core';

export type AmbientTask = { active: boolean; completedUntil: number };
export const noAmbientTask: AmbientTask = { active: false, completedUntil: 0 };
type TaskObservation = Pick<Snapshot, 'processEpoch'|'connection'|'phase'|'currentTurn'|'canSend'|'canSteer'|'maintenance'|'workerStatuses'>;
const completionLifetime = 30_000;
const running = (status: string) => status === 'running' || status === 'working';
const settled = (status: string) => status === 'completed' || status === 'idle';

export function observeAmbientTask(before: TaskObservation | null, next: TaskObservation, task: AmbientTask, now: number): AmbientTask {
 // Sending a new resident turn is separate from steering an existing one.
 if (next.connection !== 'ready' || !next.canSend || next.canSteer || next.maintenance ||
     !['idle', 'completed'].includes(next.phase)) return noAmbientTask;
 const { workerStatuses } = next;
 const statuses = Object.values(workerStatuses ?? {});
 if (statuses.some(running)) return { active: true, completedUntil: 0 };
 if (!next.processEpoch || before?.processEpoch !== next.processEpoch || before.connection !== 'ready' ||
     before.maintenance || !before.workerStatuses || !workerStatuses ||
     statuses.some(status => !settled(status))) return noAmbientTask;

 const knownWorkers = Object.entries(before.workerStatuses);
 const workersSettled = knownWorkers.every(([id, status]) =>
  running(status) ? workerStatuses[id] === 'completed' : settled(status) && !!workerStatuses[id]);
 if (!workersSettled) return noAmbientTask;
 const workersFinished = knownWorkers.some(([, status]) => running(status));
 // Some adapters clear the turn at terminal or project aggregate work as
 // completed. Only claim resident success when the turn is still identified.
 const turnFinished = before.phase === 'working' && !!before.currentTurn && next.phase === 'completed' &&
  next.currentTurn === before.currentTurn;
 const residentSettled = ['idle', 'completed'].includes(before.phase) || turnFinished;
 if (residentSettled && (turnFinished || workersFinished)) return { active: false, completedUntil: now + completionLifetime };
 return task.completedUntil > now ? task : noAmbientTask;
}

type CivilTime = {
 dayKey: string;
 month: number;
 day: number;
 weekday: string;
 hour: number;
 lunarMonth?: number;
 lunarDay?: number;
 lunarEve?: boolean;
};
type Context = CivilTime & { locale: Locale; now: number; task: AmbientTask };
type Category = 'holiday' | 'time' | 'context' | 'generic';
export type AmbientRule = {
 id: string;
 key: MessageKey;
 category: Category;
 weight: number;
 matches: (context: Context) => boolean;
 cooldown?: number;
 expires?: (context: Context) => number;
};

const categoryWeights: Record<Category, number> = { holiday: 40, time: 30, context: 20, generic: 10 };
const rule = (id: string, key: MessageKey, category: Category, matches: AmbientRule['matches'], cooldown?: number): AmbientRule =>
 ({ id, key, category, weight: 1, matches, cooldown });
const fixed = (month: number, day: number) => (c: Context) => c.month === month && c.day === day;
const lunar = (month: number, day: number) => (c: Context) => c.locale === 'zh-CN' && c.lunarMonth === month && c.lunarDay === day;
const holiday = (id: string, key: MessageKey, matches: AmbientRule['matches']) => rule(id, key, 'holiday', matches, 60_000);
const time = (id: string, start: number, end: number, keys: MessageKey[]) => keys.map((key, i) =>
 rule(`${id}-${i + 1}`, key, 'time', c => start < end ? c.hour >= start && c.hour < end : c.hour >= start || c.hour < end, 24_000));

export const ambientRules: readonly AmbientRule[] = [
 ...time('dawn', 5, 9, ['chat.ambientDawn1', 'chat.ambientDawn2', 'chat.ambientDawn3']),
 ...time('morning', 9, 11, ['chat.ambientMorning1', 'chat.ambientMorning2', 'chat.ambientMorning3']),
 ...time('midday', 11, 14, ['chat.ambientMidday1', 'chat.ambientMidday2', 'chat.ambientMidday3']),
 ...time('afternoon', 14, 18, ['chat.ambientAfternoon1', 'chat.ambientAfternoon2', 'chat.ambientAfternoon3']),
 ...time('evening', 18, 23, ['chat.ambientEvening1', 'chat.ambientEvening2', 'chat.ambientEvening3']),
 ...time('night', 23, 5, ['chat.ambientNight1', 'chat.ambientNight2', 'chat.ambientNight3']),
 holiday('new-year', 'chat.ambientNewYear', fixed(1, 1)),
 holiday('lunar-eve', 'chat.ambientLunarEve', c => c.locale === 'zh-CN' && !!c.lunarEve),
 holiday('spring-festival', 'chat.ambientSpringFestival', c => c.locale === 'zh-CN' && c.lunarMonth === 1 && (c.lunarDay ?? Infinity) <= 3),
 holiday('lantern', 'chat.ambientLantern', lunar(1, 15)),
 holiday('valentine', 'chat.ambientValentine', fixed(2, 14)),
 holiday('april-fools', 'chat.ambientAprilFools', fixed(4, 1)),
 holiday('labor-day', 'chat.ambientLaborDay', c => c.locale === 'zh-CN' && fixed(5, 1)(c)),
 holiday('dragon-boat', 'chat.ambientDragonBoat', lunar(5, 5)),
 holiday('qixi', 'chat.ambientQixi', lunar(7, 7)),
 holiday('mid-autumn', 'chat.ambientMidAutumn', lunar(8, 15)),
 holiday('national-day', 'chat.ambientNationalDay', c => c.locale === 'zh-CN' && fixed(10, 1)(c)),
 holiday('halloween', 'chat.ambientHalloween', fixed(10, 31)),
 holiday('christmas-eve', 'chat.ambientChristmasEve', fixed(12, 24)),
 holiday('christmas', 'chat.ambientChristmas', fixed(12, 25)),
 holiday('new-year-eve', 'chat.ambientNewYearEve', c => fixed(12, 31)(c) && c.hour >= 18),
 rule('monday', 'chat.ambientMonday', 'context', c => c.weekday === 'Mon' && c.hour >= 5 && c.hour < 11, 40_000),
 rule('friday', 'chat.ambientFriday', 'context', c => c.weekday === 'Fri' && c.hour >= 14 && c.hour < 18, 40_000),
 rule('weekend', 'chat.ambientWeekend', 'context', c => ['Sat', 'Sun'].includes(c.weekday), 40_000),
 rule('active', 'chat.ambientActive', 'context', c => c.task.active, 40_000),
 { ...rule('completed', 'chat.ambientCompleted', 'context', c => c.task.completedUntil > c.now, completionLifetime),
  expires: c => c.task.completedUntil },
 ...(['chat.ambientGeneric1', 'chat.ambientGeneric2', 'chat.ambientGeneric3', 'chat.splitBotRecipient'] as const).map((key, i) =>
  rule(`generic-${i + 1}`, key, 'generic', () => true, 24_000)),
];

const parts = (formatter: Intl.DateTimeFormat, date: Date) =>
 Object.fromEntries(formatter.formatToParts(date).map(part => [part.type, part.value]));

function localTime(date: Date, timeZone: string, locale: Locale): CivilTime {
 const civil = parts(new Intl.DateTimeFormat('en-US', {
  timeZone, year: 'numeric', month: '2-digit', day: '2-digit', weekday: 'short', hour: '2-digit', hourCycle: 'h23',
 }), date);
 const result = { dayKey: `${civil.year}-${civil.month}-${civil.day}`, month: Number(civil.month), day: Number(civil.day),
  weekday: civil.weekday, hour: Number(civil.hour) };
 if (locale !== 'zh-CN') return result;
 // Convert the device's civil date, then advance one civil day in UTC so DST
 // and 29-day lunar months cannot change the New Year's Eve check.
 const lunarCalendar = new Intl.DateTimeFormat('en-u-ca-chinese-nu-latn', { timeZone: 'UTC', month: 'numeric', day: 'numeric' });
 if (lunarCalendar.resolvedOptions().calendar !== 'chinese') throw new Error('Chinese calendar unavailable');
 const civilDate = new Date(`${result.dayKey}T12:00:00Z`);
 const today = parts(lunarCalendar, civilDate);
 civilDate.setUTCDate(civilDate.getUTCDate() + 1);
 const tomorrow = parts(lunarCalendar, civilDate);
 // Intl marks leap months with a nonnumeric suffix (e.g. "2bis").
 const lunarMonth = Number(today.month), lunarDay = Number(today.day);
 return { ...result, lunarMonth, lunarDay, lunarEve: lunarMonth === 12 && tomorrow.month === '1' && tomorrow.day === '1' };
}

export type AmbientSources = {
 date: () => Date;
 timeZone: () => string;
 elapsed: () => number;
 random: () => number;
};
const device: AmbientSources = {
 date: () => new Date(),
 timeZone: () => Intl.DateTimeFormat().resolvedOptions().timeZone,
 elapsed: () => performance.now(),
 random: () => Math.random(),
};
export type AmbientMatch = { day: string; scope: string; now: number; candidates: AmbientRule[]; expiry?: number };

function weighted<T>(choices: readonly T[], weight: (choice: T) => number, random: () => number): T {
 let remaining = random() * choices.reduce((sum, choice) => sum + weight(choice), 0);
 for (const choice of choices) {
  remaining -= weight(choice);
  if (remaining < 0) return choice;
 }
 return choices[choices.length - 1];
}

export class AmbientPlaceholder {
 private shown = new Map<string, number>();
 private holidayDays = new Set<string>();

 private sources: AmbientSources;

 constructor(sources: AmbientSources = device) { this.sources = sources; }

 dwell() { return 8_000 + this.sources.random() * 4_000; }

 match(locale: Locale, task: AmbientTask): AmbientMatch | null {
  try {
   const zone = this.sources.timeZone();
   const civil = localTime(this.sources.date(), zone, locale);
   const now = this.sources.elapsed();
   const context = { ...civil, locale, now, task };
   const candidates = ambientRules.filter(rule => rule.matches(context));
   const expiry = Math.min(...candidates.flatMap(rule => rule.expires ? [rule.expires(context)] : []));
   return { day: civil.dayKey, scope: `${locale}/${zone}/${civil.dayKey}`, now, candidates, expiry: Number.isFinite(expiry) ? expiry : undefined };
  } catch {
   return null;
  }
 }

 select(match: AmbientMatch, previous?: MessageKey): AmbientRule | undefined {
  const { day, now, candidates } = match;
  const different = candidates.filter(rule => rule.key !== previous);
  const pool = different.length ? different : candidates;
  const cooled = pool.filter(rule => now >= (this.shown.get(rule.id) ?? -Infinity) + (rule.cooldown ?? 0));
  const firstHoliday = this.holidayDays.has(day) ? [] : pool.filter(rule => rule.category === 'holiday');
  const eligible = firstHoliday.length ? firstHoliday : cooled.length ? cooled : pool;
  if (!eligible.length) return;
  const categories = (Object.keys(categoryWeights) as Category[]).filter(category => eligible.some(rule => rule.category === category));
  const category = weighted(categories, key => categoryWeights[key], this.sources.random);
  const rule = weighted(eligible.filter(rule => rule.category === category), rule => rule.weight, this.sources.random);
  this.shown.set(rule.id, now);
  if (rule.category === 'holiday') {
   this.holidayDays.add(day);
   if (this.holidayDays.size > 7) this.holidayDays.delete(this.holidayDays.values().next().value!);
  }
  return rule;
 }
}
