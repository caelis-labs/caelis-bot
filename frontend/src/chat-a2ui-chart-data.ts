export type ChartTone = 'accent' | 'success' | 'warning' | 'danger';

export type NormalizedSeries = {
 name: string;
 values: number[];
 tone?: ChartTone;
};

export type NormalizedCartesianData = {
 categories: string[];
 series: NormalizedSeries[];
 yMin?: number;
 yMax?: number;
 unit?: string;
};

export type NormalizedPieSlice = {
 label: string;
 value: number;
 share: number;
 tone?: ChartTone;
};

export type NormalizedPieData = {
 slices: NormalizedPieSlice[];
 total: number;
 unit?: string;
};

export type ChartValidationFailure = {
 property: string;
 reason: string;
 limit?: number;
};

export const maxChartCategories = 60;
export const maxChartSeries = 6;
export const maxChartSlices = 12;

// Compiler-only marker. A missing binding at render time resolves to undefined
// and must still fail validation. Never return partially normalized chart data.
export const deferredChartValue = Symbol('chart row value');
type ChartResult<T> = {data: T; failure?: never} | {data?: never; failure: ChartValidationFailure} |
 {data?: never; failure?: never; deferred: true};

function cartesianBoundsIssue(yMin: unknown, yMax: unknown): ChartValidationFailure | undefined {
 if (yMin !== undefined && (typeof yMin !== 'number' || !Number.isFinite(yMin))) {
  return {property: 'yMin', reason: 'yMin must be a finite number.'};
 }
 if (yMax !== undefined && (typeof yMax !== 'number' || !Number.isFinite(yMax))) {
  return {property: 'yMax', reason: 'yMax must be a finite number.'};
 }
 if (typeof yMin === 'number' && typeof yMax === 'number' && yMin >= yMax) {
  return {property: 'yMax', reason: 'yMax must be greater than yMin.'};
 }
}

const validTones = new Set<ChartTone>(['accent', 'success', 'warning', 'danger']);

function parseTone(record: Record<string, unknown>): {tone?: ChartTone; valid: boolean} {
 if (!Object.hasOwn(record, 'tone')) return {valid: true};
 const raw = record.tone;
 if (typeof raw === 'string' && validTones.has(raw as ChartTone)) return {tone: raw as ChartTone, valid: true};
 return {valid: false};
}

function cleanLabel(raw: unknown): string | undefined {
 if (typeof raw === 'string') {
  const trimmed = raw.trim();
  return trimmed.length ? trimmed : undefined;
 }
 if (typeof raw === 'number' && Number.isFinite(raw)) return String(raw);
 return undefined;
}

