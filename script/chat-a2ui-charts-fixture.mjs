import {readFileSync} from 'node:fs';

const resourceSource = readFileSync(new URL('./fixtures/a2ui/resource-utilization.a2ui', import.meta.url), 'utf8');
const calculatorSource = readFileSync(new URL('./fixtures/a2ui/calculator.a2ui', import.meta.url), 'utf8');

const syntheticChartsSource = [
 '$/months = ["1月","2月","3月","4月","5月","6月"]',
 '$/latency = [{name:"P50",values:[42,39,44,37,35,33]},{name:"P95",values:[118,112,126,104,96,89]}]',
 '$/share = [{label:"热数据",value:142},{label:"温数据",value:88},{label:"归档备份",value:54},{label:"日志缓存",value:26}]',
 'root = Card(Column([Text("服务延迟趋势与存储构成","title"),charts]))',
 'charts = Row([trend,breakdown])',
 'trend = LineChart(title="接口响应延迟",categories=$/months,series=$/latency,unit="ms",showValues=true,weight=1)',
 'breakdown = PieChart(title="存储层级占比",slices=$/share,unit="TB",donut=true,weight=1)',
].join('\n');

export const a2uiChartsFixture = String.raw`
window.fixtureA2uiCharts = async () => {
 const mode = ${JSON.stringify(process.env.BOT_PREVIEW_A2UI_CASE ?? 'charts-wide')};
 const files = {
  'fixture-resource-a2ui': ${JSON.stringify(resourceSource)},
  'fixture-synthetic-charts-a2ui': ${JSON.stringify(syntheticChartsSource)},
  'fixture-calculator-a2ui': ${JSON.stringify(calculatorSource)},
 };
 window.fixtureA2uiFileRead = handle => {
  if (!(handle in files)) throw Error('Unexpected handle: ' + handle);
  return {text: files[handle], truncated: false};
 };
 const items = [
  {
   id: 'charts-resource-reply',
   turnKey: 'charts-resource-reply',
   kind: 'assistant',
   status: 'completed',
   text: '核心资源利用率与 30 天预测如下（Ceph 预计上升 4.2 个百分点，内存与 CPU 回落，OSS 维持低水位）：\n\n[resource-utilization.a2ui](resource-utilization.a2ui#sha256=fixture)',
   links: [{destination: 'resource-utilization.a2ui#sha256=fixture', file: {id: 'fixture-resource-a2ui', name: 'resource-utilization.a2ui', a2ui: true}}],
   artifacts: [],
  },
  {
   id: 'charts-synthetic-reply',
   turnKey: 'charts-synthetic-reply',
   kind: 'tool',
   status: 'completed',
   text: '',
   artifacts: [{id: 'fixture-synthetic-charts-a2ui', name: 'service-metrics.a2ui', a2ui: true}],
  },
  {
   id: 'charts-compact-reply',
   turnKey: 'charts-compact-reply',
   kind: 'assistant',
   status: 'completed',
   text: '附带紧凑小卡片验收：\n\n[Calculator.a2ui](Calculator.a2ui#sha256=fixture)',
   links: [{destination: 'Calculator.a2ui#sha256=fixture', file: {id: 'fixture-calculator-a2ui', name: 'Calculator.a2ui', a2ui: true}}],
   artifacts: [],
  },
 ];
 window.fixtureTarget = 'charts-resource-reply';
 const wait = async (label, predicate) => {
  const deadline = performance.now() + 6000;
  while (!predicate()) {
   if (performance.now() > deadline) throw Error(label);
   await new Promise(resolve => requestAnimationFrame(resolve));
  }
 };
 const paint = () => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
 const resize = async width => {
  if (innerWidth !== width && window.webkit?.messageHandlers?.historyLifecycle) {
   window.webkit.messageHandlers.historyLifecycle.postMessage({width});
   await wait('native width ' + width, () => innerWidth === width);
  }
  await paint();
  await new Promise(resolve => setTimeout(resolve, 80));
  await paint();
 };
 const rect = el => el.getBoundingClientRect();
 const round = n => Math.round(n * 10) / 10;
 try {
  Object.assign(snapshot, {items, phase: 'completed', currentTurn: '', canSend: true, canSteer: false, canInterrupt: false, activity: null});
  revision++;
  await wait('all three chart and compact cards rendered', () =>
   document.querySelector('[data-message-id="charts-resource-reply"] [data-chart="bar"] svg') &&
   document.querySelector('[data-message-id="charts-resource-reply"] .chat-a2ui-table table') &&
   document.querySelector('[data-message-id="charts-synthetic-reply"] [data-chart="line"] svg') &&
   document.querySelector('[data-message-id="charts-synthetic-reply"] [data-chart="pie"] svg') &&
   document.querySelector('[data-message-id="charts-compact-reply"] .chat-a2ui-grid')
  );
  const measure = viewport => {
   const scroll = document.querySelector('.chat-scroll');
   const bubbles = document.querySelector('.chat-content');
   const resMsg = document.querySelector('[data-message-id="charts-resource-reply"] .message');
   const resFile = resMsg.querySelector('.chat-a2ui-file');
   const barSvg = resFile.querySelector('[data-chart="bar"] svg');
   const table = resFile.querySelector('.chat-a2ui-table');
   const synMsg = document.querySelector('[data-message-id="charts-synthetic-reply"] .message');
   const synFile = synMsg.querySelector('.chat-a2ui-file');
   const synRow = synFile.querySelector('.chat-a2ui-row');
   const lineSvg = synFile.querySelector('[data-chart="line"] svg');
   const pieSvg = synFile.querySelector('[data-chart="pie"] svg');
   const calcMsg = document.querySelector('[data-message-id="charts-compact-reply"] .message');
   const calcCard = calcMsg.querySelector('.chat-a2ui-card');
   const overflow = scroll.scrollWidth > scroll.clientWidth + 1 || document.documentElement.scrollWidth > viewport + 1;
   return {
    viewport,
    chatWidth: round(rect(bubbles).width),
    resourceFileWidth: round(rect(resFile).width),
    resourceBodyWidth: round(rect(resMsg.querySelector('.markdown-body')).width),
    barSvgWidth: round(rect(barSvg).width),
    tableWidth: round(rect(table).width),
    syntheticFileWidth: round(rect(synFile).width),
    syntheticRowDir: getComputedStyle(synRow).flexDirection,
    lineSvgWidth: round(rect(lineSvg).width),
    pieSvgWidth: round(rect(pieSvg).width),
    calcCardWidth: round(rect(calcCard).width),
    overflow,
   };
  };

  await resize(1280);
  const wide = measure(1280);
  if (wide.overflow) throw Error('wide overflow: ' + JSON.stringify(wide));
  if (wide.resourceFileWidth < 900 || Math.abs(wide.resourceFileWidth - wide.resourceBodyWidth) > 2) {
   throw Error('wide resource .chat-a2ui-file did not fill message content: ' + JSON.stringify(wide));
  }
  if (wide.syntheticFileWidth < 900 || wide.syntheticRowDir !== 'row') {
   throw Error('wide artifact charts did not expand or lay out side-by-side: ' + JSON.stringify(wide));
  }
  if (wide.barSvgWidth < 800 || wide.lineSvgWidth < 360 || wide.pieSvgWidth < 160) {
   throw Error('wide SVG charts too small: ' + JSON.stringify(wide));
  }
  if (wide.calcCardWidth < 300 || wide.calcCardWidth > 400) {
   throw Error('compact calculator card width unreasonable on wide viewport: ' + JSON.stringify(wide));
  }

  await resize(380);
  const narrow = measure(380);
  if (narrow.overflow) throw Error('narrow overflow: ' + JSON.stringify(narrow));
  if (narrow.syntheticRowDir !== 'column') {
   throw Error('narrow charts row did not stack: ' + JSON.stringify(narrow));
  }
  if (narrow.resourceFileWidth > 340 || narrow.resourceFileWidth < 220) {
   throw Error('narrow resource card width unexpected: ' + JSON.stringify(narrow));
  }
  if (narrow.calcCardWidth > 340 || narrow.calcCardWidth < 220) {
   throw Error('narrow compact card width unexpected: ' + JSON.stringify(narrow));
  }

  const showOnly = async (subset, targetWidth) => {
   snapshot.items = subset;
   revision++;
   await wait('subset rendered', () =>
    document.querySelectorAll('[data-message-id]').length === subset.length &&
    subset.every(item => document.querySelector('[data-message-id="' + item.id + '"] .chat-a2ui-surface'))
   );
   await resize(targetWidth);
  };
  if (mode === 'charts-wide') {
   await showOnly([items[0]], 1280);
  } else if (mode === 'charts-wide-lower') {
   await showOnly([items[1], items[2]], 1280);
  } else if (mode === 'charts-narrow') {
   await showOnly([items[0]], 380);
  } else if (mode === 'charts-narrow-lower') {
   await showOnly([items[1]], 380);
  } else if (mode === 'charts-narrow-compact') {
   await showOnly([items[2]], 380);
  }
  await paint();
  const scroll = document.querySelector('.chat-scroll');
  if (scroll) scroll.scrollTop = 0;
  await paint();
  window.fixtureExpected = {ok: true, mode, wide, narrow, viewport: innerWidth, theme: document.documentElement.dataset.mode};
 } catch (error) {
  window.fixtureExpected = {ok: false, mode, error: String(error)};
 }
};
`;
