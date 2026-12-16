import {useCallback, useContext, useId, useState, type CSSProperties, type PointerEvent} from 'react';
import {ChatA2uiMediaScope} from './ChatA2uiMediaScope';
import {useI18n} from './i18n';
import {
 computeAxisScale,
 formatChartNumber,
 formatChartPercent,
 formatChartValue,
 normalizeCartesianChart,
 normalizePieChart,
 type ChartTone,
 type NormalizedCartesianData,
 type NormalizedPieData,
} from './chat-a2ui-chart-data';

function seriesColor(index: number, tone?: ChartTone): string {
 switch (tone) {
  case 'accent': return 'var(--accent)';
  case 'success': return 'var(--caelis-success)';
  case 'warning': return 'var(--caelis-warning)';
  case 'danger': return 'var(--caelis-error)';
  default: return `var(--a2ui-chart-${(index % 6) + 1})`;
 }
}

// Budget tabular digits separately from arbitrary unit glyphs. Keep this
// deterministic across initial render, resize and pointer/keyboard highlights.
function labelWidth(text: string, size = 11) {
 let width = 0;
 for (const ch of text) width += /[0-9. +-]/.test(ch) ? .7 : 1;
 return Math.ceil(width * size);
}

function axisLabels(ticks: number[], unit: string | undefined, width: number) {
 const budget = Math.max(0, width - 108); // plot, right inset and tick gap
 const full = ticks.map(tick => formatChartValue(tick, unit));
 const unitInCaption = !!unit && full.some(label => labelWidth(label) > budget);
 const tickLabels = unitInCaption ? ticks.map(formatChartNumber) : full;
 const padLeft = Math.max(36, ...tickLabels.map(label => labelWidth(label) + 12));
 return {tickLabels, padLeft, unitInCaption};
}

function pointLabel(value: number, unit: string | undefined, space: number) {
 const full = formatChartValue(value, unit);
 if (labelWidth(full) + 4 <= space) return full;
 const number = formatChartNumber(value);
 return labelWidth(number) + 4 <= space ? number : undefined;
}

function chartNavigation(count: number, index: number | null, select: (index: number | null) => void) {
 return {
  tabIndex: 0,
  onFocus: (event: React.FocusEvent<HTMLElement>) => {
   if (event.currentTarget.matches(':focus-visible')) select(0);
  },
  onBlur: () => select(null),
  onKeyDown: (event: React.KeyboardEvent<HTMLElement>) => {
   if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
   switch (event.key) {
    case 'Home': select(0); break;
    case 'End': select(count - 1); break;
    case 'ArrowRight': select(Math.min(count - 1, (index ?? -1) + 1)); break;
    case 'ArrowLeft': select(Math.max(0, (index ?? count) - 1)); break;
    case 'Escape': select(null); break;
    default: return;
   }
   event.preventDefault();
  },
 };
}

function fitLabel(text: string, maxWidth: number, fontSize = 11.5): string {
 // Reserve up to an em per glyph, including wide Latin capitals and CJK text.
 const chars = Array.from(text);
 const capacity = Math.floor(maxWidth / fontSize);
 if (chars.length <= capacity) return text;
 if (capacity < 2) return capacity === 1 ? '…' : '';
 return chars.slice(0, capacity - 1).join('') + '…';
}

function categoryTicks(categories: string[], xOf: (index: number) => number, width: number) {
 const last = categories.length - 1;
 // Reserve whole slots at fitLabel's glyph width so adjacent day numbers fit.
 const preferredWidth = Math.max(...categories.map(category => Array.from(category).length)) * 11.5 + 6;
 const slot = last ? (xOf(last) - xOf(0)) / last : width;
 const stride = Math.max(1, Math.ceil(preferredWidth / slot));
 const intervals = Math.max(1, Math.floor(last / stride));
 const indices = last === 0 ? [0] : Array.from({length: intervals + 1}, (_, index) => Math.round(index * last / intervals));
 return new Map(indices.map((index, i) => {
  const x = xOf(index);
  const left = i === 0 ? 0 : (xOf(indices[i - 1]) + x) / 2;
  const right = i === indices.length - 1 ? width : (xOf(indices[i + 1]) + x) / 2;
  return [index, fitLabel(categories[index], 2 * Math.min(x - left, right - x) - 4)] as const;
 }));
}