export function normalizeCartesianChart(input: {
 title?: unknown;
 categories?: unknown;
 series?: unknown;
 values?: unknown;
 yMin?: unknown;
 yMax?: unknown;
 unit?: unknown;
}, valueLabel = 'Value'): ChartResult<NormalizedCartesianData> {
 const labels = input.categories === deferredChartValue ? [] : input.categories;
 if (!Array.isArray(labels) || (labels.length === 0 && input.categories !== deferredChartValue)) {
  return {failure: {property: 'categories', reason: `Provide 1 to ${maxChartCategories} category labels.`}};
 }
 if (labels.length > maxChartCategories) {
  return {failure: {property: 'categories', reason: `Use at most ${maxChartCategories} categories.`, limit: maxChartCategories}};
 }
 const categories: string[] = [];
 for (let i = 0; i < labels.length; i++) {
  if (labels[i] === deferredChartValue) continue;
  const label = cleanLabel(labels[i]);
  if (!label) {
   return {failure: {property: `categories.${i}`, reason: 'Each category label must be a non-empty string.'}};
  }
  categories.push(label);
 }

 const single = input.values !== undefined;
 if (single && input.series !== undefined) {
  return {failure: {property: 'values', reason: 'Use either values or series.'}};
 }
 const {yMin, yMax} = input;
 const failure = cartesianBoundsIssue(yMin, yMax);
 if (failure) return {failure};
 const source = single ? [{name: cleanLabel(input.title) ?? valueLabel, values: input.values}] : input.series;
 if (source === deferredChartValue) return {deferred: true};
 if (!Array.isArray(source) || source.length === 0) {
  return {failure: {property: 'series', reason: 'Provide values for one series or 1 to 6 named series.'}};
 }
 if (source.length > maxChartSeries) {
  return {failure: {property: 'series', reason: `Use at most ${maxChartSeries} series per chart.`, limit: maxChartSeries}};
 }
 // Known series must agree on length even when the categories come from the row.
 let count = labels.length || undefined;
 const series: NormalizedSeries[] = [];
 for (let i = 0; i < source.length; i++) {
  const item = source[i];
  if (item === deferredChartValue) continue;
  if (!item || typeof item !== 'object' || Array.isArray(item)) {
   return {failure: {property: `series.${i}`, reason: 'Each series must be an object with name and values.'}};
  }
  const record = item as Record<string, unknown>;
  const name = cleanLabel(record.name);
  if (!name && record.name !== deferredChartValue) {
   return {failure: {property: `series.${i}.name`, reason: 'Each series requires a non-empty name.'}};
  }
  const parsedTone = parseTone(record);
  if (!parsedTone.valid && record.tone !== deferredChartValue) {
   return {failure: {property: `series.${i}.tone`, reason: 'Series tone must be accent, success, warning, or danger.'}};
  }
  if (record.values === deferredChartValue) continue;
  const property = single ? 'values' : `series.${i}.values`;
  if (!Array.isArray(record.values) || !record.values.length || (count !== undefined && record.values.length !== count)) {
   return {failure: {property, reason: name && count
    ? `Series '${name}' must provide ${count} numeric values matching categories.`
    : 'Each series must provide one numeric value per category.'}};
  }
  count ??= record.values.length;
  const values: number[] = [];
  for (let j = 0; j < record.values.length; j++) {
   const value = record.values[j];
   if (value === deferredChartValue) continue;
   if (typeof value !== 'number' || !Number.isFinite(value)) {
    return {failure: {property: `${property}.${j}`, reason: 'Series values must be finite numbers.'}};
   }
   values.push(value);
  }
  if (name && parsedTone.valid && values.length === count) {
   series.push({name, values, ...(parsedTone.tone ? {tone: parsedTone.tone} : {})});
  }
 }
 if (categories.length !== count || series.length !== source.length) return {deferred: true};
 const unit = typeof input.unit === 'string' && input.unit.trim() ? input.unit.trim() : undefined;
 return {data: {categories, series, yMin: typeof yMin === 'number' ? yMin : undefined,
  yMax: typeof yMax === 'number' ? yMax : undefined, unit}};
}

export function normalizePieChart(input: {
 slices?: unknown;
 unit?: unknown;
}): ChartResult<NormalizedPieData> {
 if (input.slices === deferredChartValue) return {deferred: true};
 if (!Array.isArray(input.slices) || input.slices.length === 0) {
  return {failure: {property: 'slices', reason: 'Provide 1 to 12 slices.'}};
 }
 if (input.slices.length > maxChartSlices) {
  return {failure: {property: 'slices', reason: `Use at most ${maxChartSlices} slices per chart.`, limit: maxChartSlices}};
 }
 const raw: Array<{label: string; value: number; tone?: ChartTone}> = [];
 let total = 0;
 let pendingValue = false;
 for (let i = 0; i < input.slices.length; i++) {
  const item = input.slices[i];
  if (item === deferredChartValue) {
   pendingValue = true;
   continue;
  }
  if (!item || typeof item !== 'object' || Array.isArray(item)) {
   return {failure: {property: `slices.${i}`, reason: 'Each slice must be an object with label and value.'}};
  }
  const record = item as Record<string, unknown>;
  const label = cleanLabel(record.label);
  if (!label && record.label !== deferredChartValue) {
   return {failure: {property: `slices.${i}.label`, reason: 'Each slice requires a non-empty label.'}};
  }
  const parsedTone = parseTone(record);
  if (!parsedTone.valid && record.tone !== deferredChartValue) {
   return {failure: {property: `slices.${i}.tone`, reason: 'Slice tone must be accent, success, warning, or danger.'}};
  }
  const value = record.value;
  if (value === deferredChartValue) {
   pendingValue = true;
   continue;
  }
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) {
   return {failure: {property: `slices.${i}.value`, reason: 'Slice values must be non-negative finite numbers.'}};
  }
  total += value;
  if (label && parsedTone.valid) raw.push({label, value, ...(parsedTone.tone ? {tone: parsedTone.tone} : {})});
 }
 if (pendingValue) return {deferred: true};
 if (total <= 0) {
  return {failure: {property: 'slices', reason: 'At least one slice must have a positive value.'}};
 }
 if (raw.length !== input.slices.length) return {deferred: true};
 const slices: NormalizedPieSlice[] = raw.map(slice => ({
  ...slice,
  share: slice.value / total,
 }));
 const unit = typeof input.unit === 'string' && input.unit.trim() ? input.unit.trim() : undefined;
 return {data: {slices, total, unit}};
}

