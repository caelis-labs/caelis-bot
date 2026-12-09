import {useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties} from 'react';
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

function estimateTextWidth(text: string, fontSize = 11.5): number {
 let width = 0;
 for (const ch of text) {
  width += ch.charCodeAt(0) > 255 ? fontSize : fontSize * 0.6;
 }
 return width;
}

function fitLabel(text: string, maxWidth: number, fontSize = 11.5): string {
 if (estimateTextWidth(text, fontSize) <= maxWidth) return text;
 const ellipsisWidth = fontSize * 0.9;
 let out = '';
 let width = ellipsisWidth;
 for (const ch of text) {
  const step = ch.charCodeAt(0) > 255 ? fontSize : fontSize * 0.6;
  if (width + step > maxWidth) break;
  out += ch;
  width += step;
 }
 return out ? `${out}…` : text.slice(0, 1);
}

function useChartWidth() {
 const ref = useRef<HTMLDivElement>(null);
 const [width, setWidth] = useState(520);
 useLayoutEffect(() => {
  const el = ref.current;
  if (!el) return;
  const measured = Math.round(el.getBoundingClientRect().width);
  if (measured > 0) setWidth(measured);
 }, []);
 useEffect(() => {
  const el = ref.current;
  if (!el || typeof ResizeObserver === 'undefined') return;
  const observer = new ResizeObserver(entries => {
   const next = Math.round(entries[0]?.contentRect.width ?? 0);
   if (next > 0) setWidth(current => Math.abs(current - next) >= 1 ? next : current);
  });
  observer.observe(el);
  return () => observer.disconnect();
 }, []);
 return {ref, width: Math.max(200, width)};
}

function CartesianFallbackTable({title, data}: {title?: string; data: NormalizedCartesianData}) {
 return <table className="chat-a2ui-sr-only">
  {title && <caption>{title}</caption>}
  <thead><tr><th scope="col">Category</th>{data.series.map((s, i) => <th key={i} scope="col">{s.name}</th>)}</tr></thead>
  <tbody>{data.categories.map((category, row) => <tr key={row}>
   <th scope="row">{category}</th>
   {data.series.map((s, col) => <td key={col}>{formatChartValue(s.values[row], data.unit)}</td>)}
  </tr>)}</tbody>
 </table>;
}

function ChartHeader({title, unit, readout, series, legendKind}: {
 title?: string;
 unit?: string;
 readout?: string;
 series?: Array<{name: string; color: string}>;
 legendKind?: 'line' | 'bar';
}) {
 const showLegend = series && series.length > 0;
 if (!title && !showLegend && !readout) return null;
 return <div className="chat-a2ui-chart-header">
  {(title || readout) && <div className="chat-a2ui-chart-title-row">
   {title && <figcaption className="chat-a2ui-chart-title">{title}{unit && !title.includes(unit) ? <span className="chat-a2ui-chart-unit"> ({unit})</span> : null}</figcaption>}
   {readout && <span className="chat-a2ui-chart-readout" aria-live="polite">{readout}</span>}
  </div>}
  {showLegend && <ul className="chat-a2ui-chart-legend" role="list">
   {series.map((item, index) => <li key={index} className="chat-a2ui-chart-legend-item">
    <span className={`chat-a2ui-chart-swatch ${legendKind === 'line' ? 'line' : 'bar'}`} style={{'--swatch': item.color} as CSSProperties} aria-hidden="true"/>
    <span>{item.name}</span>
   </li>)}
  </ul>}
 </div>;
}

