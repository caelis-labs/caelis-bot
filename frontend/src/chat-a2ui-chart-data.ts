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

export function cartesianBoundsIssue(yMin: unknown, yMax: unknown): ChartValidationFailure | undefined {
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

function parseTone(raw: unknown): {tone?: ChartTone; valid: boolean} {
 if (raw === undefined) return {valid: true};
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
}, valueLabel = 'Value'): {data: NormalizedCartesianData; failure?: never} | {data?: never; failure: ChartValidationFailure} {
 if (!Array.isArray(input.categories) || input.categories.length === 0) {
  return {failure: {property: 'categories', reason: `Provide 1 to ${maxChartCategories} category labels.`}};
 }
 if (input.categories.length > maxChartCategories) {
  return {failure: {property: 'categories', reason: `Use at most ${maxChartCategories} categories.`, limit: maxChartCategories}};
 }
 const categories: string[] = [];
 for (let i = 0; i < input.categories.length; i++) {
  const label = cleanLabel(input.categories[i]);
  if (!label) {
   return {failure: {property: `categories.${i}`, reason: 'Each category label must be a non-empty string.'}};
  }
  categories.push(label);
 }

 const single = input.values !== undefined;
 if (single && input.series !== undefined) {
  return {failure: {property: 'values', reason: 'Use either values or series.'}};
 }
 const source = single ? [{name: cleanLabel(input.title) ?? valueLabel, values: input.values}] : input.series;
 if (!Array.isArray(source) || source.length === 0) {
  return {failure: {property: 'series', reason: 'Provide values for one series or 1 to 6 named series.'}};
 }
 if (source.length > maxChartSeries) {
  return {failure: {property: 'series', reason: `Use at most ${maxChartSeries} series per chart.`, limit: maxChartSeries}};
 }
 const series: NormalizedSeries[] = [];
 for (let i = 0; i < source.length; i++) {
  const item = source[i];
  if (!item || typeof item !== 'object' || Array.isArray(item)) {
   return {failure: {property: `series.${i}`, reason: 'Each series must be an object with name and values.'}};
  }
  const record = item as Record<string, unknown>;
  const name = cleanLabel(record.name);
  if (!name) {
   return {failure: {property: `series.${i}.name`, reason: 'Each series requires a non-empty name.'}};
  }
  const property = single ? 'values' : `series.${i}.values`;
  if (!Array.isArray(record.values) || record.values.length !== categories.length) {
   return {failure: {property, reason: `Series '${name}' must provide ${categories.length} numeric values matching categories.`}};
  }
  const values: number[] = [];
  for (let j = 0; j < record.values.length; j++) {
   const value = record.values[j];
   if (typeof value !== 'number' || !Number.isFinite(value)) {
    return {failure: {property: `${property}.${j}`, reason: `Series '${name}' values must be finite numbers.`}};
   }
   values.push(value);
  }
  const parsedTone = parseTone(record.tone);
  if (!parsedTone.valid) {
   return {failure: {property: `series.${i}.tone`, reason: 'Series tone must be accent, success, warning, or danger.'}};
  }
  series.push({name, values, ...(parsedTone.tone ? {tone: parsedTone.tone} : {})});
 }

 const {yMin, yMax} = input;
 const failure = cartesianBoundsIssue(yMin, yMax);
 if (failure) return {failure};
 const unit = typeof input.unit === 'string' && input.unit.trim() ? input.unit.trim() : undefined;
 return {data: {categories, series, yMin: typeof yMin === 'number' ? yMin : undefined,
  yMax: typeof yMax === 'number' ? yMax : undefined, unit}};
}

export function normalizePieChart(input: {
 slices?: unknown;
 unit?: unknown;
}): {data: NormalizedPieData; failure?: never} | {data?: never; failure: ChartValidationFailure} {
 if (!Array.isArray(input.slices) || input.slices.length === 0) {
  return {failure: {property: 'slices', reason: 'Provide 1 to 12 slices.'}};
 }
 if (input.slices.length > maxChartSlices) {
  return {failure: {property: 'slices', reason: `Use at most ${maxChartSlices} slices per chart.`, limit: maxChartSlices}};
 }
 const raw: Array<{label: string; value: number; tone?: ChartTone}> = [];
 let total = 0;
 for (let i = 0; i < input.slices.length; i++) {
  const item = input.slices[i];
  if (!item || typeof item !== 'object' || Array.isArray(item)) {
   return {failure: {property: `slices.${i}`, reason: 'Each slice must be an object with label and value.'}};
  }
  const record = item as Record<string, unknown>;
  const label = cleanLabel(record.label);
  if (!label) {
   return {failure: {property: `slices.${i}.label`, reason: 'Each slice requires a non-empty label.'}};
  }
  const value = record.value;
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) {
   return {failure: {property: `slices.${i}.value`, reason: `Slice '${label}' value must be a non-negative finite number.`}};
  }
  const parsedTone = parseTone(record.tone);
  if (!parsedTone.valid) {
   return {failure: {property: `slices.${i}.tone`, reason: 'Slice tone must be accent, success, warning, or danger.'}};
  }
  total += value;
  raw.push({label, value, ...(parsedTone.tone ? {tone: parsedTone.tone} : {})});
 }
 if (total <= 0) {
  return {failure: {property: 'slices', reason: 'At least one slice must have a positive value.'}};
 }
 const slices: NormalizedPieSlice[] = raw.map(slice => ({
  ...slice,
  share: slice.value / total,
 }));
 const unit = typeof input.unit === 'string' && input.unit.trim() ? input.unit.trim() : undefined;
 return {data: {slices, total, unit}};
}

export function formatChartNumber(value: number): string {
 if (!Number.isFinite(value)) return '0';
 const abs = Math.abs(value);
 const normalized = abs < 1e-12 ? 0 : value;
 const decimals = abs >= 1000 ? 0 : abs >= 100 ? 1 : 2;
 const fixed = normalized.toFixed(decimals);
 return fixed.replace(/(\.\d*?)0+$/, '$1').replace(/\.$/, '');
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
 if (explicitMin !== undefined && explicitMax !== undefined) {
  const exactStep = niceStep(safeMax - min, target);
  const steps = Math.round((safeMax - min) / exactStep);
  if (steps >= 2 && steps <= 7 && Math.abs(min + steps * exactStep - safeMax) < 1e-9) {
   for (let i = 0; i <= steps; i++) ticks.push(Number((min + i * exactStep).toPrecision(12)));
   return {min, max: safeMax, ticks};
  }
  for (let i = 0; i <= target; i++) {
   ticks.push(Number((min + ((safeMax - min) * i) / target).toPrecision(12)));
  }
  return {min, max: safeMax, ticks};
 }

 const count = Math.min(8, Math.max(2, Math.round((safeMax - min) / step)));
 const finalStep = (safeMax - min) / count;
 for (let i = 0; i <= count; i++) {
  ticks.push(Number((min + i * finalStep).toPrecision(12)));
 }
 return {min, max: safeMax, ticks};
}