function useChartWidth() {
 const [width, setWidth] = useState(520);
 const ref = useCallback((el: HTMLDivElement | null) => {
  if (!el) return;
  const measure = (size: number) => {
   const next = Math.round(size);
   if (next > 0) setWidth(next);
  };
  measure(el.getBoundingClientRect().width);
  if (typeof ResizeObserver === 'undefined') return;
  let observing = true;
  const observer = new ResizeObserver(entries => {
   if (observing && entries[0]) measure(entries[0].contentRect.width);
  });
  observer.observe(el);
  return () => {
   observing = false;
   observer.disconnect();
  };
 }, []);
 return {ref, width: Math.max(200, width)};
}

function ChartUnavailable({title, weight}: {title?: string; weight?: number}) {
 const {t} = useI18n();
 if (!useContext(ChatA2uiMediaScope).authoring) return null;
 return <div className="chat-a2ui-failure" style={{flex: weight}}>
  {title && <strong>{title} · </strong>}{t('chat.a2uiChartUnavailable')}
 </div>;
}

function CartesianFallbackTable({title, data}: {title?: string; data: NormalizedCartesianData}) {
 const {t} = useI18n();
 return <div className="chat-a2ui-sr-only">
  <table>
   {title && <caption>{title}</caption>}
   <thead><tr><th scope="col">{t('chat.a2uiChartCategory')}</th>{data.series.map((s, i) => <th key={i} scope="col">{s.name}</th>)}</tr></thead>
   <tbody>{data.categories.map((category, row) => <tr key={row}>
    <th scope="row">{category}</th>
    {data.series.map((s, col) => <td key={col}>{formatChartValue(s.values[row], data.unit)}</td>)}
   </tr>)}</tbody>
  </table>
 </div>;
}

function ChartHeader({id, title, fallbackTitle, unit, readout, series, legendKind}: {
 id: string;
 title?: string;
 fallbackTitle: string;
 unit?: string;
 readout?: string;
 series?: Array<{name: string; color: string}>;
 legendKind?: 'line' | 'bar';
}) {
 return <>
  <figcaption id={id} className={title ? 'chat-a2ui-chart-title' : undefined}>
   {title || <span className="chat-a2ui-sr-only">{fallbackTitle}</span>}
   {title && unit && !title.includes(unit) && <span className="chat-a2ui-chart-unit"> ({unit})</span>}
  </figcaption>
  {readout && <span className="chat-a2ui-chart-readout" aria-live="polite">{readout}</span>}
  {!!series?.length && <ul className="chat-a2ui-chart-legend" role="list">
   {series.map((item, index) => <li key={index} className="chat-a2ui-chart-legend-item">
    <span className={`chat-a2ui-chart-swatch ${legendKind === 'line' ? 'line' : 'bar'}`} style={{'--swatch': item.color} as CSSProperties} aria-hidden="true"/>
    <span>{item.name}</span>
   </li>)}
  </ul>}
 </>;
}