export function ChatBarChartView(props: {
 title?: string;
 categories?: unknown;
 series?: unknown;
 unit?: string;
 yMin?: number;
 yMax?: number;
 showValues?: boolean;
 weight?: number;
}) {
 const titleId = useId();
 const {ref, width} = useChartWidth();
 const [activeIndex, setActiveIndex] = useState<number | null>(null);
 const normalized = normalizeCartesianChart(props);
 if (!normalized.data) return null;
 const data = normalized.data;
 const allValues = data.series.flatMap(s => s.values);
 const scale = computeAxisScale(allValues, {includeZero: true, yMin: data.yMin, yMax: data.yMax, tickCount: 5});

 const tickLabels = scale.ticks.map(t => formatChartValue(t, data.unit));
 const maxTickWidth = Math.max(...tickLabels.map(label => estimateTextWidth(label, 11)));
 const padLeft = Math.min(76, Math.max(36, Math.ceil(maxTickWidth) + 12));
 const padRight = 12;
 const padTop = props.showValues ? 22 : 12;
 const padBottom = 30;
 const height = width < 340 ? 210 : width < 520 ? 232 : 254;
 const plotWidth = Math.max(80, width - padLeft - padRight);
 const plotHeight = Math.max(80, height - padTop - padBottom);
 const range = scale.max - scale.min || 1;
 const yOf = (value: number) => padTop + ((scale.max - value) / range) * plotHeight;
 const zeroValue = Math.min(scale.max, Math.max(scale.min, 0));
 const yZero = yOf(zeroValue);

 const count = data.categories.length;
 const seriesCount = data.series.length;
 const groupSlot = plotWidth / count;
 const groupPad = Math.max(6, Math.min(28, groupSlot * 0.22));
 const groupInner = Math.max(10, groupSlot - groupPad);
 const barGap = seriesCount > 1 ? Math.max(2, Math.min(6, groupInner * 0.1)) : 0;
 const maxBarWidth = seriesCount === 1 ? 46 : seriesCount === 2 ? 32 : 22;
 const barWidth = Math.max(4, Math.min(maxBarWidth, (groupInner - barGap * (seriesCount - 1)) / seriesCount));
 const groupActualWidth = barWidth * seriesCount + barGap * (seriesCount - 1);
 const barStep = barWidth + barGap;
 const showInlineValues = !!props.showValues && barStep >= 28;
 const showUnitOnValue = barStep >= 44;

 const legendSeries = data.series.map((s, i) => ({name: s.name, color: seriesColor(i, s.tone)}));
 const activeReadout = activeIndex !== null && activeIndex < count
  ? `${data.categories[activeIndex]} · ${data.series.map(s => `${s.name} ${formatChartValue(s.values[activeIndex], data.unit)}`).join(' · ')}`
  : undefined;

 const maxCatWidth = Math.max(...data.categories.map(c => estimateTextWidth(c, 11)));
 const labelSkip = maxCatWidth > groupSlot - 2 ? Math.max(1, Math.ceil((maxCatWidth + 6) / Math.max(14, groupSlot))) : 1;
 const summary = `${props.title ?? 'Bar chart'}: ${data.categories.map((cat, idx) => `${cat} (${data.series.map(s => `${s.name} ${formatChartValue(s.values[idx], data.unit)}`).join(', ')})`).join('; ')}`;

 return <figure className="chat-a2ui-chart" data-chart="bar" style={{flex: props.weight}} aria-labelledby={props.title ? titleId : undefined}>
  <ChartHeader title={props.title} unit={data.unit} readout={activeReadout} series={seriesCount > 1 || (seriesCount === 1 && data.series[0].name !== props.title) ? legendSeries : undefined} legendKind="bar"/>
  <div className="chat-a2ui-chart-stage" ref={ref} onMouseLeave={() => setActiveIndex(null)}>
   <svg className="chat-a2ui-chart-svg" role="img" aria-label={summary} viewBox={`0 0 ${width} ${height}`} width={width} height={height}>
    <title id={titleId}>{summary}</title>
    {scale.ticks.map((tick, index) => {
     const y = yOf(tick);
     const isBaseline = Math.abs(tick - zeroValue) < 1e-9;
     return <g key={index}>
      <line x1={padLeft} x2={width - padRight} y1={y} y2={y} className={isBaseline ? 'chat-a2ui-chart-axis' : 'chat-a2ui-chart-grid'}/>
      <text x={padLeft - 8} y={y + 3.5} textAnchor="end" className="chat-a2ui-chart-tick">{tickLabels[index]}</text>
     </g>;
    })}
    {data.categories.map((category, catIndex) => {
     const slotX = padLeft + catIndex * groupSlot;
     const groupX = slotX + (groupSlot - groupActualWidth) / 2;
     const centerX = slotX + groupSlot / 2;
     const active = activeIndex === catIndex;
     const showTick = labelSkip === 1 || catIndex % labelSkip === 0 || (catIndex === count - 1 && (count - 1) % labelSkip >= Math.ceil(labelSkip / 2));
     const xLabel = fitLabel(category, Math.max(24, groupSlot * labelSkip - 4), 11.5);
     return <g key={catIndex} className="chat-a2ui-chart-group" data-active={active || undefined}
      onMouseEnter={() => setActiveIndex(catIndex)} onClick={() => setActiveIndex(current => current === catIndex ? null : catIndex)}>
      <rect x={slotX + 2} y={padTop} width={Math.max(0, groupSlot - 4)} height={plotHeight} rx={4} className="chat-a2ui-chart-hit"/>
      {data.series.map((s, sIndex) => {
       const value = s.values[catIndex];
       const x = groupX + sIndex * (barWidth + barGap);
       const yVal = yOf(value);
       const positive = value >= zeroValue;
       const rawHeight = Math.abs(yVal - yZero);
       const barHeight = value === 0 ? 0 : Math.max(2.5, rawHeight);
       const y = positive ? Math.max(padTop, yZero - barHeight) : Math.min(padTop + plotHeight - barHeight, yZero);
       const fill = seriesColor(sIndex, s.tone);
       const valueText = showUnitOnValue ? formatChartValue(value, data.unit) : formatChartNumber(value);
       return <g key={sIndex}>
        {barHeight > 0 && <rect x={x} y={y} width={barWidth} height={barHeight} rx={Math.min(3, barWidth / 3)} fill={fill} className="chat-a2ui-chart-bar"/>}
        {showInlineValues && <text x={x + barWidth / 2} y={positive ? Math.max(12, y - 5) : Math.min(height - padBottom + 11, y + barHeight + 11)} textAnchor="middle" className="chat-a2ui-chart-value">{valueText}</text>}
       </g>;
      })}
      {showTick && <text x={centerX} y={height - 10} textAnchor="middle" className="chat-a2ui-chart-label">{xLabel}</text>}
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
 unit?: string;
 yMin?: number;
 yMax?: number;
 showValues?: boolean;
 weight?: number;
}) {
 const titleId = useId();
 const areaId = useId();
 const {ref, width} = useChartWidth();
 const [activeIndex, setActiveIndex] = useState<number | null>(null);
 const normalized = normalizeCartesianChart(props);
 if (!normalized.data) return null;
 const data = normalized.data;
 const allValues = data.series.flatMap(s => s.values);
 const hasNegative = allValues.some(v => v < 0);
 const scale = computeAxisScale(allValues, {includeZero: !hasNegative && Math.min(...allValues) >= 0 && Math.min(...allValues) < Math.max(...allValues) * 0.35, yMin: data.yMin, yMax: data.yMax, tickCount: 5});

 const tickLabels = scale.ticks.map(t => formatChartValue(t, data.unit));
 const maxTickWidth = Math.max(...tickLabels.map(label => estimateTextWidth(label, 11)));
 const padLeft = Math.min(76, Math.max(36, Math.ceil(maxTickWidth) + 12));
 const padRight = 16;
 const padTop = props.showValues ? 22 : 14;
 const padBottom = 30;
 const height = width < 340 ? 206 : width < 520 ? 228 : 250;
 const plotWidth = Math.max(80, width - padLeft - padRight);
 const plotHeight = Math.max(80, height - padTop - padBottom);
 const range = scale.max - scale.min || 1;
 const yOf = (value: number) => padTop + ((scale.max - value) / range) * plotHeight;
 const count = data.categories.length;
 const xPad = count === 1 ? plotWidth / 2 : Math.min(28, plotWidth / (count * 2.2));
 const innerSpan = Math.max(1, plotWidth - xPad * 2);
 const xOf = (index: number) => count === 1 ? padLeft + plotWidth / 2 : padLeft + xPad + (index / (count - 1)) * innerSpan;
 const slotWidth = count === 1 ? plotWidth : innerSpan / Math.max(1, count - 1);
 const maxLineCatWidth = Math.max(...data.categories.map(c => estimateTextWidth(c, 11)));
 const labelSkip = maxLineCatWidth > slotWidth - 4 ? Math.max(1, Math.ceil((maxLineCatWidth + 6) / Math.max(14, slotWidth))) : 1;
 const showInlineValues = !!props.showValues && slotWidth >= 42;
 const showUnitOnValue = slotWidth >= 62;

 const seriesCount = data.series.length;
 const legendSeries = data.series.map((s, i) => ({name: s.name, color: seriesColor(i, s.tone)}));
 const activeReadout = activeIndex !== null && activeIndex < count
  ? `${data.categories[activeIndex]} · ${data.series.map(s => `${s.name} ${formatChartValue(s.values[activeIndex], data.unit)}`).join(' · ')}`
  : undefined;
 const summary = `${props.title ?? 'Line chart'}: ${data.categories.map((cat, idx) => `${cat} (${data.series.map(s => `${s.name} ${formatChartValue(s.values[idx], data.unit)}`).join(', ')})`).join('; ')}`;

 return <figure className="chat-a2ui-chart" data-chart="line" style={{flex: props.weight}} aria-labelledby={props.title ? titleId : undefined}>
  <ChartHeader title={props.title} unit={data.unit} readout={activeReadout} series={seriesCount > 1 || (seriesCount === 1 && data.series[0].name !== props.title) ? legendSeries : undefined} legendKind="line"/>
  <div className="chat-a2ui-chart-stage" ref={ref} onMouseLeave={() => setActiveIndex(null)}>
   <svg className="chat-a2ui-chart-svg" role="img" aria-label={summary} viewBox={`0 0 ${width} ${height}`} width={width} height={height}>
    <title id={titleId}>{summary}</title>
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
       const collidesAbove = showInlineValues && data.series.some((other, oIndex) => oIndex < sIndex && Math.abs(yOf(other.values[pIndex]) - p.y) < 16);
       const valueText = showUnitOnValue ? formatChartValue(p.value, data.unit) : formatChartNumber(p.value);
       return <g key={pIndex}>
        <circle cx={p.x} cy={p.y} r={isHovered ? 4.8 : 3.5} fill={color} className="chat-a2ui-chart-point"/>
        {showInlineValues && <text x={p.x} y={collidesAbove ? Math.min(padTop + plotHeight - 4, p.y + 15) : Math.max(12, p.y - 8)} textAnchor="middle" className="chat-a2ui-chart-value">{valueText}</text>}
       </g>;
      })}
     </g>;
    })}
    {data.categories.map((category, catIndex) => {
     const x = xOf(catIndex);
     const half = count === 1 ? plotWidth / 2 : slotWidth / 2;
     const showTick = labelSkip === 1 || catIndex % labelSkip === 0 || (catIndex === count - 1 && (count - 1) % labelSkip >= Math.ceil(labelSkip / 2));
     const xLabel = fitLabel(category, Math.max(24, slotWidth * labelSkip - 4), 11.5);
     return <g key={catIndex} onMouseEnter={() => setActiveIndex(catIndex)} onClick={() => setActiveIndex(current => current === catIndex ? null : catIndex)}>
      <rect x={Math.max(padLeft, x - half)} y={padTop} width={Math.min(plotWidth, half * 2)} height={plotHeight + padBottom} fill="transparent" className="chat-a2ui-chart-hit-line"/>
      {showTick && <text x={x} y={height - 10} textAnchor="middle" className="chat-a2ui-chart-label">{xLabel}</text>}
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
 const titleId = useId();
 const [activeIndex, setActiveIndex] = useState<number | null>(null);
 const normalized = normalizePieChart(props);
 if (!normalized.data) return null;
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

 const totalLabel = typeof document !== 'undefined' && document.documentElement.lang.toLowerCase().startsWith('zh') ? '合计' : 'Total';
 const activeSlice = activeIndex !== null ? data.slices[activeIndex] : undefined;
 const activeReadout = activeSlice
  ? `${activeSlice.label} · ${formatChartValue(activeSlice.value, data.unit)}${showPercent ? ` (${formatChartPercent(activeSlice.share)})` : ''}`
  : undefined;
 const summary = `${props.title ?? 'Pie chart'}: ${data.slices.map(s => `${s.label} ${formatChartValue(s.value, data.unit)} (${formatChartPercent(s.share)})`).join('; ')}`;

 return <figure className="chat-a2ui-chart" data-chart="pie" style={{flex: props.weight}} aria-labelledby={props.title ? titleId : undefined}>
  <ChartHeader title={props.title} unit={data.unit} readout={activeReadout}/>
  <div className="chat-a2ui-pie-body" onMouseLeave={() => setActiveIndex(null)}>
   <div className="chat-a2ui-pie-visual">
    <svg className="chat-a2ui-chart-svg chat-a2ui-pie-svg" role="img" aria-label={summary} viewBox={`0 0 ${size} ${size}`} width={size} height={size}>
     <title id={titleId}>{summary}</title>
     {arcs.map(arc => {
      const dimmed = activeIndex !== null && activeIndex !== arc.index;
      if (arc.full) {
       return props.donut
        ? <circle key={arc.index} cx={cx} cy={cy} r={(outerR + innerR) / 2} fill="none" stroke={arc.color} strokeWidth={outerR - innerR}
           className="chat-a2ui-pie-slice" data-dimmed={dimmed || undefined} onMouseEnter={() => setActiveIndex(arc.index)}/>
        : <circle key={arc.index} cx={cx} cy={cy} r={outerR} fill={arc.color}
           className="chat-a2ui-pie-slice" data-dimmed={dimmed || undefined} onMouseEnter={() => setActiveIndex(arc.index)}/>;
      }
      return <path key={arc.index} d={arc.path} fill={arc.color} className="chat-a2ui-pie-slice"
       data-dimmed={dimmed || undefined} onMouseEnter={() => setActiveIndex(arc.index)}
       onClick={() => setActiveIndex(current => current === arc.index ? null : arc.index)}/>;
     })}
     {props.donut && <g className="chat-a2ui-pie-center" aria-hidden="true">
      <text x={cx} y={cy - 3} textAnchor="middle" className="chat-a2ui-pie-total">
       {activeSlice ? formatChartPercent(activeSlice.share) : formatChartValue(data.total, data.unit)}
      </text>
      <text x={cx} y={cy + 14} textAnchor="middle" className="chat-a2ui-pie-sublabel">
       {fitLabel(activeSlice ? activeSlice.label : totalLabel, 84, 11)}
      </text>
     </g>}
    </svg>
   </div>
   <ul className="chat-a2ui-pie-legend" role="list">
    {data.slices.map((slice, index) => <li key={index} className="chat-a2ui-pie-legend-row"
     data-active={activeIndex === index || undefined}
     onMouseEnter={() => setActiveIndex(index)}
     onClick={() => setActiveIndex(current => current === index ? null : index)}>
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
 return <table className="chat-a2ui-sr-only">
  {title && <caption>{title}</caption>}
  <thead><tr><th scope="col">Item</th><th scope="col">Value</th><th scope="col">Share</th></tr></thead>
  <tbody>{data.slices.map((slice, index) => <tr key={index}>
   <th scope="row">{slice.label}</th>
   <td>{formatChartValue(slice.value, data.unit)}</td>
   <td>{formatChartPercent(slice.share)}</td>
  </tr>)}</tbody>
 </table>;
}