export function formatChartNumber(value: number): string {
 if (!Number.isFinite(value)) return '0';
 // Preserve the shortest round-tripping representation of the input.
 // Space constraints belong to the plot, never the readout or text channel.
 return String(value);
}

export function formatChartValue(value: number, unit?: string): string {
 const num = formatChartNumber(value);
 if (!unit) return num;
 return /^%|°|℃|℉/.test(unit) ? `${num}${unit}` : `${num} ${unit}`;
}

export function formatChartPercent(share: number): string {
 const pct = share * 100;
 if (pct > 0 && pct < 0.1) return '<0.1%';
 return `${formatChartNumber(Math.round(pct * 10) / 10)}%`;
}

function niceStep(range: number, targetTicks: number): number {
 const rough = range / Math.max(1, targetTicks);
 const magnitude = Math.pow(10, Math.floor(Math.log10(rough)));
 const residual = rough / magnitude;
 const factor = residual <= 1 ? 1 : residual <= 2 ? 2 : residual <= 2.5 ? 2.5 : residual <= 5 ? 5 : 10;
 return factor * magnitude;
}

export function computeAxisScale(
 values: number[],
 options: {includeZero: boolean; yMin?: number; yMax?: number; tickCount?: number},
): {min: number; max: number; ticks: number[]} {
 const target = options.tickCount ?? 4;
 const rawMin = values.length ? Math.min(...values) : 0;
 const rawMax = values.length ? Math.max(...values) : 1;
 const explicitMin = options.yMin !== undefined ? Math.min(options.yMin, rawMin) : undefined;
 const explicitMax = options.yMax !== undefined ? Math.max(options.yMax, rawMax) : undefined;
 let lo = explicitMin ?? (options.includeZero ? Math.min(0, rawMin) : rawMin);
 let hi = explicitMax ?? (options.includeZero ? Math.max(0, rawMax) : rawMax);

 if (lo === hi) {
  const pad = Math.abs(lo) > 0 ? Math.abs(lo) * 0.2 : 1;
  if (explicitMin === undefined) lo = options.includeZero && lo >= 0 ? 0 : lo - pad;
  if (explicitMax === undefined) hi = hi + pad;
 } else if (!options.includeZero && explicitMin === undefined && explicitMax === undefined) {
  const pad = (hi - lo) * 0.08;
  lo = rawMin >= 0 ? Math.max(0, lo - pad) : lo - pad;
  hi = hi + pad;
 }

 const step = niceStep(hi - lo, target);
 const min = explicitMin !== undefined ? explicitMin : Math.floor(lo / step) * step;
 const max = explicitMax !== undefined ? explicitMax : Math.ceil(hi / step) * step;
 const safeMax = max <= min ? min + step : max;

 const ticks: number[] = [];
 // Normally remove floating point noise. With a narrow range far from
 // zero, rounding to 12 significant digits can collapse distinct ticks.
 const addTick = (value: number) => {
  const rounded = Number(value.toPrecision(12));
  const tick = Math.abs(value - rounded) < (safeMax - min) * 1e-6 ? rounded : value;
  if (tick !== ticks.at(-1)) ticks.push(tick);
 };
 if (explicitMin !== undefined && explicitMax !== undefined) {
  const exactStep = niceStep(safeMax - min, target);
  const steps = Math.round((safeMax - min) / exactStep);
  if (steps >= 2 && steps <= 7 && Math.abs(min + steps * exactStep - safeMax) < 1e-9) {
   for (let i = 0; i <= steps; i++) addTick(min + i * exactStep);
   return {min, max: safeMax, ticks};
  }
  for (let i = 0; i <= target; i++) {
   addTick(min + ((safeMax - min) * i) / target);
  }
  return {min, max: safeMax, ticks};
 }

 const count = Math.min(8, Math.max(2, Math.round((safeMax - min) / step)));
 const finalStep = (safeMax - min) / count;
 for (let i = 0; i <= count; i++) {
  addTick(min + i * finalStep);
 }
 return {min, max: safeMax, ticks};
}