export function ChatBarChartView(props: {
 title?: string;
 categories?: unknown;
 series?: unknown;
 values?: unknown;
 unit?: string;
 yMin?: number;
 yMax?: number;
 showValues?: boolean;
 weight?: number;
}) {
 const {t} = useI18n();
 const titleId = useId();
 const {ref, width: availableWidth} = useChartWidth();
 const [activeIndex, setActiveIndex] = useState<number | null>(null);
 const normalized = normalizeCartesianChart(props, t('chat.a2uiValue'));
 if (!normalized.data) return <ChartUnavailable title={props.title} weight={props.weight}/>;
 const data = normalized.data;
 const allValues = data.series.flatMap(s => s.values);
 const scale = computeAxisScale(allValues, {includeZero: true, yMin: data.yMin, yMax: data.yMax, tickCount: 5});

 const {tickLabels, padLeft, unitInCaption} = axisLabels(scale.ticks, data.unit, availableWidth);
 const padRight = 12;
 const width = Math.max(availableWidth, padLeft + 80 + padRight);
 const padTop = props.showValues ? 22 : 12;
 const padBottom = props.showValues ? 40 : 30;
 const height = width < 340 ? 210 : width < 520 ? 232 : 254;
 const plotWidth = width - padLeft - padRight;
 const plotHeight = Math.max(80, height - padTop - padBottom);
 const range = scale.max - scale.min || 1;
 const yOf = (value: number) => padTop + ((scale.max - value) / range) * plotHeight;
 const zeroValue = Math.min(scale.max, Math.max(scale.min, 0));
 const yZero = yOf(zeroValue);

 const count = data.categories.length;
 const seriesCount = data.series.length;
 const groupSlot = plotWidth / count;
 const xOf = (index: number) => padLeft + (index + 0.5) * groupSlot;
 const groupInner = groupSlot - Math.min(28, groupSlot * 0.22);
 const barGap = seriesCount > 1 ? Math.min(6, groupInner * 0.1, groupInner / (3 * seriesCount)) : 0;
 const maxBarWidth = seriesCount === 1 ? 46 : seriesCount === 2 ? 32 : 22;
 const barWidth = Math.min(maxBarWidth, (groupInner - barGap * (seriesCount - 1)) / seriesCount);
 const groupActualWidth = barWidth * seriesCount + barGap * (seriesCount - 1);
 const labelSpace = seriesCount === 1 ? groupSlot : barWidth + barGap;

 const legendSeries = data.series.map((s, i) => ({name: s.name, color: seriesColor(i, s.tone)}));
 const activeReadout = activeIndex !== null && activeIndex < count
  ? `${data.categories[activeIndex]} · ${data.series.map(s => `${s.name} ${formatChartValue(s.values[activeIndex], data.unit)}`).join(' · ')}`
  : undefined;

 const xLabels = categoryTicks(data.categories, xOf, width);
 const fallbackTitle = t('chat.a2uiBarChart');
 const summary = `${props.title || fallbackTitle}: ${data.categories.map((cat, idx) => `${cat} (${data.series.map(s => `${s.name} ${formatChartValue(s.values[idx], data.unit)}`).join(', ')})`).join('; ')}`;

 return <figure className="chat-a2ui-chart" data-chart="bar" {...chartNavigation(count, activeIndex, setActiveIndex)} style={{flex: props.weight}} aria-labelledby={titleId}>
  <ChartHeader id={titleId} title={props.title || (unitInCaption ? fallbackTitle : undefined)} fallbackTitle={fallbackTitle} unit={data.unit} readout={activeReadout} series={seriesCount > 1 || (seriesCount === 1 && data.series[0].name !== props.title) ? legendSeries : undefined} legendKind="bar"/>
  <div className="chat-a2ui-chart-stage" ref={ref} onMouseLeave={() => setActiveIndex(null)}>
   <svg className="chat-a2ui-chart-svg" role="img" aria-label={summary} viewBox={`0 0 ${width} ${height}`} width={width} height={height}>
    <title>{summary}</title>
    {scale.ticks.map((tick, index) => {
     const y = yOf(tick);
     const isBaseline = Math.abs(tick - zeroValue) < 1e-9;
     return <g key={index}>
      <line x1={padLeft} x2={width - padRight} y1={y} y2={y} className={isBaseline ? 'chat-a2ui-chart-axis' : 'chat-a2ui-chart-grid'}/>
      <text x={padLeft - 8} y={y + 3.5} textAnchor="end" className="chat-a2ui-chart-tick">{tickLabels[index]}</text>
     </g>;
    })}
    {data.categories.map((_, catIndex) => {
     const slotX = padLeft + catIndex * groupSlot;
     const groupX = slotX + (groupSlot - groupActualWidth) / 2;
     const active = activeIndex === catIndex;
     const xLabel = xLabels.get(catIndex);
     return <g key={catIndex} className="chat-a2ui-chart-group" data-active={active || undefined}
      onMouseEnter={() => setActiveIndex(catIndex)} onClick={() => setActiveIndex(current => current === catIndex ? null : catIndex)}>
      <rect x={slotX} y={padTop} width={groupSlot} height={plotHeight} rx={4} className="chat-a2ui-chart-hit"/>
      {data.series.map((s, sIndex) => {
       const value = s.values[catIndex];
       const x = groupX + sIndex * (barWidth + barGap);
       const yVal = yOf(value);
       const positive = value >= zeroValue;
       const rawHeight = Math.abs(yVal - yZero);
       const atBaseline = Math.abs(value - zeroValue) <= Number.EPSILON * Math.max(Math.abs(value), Math.abs(zeroValue));
       const barHeight = atBaseline ? 0 : Math.max(2.5, rawHeight);
       const y = positive ? Math.max(padTop, yZero - barHeight) : Math.min(padTop + plotHeight - barHeight, yZero);
       const fill = seriesColor(sIndex, s.tone);
       const valueText = props.showValues && pointLabel(value, data.unit, labelSpace);
       return <g key={sIndex}>
        {barHeight > 0 && <rect x={x} y={y} width={barWidth} height={barHeight} rx={Math.min(3, barWidth / 3)} fill={fill} className="chat-a2ui-chart-bar"/>}
        {valueText && <text x={x + barWidth / 2} y={positive ? Math.max(12, y - 5) : y + barHeight + 11} textAnchor="middle" className="chat-a2ui-chart-value">{valueText}</text>}
       </g>;
      })}
      {xLabel && <text x={xOf(catIndex)} y={height - 10} textAnchor="middle" className="chat-a2ui-chart-label">{xLabel}</text>}
     </g>;
    })}
   </svg>
  </div>
  <CartesianFallbackTable title={props.title} data={data}/>
 </figure>;
}

export function ChatLineChartView(props: {
 title?: string;
 categories?: unknown;
 series?: unknown;
 values?: unknown;
 unit?: string;
 yMin?: number;
 yMax?: number;
 showValues?: boolean;
 weight?: number;
}) {
 const {t} = useI18n();
 const titleId = useId();
 const areaId = useId();
 const {ref, width: availableWidth} = useChartWidth();
 const [activeIndex, setActiveIndex] = useState<number | null>(null);
 const normalized = normalizeCartesianChart(props, t('chat.a2uiValue'));
 if (!normalized.data) return <ChartUnavailable title={props.title} weight={props.weight}/>;
 const data = normalized.data;
 const allValues = data.series.flatMap(s => s.values);
 const hasNegative = allValues.some(v => v < 0);
 const scale = computeAxisScale(allValues, {includeZero: !hasNegative && Math.min(...allValues) >= 0 && Math.min(...allValues) < Math.max(...allValues) * 0.35, yMin: data.yMin, yMax: data.yMax, tickCount: 5});

 const {tickLabels, padLeft, unitInCaption} = axisLabels(scale.ticks, data.unit, availableWidth);
 const padRight = 16;
 const width = Math.max(availableWidth, padLeft + 80 + padRight);
 const padTop = props.showValues ? 22 : 14;
 const padBottom = 30;
 const height = width < 340 ? 206 : width < 520 ? 228 : 250;
 const plotWidth = width - padLeft - padRight;
 const plotHeight = Math.max(80, height - padTop - padBottom);
 const range = scale.max - scale.min || 1;
 const yOf = (value: number) => padTop + ((scale.max - value) / range) * plotHeight;
 const count = data.categories.length;
 const xPad = count === 1 ? plotWidth / 2 : Math.min(28, plotWidth / (count * 2.2));
 const innerSpan = Math.max(1, plotWidth - xPad * 2);
 const xOf = (index: number) => count === 1 ? padLeft + plotWidth / 2 : padLeft + xPad + (index / (count - 1)) * innerSpan;
 const slotWidth = count === 1 ? plotWidth : innerSpan / Math.max(1, count - 1);
 const xLabels = categoryTicks(data.categories, xOf, width);

 const seriesCount = data.series.length;
 const legendSeries = data.series.map((s, i) => ({name: s.name, color: seriesColor(i, s.tone)}));
 const activeReadout = activeIndex !== null && activeIndex < count
  ? `${data.categories[activeIndex]} · ${data.series.map(s => `${s.name} ${formatChartValue(s.values[activeIndex], data.unit)}`).join(' · ')}`
  : undefined;
 const fallbackTitle = t('chat.a2uiLineChart');
 const summary = `${props.title || fallbackTitle}: ${data.categories.map((cat, idx) => `${cat} (${data.series.map(s => `${s.name} ${formatChartValue(s.values[idx], data.unit)}`).join(', ')})`).join('; ')}`;

 return <figure className="chat-a2ui-chart" data-chart="line" {...chartNavigation(count, activeIndex, setActiveIndex)} style={{flex: props.weight}} aria-labelledby={titleId}>
  <ChartHeader id={titleId} title={props.title || (unitInCaption ? fallbackTitle : undefined)} fallbackTitle={fallbackTitle} unit={data.unit} readout={activeReadout} series={seriesCount > 1 || (seriesCount === 1 && data.series[0].name !== props.title) ? legendSeries : undefined} legendKind="line"/>
  <div className="chat-a2ui-chart-stage" ref={ref} onMouseLeave={() => setActiveIndex(null)}>
   <svg className="chat-a2ui-chart-svg" role="img" aria-label={summary} viewBox={`0 0 ${width} ${height}`} width={width} height={height}>
    <title>{summary}</title>
    {seriesCount === 1 && <defs>
     <linearGradient id={areaId} x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stopColor={seriesColor(0, data.series[0].tone)} stopOpacity="0.22"/>
      <stop offset="100%" stopColor={seriesColor(0, data.series[0].tone)} stopOpacity="0.01"/>
     </linearGradient>
    </defs>}
    {scale.ticks.map((tick, index) => {
     const y = yOf(tick);
     const isBaseline = index === 0 || (hasNegative && Math.abs(tick) < 1e-9);
     return <g key={index}>
      <line x1={padLeft} x2={width - padRight} y1={y} y2={y} className={isBaseline ? 'chat-a2ui-chart-axis' : 'chat-a2ui-chart-grid'}/>
      <text x={padLeft - 8} y={y + 3.5} textAnchor="end" className="chat-a2ui-chart-tick">{tickLabels[index]}</text>
     </g>;
    })}
    {activeIndex !== null && activeIndex < count && (
     <line x1={xOf(activeIndex)} x2={xOf(activeIndex)} y1={padTop} y2={padTop + plotHeight} className="chat-a2ui-chart-guide"/>
    )}
    {data.series.map((s, sIndex) => {
     const color = seriesColor(sIndex, s.tone);
     const points = s.values.map((v, i) => ({x: xOf(i), y: yOf(v), value: v}));
     const linePath = points.map((p, i) => `${i === 0 ? 'M' : 'L'}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ');
     const areaPath = seriesCount === 1 && points.length >= 2
      ? `${linePath} L${points[points.length - 1].x.toFixed(1)},${(padTop + plotHeight).toFixed(1)} L${points[0].x.toFixed(1)},${(padTop + plotHeight).toFixed(1)} Z`
      : '';
     return <g key={sIndex}>
      {areaPath && <path d={areaPath} fill={`url(#${areaId})`}/>}
      {points.length >= 2 && <path d={linePath} fill="none" stroke={color} strokeWidth={2.25} strokeLinecap="round" strokeLinejoin="round"/>}
      {points.map((p, pIndex) => {
       const isHovered = activeIndex === pIndex;
       // A label sits above its point. Leave room for adjacent columns,
       // other series at this category, and the highlighted point radius.
       const space = Math.min(slotWidth, 2 * (p.x - padLeft), 2 * (width - p.x));
       const crowded = data.series.some((other, i) => i !== sIndex && Math.abs(yOf(other.values[pIndex]) - p.y) < 26);
       const valueText = props.showValues && !crowded && pointLabel(p.value, data.unit, space);
       return <g key={pIndex}>
        <circle cx={p.x} cy={p.y} r={isHovered ? 4.8 : Math.min(3.5, slotWidth * .35)} fill={color} className="chat-a2ui-chart-point"/>
        {valueText && <text x={p.x} y={Math.max(12, p.y - 9)} textAnchor="middle" className="chat-a2ui-chart-value">{valueText}</text>}
       </g>;
      })}
     </g>;
    })}
    {data.categories.map((_, catIndex) => {
     const x = xOf(catIndex);
     const half = count === 1 ? plotWidth / 2 : slotWidth / 2;
     const xLabel = xLabels.get(catIndex);
     return <g key={catIndex} onMouseEnter={() => setActiveIndex(catIndex)} onClick={() => setActiveIndex(current => current === catIndex ? null : catIndex)}>
      <rect x={Math.max(padLeft, x - half)} y={padTop} width={Math.min(plotWidth, half * 2)} height={plotHeight + padBottom} fill="transparent" className="chat-a2ui-chart-hit-line"/>
      {xLabel && <text x={x} y={height - 10} textAnchor="middle" className="chat-a2ui-chart-label">{xLabel}</text>}
     </g>;
    })}
   </svg>
  </div>
  <CartesianFallbackTable title={props.title} data={data}/>
 </figure>;
}

function pieSlicePath(cx: number, cy: number, outerR: number, innerR: number, startAngle: number, endAngle: number): string {
 const largeArc = endAngle - startAngle > Math.PI ? 1 : 0;
 const x1 = cx + outerR * Math.cos(startAngle);
 const y1 = cy + outerR * Math.sin(startAngle);
 const x2 = cx + outerR * Math.cos(endAngle);
 const y2 = cy + outerR * Math.sin(endAngle);
 if (innerR <= 0) {
  return `M${cx.toFixed(2)},${cy.toFixed(2)} L${x1.toFixed(2)},${y1.toFixed(2)} A${outerR.toFixed(2)},${outerR.toFixed(2)} 0 ${largeArc},1 ${x2.toFixed(2)},${y2.toFixed(2)} Z`;
 }
 const ix1 = cx + innerR * Math.cos(endAngle);
 const iy1 = cy + innerR * Math.sin(endAngle);
 const ix2 = cx + innerR * Math.cos(startAngle);
 const iy2 = cy + innerR * Math.sin(startAngle);
 return `M${x1.toFixed(2)},${y1.toFixed(2)} A${outerR.toFixed(2)},${outerR.toFixed(2)} 0 ${largeArc},1 ${x2.toFixed(2)},${y2.toFixed(2)} L${ix1.toFixed(2)},${iy1.toFixed(2)} A${innerR.toFixed(2)},${innerR.toFixed(2)} 0 ${largeArc},0 ${ix2.toFixed(2)},${iy2.toFixed(2)} Z`;
}

export function ChatPieChartView(props: {
 title?: string;
 slices?: unknown;
 unit?: string;
 donut?: boolean;
 showPercent?: boolean;
 weight?: number;
}) {
 const {t} = useI18n();
 const titleId = useId();
 const [activeIndex, setActiveIndex] = useState<number | null>(null);
 const normalized = normalizePieChart(props);
 if (!normalized.data) return <ChartUnavailable title={props.title} weight={props.weight}/>;
 const data = normalized.data;
 const showPercent = props.showPercent !== false;

 const size = 188;
 const cx = size / 2;
 const cy = size / 2;
 const outerR = 82;
 const innerR = props.donut ? 48 : 0;

 const arcs: Array<{index: number; path: string; full: boolean; color: string}> = [];
 let angle = -Math.PI / 2;
 data.slices.forEach((slice, index) => {
  if (slice.value <= 0) return;
  const sweep = slice.share * Math.PI * 2;
  const full = slice.share >= 0.9999;
  const path = full ? '' : pieSlicePath(cx, cy, outerR, innerR, angle, angle + sweep);
  arcs.push({index, path, full, color: seriesColor(index, slice.tone)});
  angle += sweep;
 });

 const totalLabel = t('chat.a2uiChartTotal');
 const total = formatChartValue(data.total, data.unit);
 const totalFits = labelWidth(total, 15) <= 84;
 const activeSlice = activeIndex !== null ? data.slices[activeIndex] : undefined;
 const activeReadout = activeSlice
  ? `${activeSlice.label} · ${formatChartValue(activeSlice.value, data.unit)}${showPercent ? ` (${formatChartPercent(activeSlice.share)})` : ''}`
  : undefined;
 const fallbackTitle = t('chat.a2uiPieChart');
 const summary = `${props.title || fallbackTitle}: ${data.slices.map(s => `${s.label} ${formatChartValue(s.value, data.unit)} (${formatChartPercent(s.share)})`).join('; ')}`;
 const sliceInput = (index: number) => ({
  onPointerEnter: (event: PointerEvent) => {
   if (event.pointerType === 'mouse') setActiveIndex(index);
  },
  onClick: () => setActiveIndex(current => current === index ? null : index),
 });

 return <figure className="chat-a2ui-chart" data-chart="pie" {...chartNavigation(data.slices.length, activeIndex, setActiveIndex)} style={{flex: props.weight}} aria-labelledby={titleId}>
  <ChartHeader id={titleId} title={props.title} fallbackTitle={fallbackTitle} unit={data.unit} readout={activeReadout}/>
  <div className="chat-a2ui-pie-body" onPointerLeave={event => {
   if (event.pointerType === 'mouse') setActiveIndex(null);
  }}>
   <div className="chat-a2ui-pie-visual">
    <svg className="chat-a2ui-chart-svg chat-a2ui-pie-svg" role="img" aria-label={summary} viewBox={`0 0 ${size} ${size}`} width={size} height={size}>
     <title>{summary}</title>
     {arcs.map(arc => {
      const sliceProps = {
       className: 'chat-a2ui-pie-slice',
       'data-dimmed': (activeIndex !== null && activeIndex !== arc.index) || undefined,
       ...sliceInput(arc.index),
      };
      if (arc.full) {
       return props.donut
        ? <circle key={arc.index} cx={cx} cy={cy} r={(outerR + innerR) / 2} fill="none"
           style={{stroke: arc.color, strokeWidth: outerR - innerR}} {...sliceProps}/>
        : <circle key={arc.index} cx={cx} cy={cy} r={outerR} fill={arc.color} {...sliceProps}/>;
      }
      return <path key={arc.index} d={arc.path} fill={arc.color} {...sliceProps}/>;
     })}
     {props.donut && (activeSlice || totalFits) && <g className="chat-a2ui-pie-center" aria-hidden="true">
      <text x={cx} y={cy - 3} textAnchor="middle" className="chat-a2ui-pie-total">
       {activeSlice ? formatChartPercent(activeSlice.share) : total}
      </text>
      <text x={cx} y={cy + 14} textAnchor="middle" className="chat-a2ui-pie-sublabel">
       {fitLabel(activeSlice ? activeSlice.label : totalLabel, 84, 11)}
      </text>
     </g>}
    </svg>
    {props.donut && !totalFits && <span>{totalLabel} · {total}</span>}
   </div>
   <ul className="chat-a2ui-pie-legend" role="list">
    {data.slices.map((slice, index) => <li key={index} className="chat-a2ui-pie-legend-row"
     data-active={activeIndex === index || undefined} {...sliceInput(index)}>
     <span className="chat-a2ui-chart-swatch bar" style={{'--swatch': seriesColor(index, slice.tone)} as CSSProperties} aria-hidden="true"/>
     <span className="chat-a2ui-pie-legend-label">{slice.label}</span>
     <span className="chat-a2ui-pie-legend-value">{formatChartValue(slice.value, data.unit)}</span>
     {showPercent && <span className="chat-a2ui-pie-legend-share">{formatChartPercent(slice.share)}</span>}
    </li>)}
   </ul>
  </div>
  <PieFallbackTable title={props.title} data={data}/>
 </figure>;
}

function PieFallbackTable({title, data}: {title?: string; data: NormalizedPieData}) {
 const {t} = useI18n();
 return <div className="chat-a2ui-sr-only">
  <table>
   {title && <caption>{title}</caption>}
   <thead><tr><th scope="col">{t('chat.a2uiChartItem')}</th><th scope="col">{t('chat.a2uiValue')}</th><th scope="col">{t('chat.a2uiChartShare')}</th></tr></thead>
   <tbody>{data.slices.map((slice, index) => <tr key={index}>
    <th scope="row">{slice.label}</th>
    <td>{formatChartValue(slice.value, data.unit)}</td>
    <td>{formatChartPercent(slice.share)}</td>
   </tr>)}</tbody>
  </table>
 </div>;
}
