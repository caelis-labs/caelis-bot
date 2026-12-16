const longCategories = JSON.stringify([
 'First WWWWWWWWWWWWWWWWWWWWWWWWWW label',
 ...Array.from({length: 10}, (_, index) => 'Region ' + (index + 2)),
 '末尾超长分类标签需要在窗口内部完整省略 WWWWWWWWWWWWWWWWW',
]);
const delayed = [
 '$/rows = [{categories:[],series:[{name:"Late series",values:[4,5,6]}]}]',
 'root = Card(Column([controls,plots]))',
 'controls = Row([load,clear])',
 'load = Button(Text("Load chart data"),action=Event("set",{"/rows/0/categories":["Late A","Late B","Late C"]}))',
 'clear = Button(Text("Clear chart data"),action=Event("set",{"/rows/0/categories":[]}))',
 'plots = List(_template($/rows,trend))',
 'trend = LineChart(title="Delayed data",categories=$categories,series=$series)',
].join('\n');
const geometry = [
 '$/labels = ' + longCategories,
 '$/series = [{name:"Regions",values:[1,2,3,4,5,6,7,8,9,10,11,12]}]',
 'root = Card(Column([signed,baseline,longBar,longLine]))',
 'signed = BarChart(title="Signed values",categories=["Low","Mid","High"],series=[{name:"Delta",values:[-10,-3,8]}],yMin=-10,yMax=10,showValues=true)',
 'baseline = BarChart(title="Positive baseline",categories=["Exact","Near","Above"],series=[{name:"Baseline",values:[0.3,0.30000000000000004,0.31]}],yMin=0.3,yMax=0.4,showValues=true)',
 'longBar = BarChart(title="Long bar categories",categories=$/labels,series=$/series)',
 'longLine = LineChart(title="Long line categories",categories=$/labels,series=$/series)',
].join('\n');
const pies = [
 'root = Card(Column([ring,disk,sharing]))',
 'ring = PieChart(title="Storage ring",slices=[{label:"Archive",value:7},{label:"Hot",value:0}],unit="TB",donut=true)',
 'disk = PieChart(title="Storage disk",slices=[{label:"Archive",value:7}],unit="TB")',
 'sharing = PieChart(slices=[{label:"Archive",value:7},{label:"Hot",value:3}],unit="TB",donut=true)',
].join('\n');

const readings = [
 'root = Column([small,amount,near])',
 'small = LineChart(title="每笔处理费",categories=["周一","周二","周三","周四"],values=[0.001,0.003,0.002,0.004],unit="元",showValues=true)',
 'amount = BarChart(title="分站年度累计交易额",categories=["上海浦东服务中心","北京朝阳服务中心","深圳南山服务中心","广州越秀服务中心"],series=[{name:"本期交易金额（含税）",values:[127456789,143852907,140151348,165316899]},{name:"上年同期交易金额（含税）",values:[122345611,131071521,148131213,154891923]}],unit="元",showValues=true)',
 'near = LineChart(title="各区域月度订单",categories=["一月","二月","三月","四月","五月"],series=[{name:"华北",values:[262,335,358,410,369]},{name:"华东",values:[264,337,360,412,371]},{name:"华南",values:[266,339,362,414,373]}],unit="单",showValues=true)',
].join('\n');

export const a2uiChartRegression = String.raw`
window.fixtureA2uiChartRegression = async (mode) => {
 const sources = ${JSON.stringify({delayed, geometry, pies})};
 const items = Object.entries(sources).map(([id, body]) => ({
  id, turnKey: id, kind: 'assistant', status: 'completed', artifacts: [],
  text: '<a2ui>\n' + body + '\n</a2ui>',
 }));
 const wait = async (label, condition) => {
  const deadline = performance.now() + 4500;
  while (!condition()) {
   if (performance.now() > deadline) throw Error(label);
   await new Promise(resolve => requestAnimationFrame(resolve));
  }
 };
 const check = (condition, label) => { if (!condition) throw Error(label); };
 const paint = () => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
 const resize = async width => {
  window.webkit.messageHandlers.historyLifecycle.postMessage({width});
  await wait('native viewport ' + width, () => innerWidth === width);
  await paint();
 };
 const row = id => document.querySelector('[data-message-id="' + id + '"]');
 const delayedStage = () => row('delayed')?.querySelector('.chat-a2ui-chart-stage');
 const delayedButton = text => [...(row('delayed')?.querySelectorAll('button') ?? [])].find(el => el.textContent.trim() === text);
 const viewWidth = stage => stage?.querySelector('svg').viewBox.baseVal.width;
 const measured = stage => stage && viewWidth(stage) === Math.round(stage.getBoundingClientRect().width);
 const frames = {};
 const originalResizeObserver = window.ResizeObserver;
 const observed = new Map();
 window.ResizeObserver = class extends originalResizeObserver {
  observe(target, options) {
   if (target.matches('.chat-a2ui-chart-stage')) {
    this.chartStage = target;
    observed.set(target, true);
   }
   super.observe(target, options);
  }
  disconnect() {
   if (this.chartStage) observed.set(this.chartStage, false);
   super.disconnect();
  }
 };
 window.fixtureTarget = mode === 'charts-regression-pie' ? 'pies' : 'geometry';
 try {
  await resize(380);
  Object.assign(snapshot, {items, phase: 'completed', currentTurn: '', canSend: true, canSteer: false, canInterrupt: false, activity: null});
  revision++;
  await wait('delayed chart slot', () => row('delayed')?.querySelector('.chat-a2ui-slot'));
  const scroller = document.querySelector('.chat-scroll');
  scroller.dispatchEvent(new WheelEvent('wheel',{deltaY:-scroller.scrollHeight}));
  scroller.scrollTop = 0;
  await wait('delayed chart controls', () => delayedButton('Load chart data'));
  check(!delayedStage(), 'chart stage should be absent before data');
  const surface = row('delayed').querySelector('.chat-a2ui-surface');
  delayedButton('Load chart data').click();
  await wait('late chart measured at attachment', () => measured(delayedStage()));
  const firstStage = delayedStage();
  check(observed.get(firstStage) === true, 'late chart has no ResizeObserver');
  frames.delayedNarrow = viewWidth(firstStage);
  await resize(720);
  await wait('late chart followed width change', () => measured(firstStage) && viewWidth(firstStage) > frames.delayedNarrow + 100);
  frames.delayedWide = viewWidth(firstStage);
  delayedButton('Clear chart data').click();
  await wait('detached chart observer disconnected', () => !delayedStage() && observed.get(firstStage) === false);
  await resize(380);
  delayedButton('Load chart data').click();
  await wait('replacement chart measured and observed', () => measured(delayedStage()) && observed.get(delayedStage()) === true);
  const secondStage = delayedStage();
  check(secondStage !== firstStage && row('delayed').querySelector('.chat-a2ui-surface') === surface, 'data update replaced the card or reused its detached stage');
  frames.replacement = viewWidth(secondStage);
  await resize(420);
  await wait('replacement chart followed width change', () => measured(secondStage) && viewWidth(secondStage) > frames.replacement);
  frames.replacementResized = viewWidth(secondStage);
  snapshot.items = items.slice(1);
  revision++;
  await wait('chart unmounted with its observer disconnected', () => !row('delayed') && observed.get(secondStage) === false);
  await resize(380);

  await wait('reference charts mounted', () => row('geometry')?.querySelectorAll('figure').length === 4 && row('pies')?.querySelectorAll('figure').length === 3);
  const [signed, baseline, longBar, longLine] = row('geometry').querySelectorAll('figure');
  const low = signed.querySelector('.chat-a2ui-chart-group');
  const number = low.querySelector('.chat-a2ui-chart-value');
  const category = low.querySelector('.chat-a2ui-chart-label');
  const bar = low.querySelector('.chat-a2ui-chart-bar');
  check(bar && number?.textContent === '-10' && category?.textContent === 'Low', 'negative bar and both labels must be visible');
  const separation = category.getBoundingClientRect().top - number.getBoundingClientRect().bottom;
  check(separation >= 2 && number.getBoundingClientRect().top >= bar.getBoundingClientRect().bottom, 'negative value collides with its bar or category');
  frames.negativeLabelGap = Math.round(separation * 10) / 10;
  const heights = [...baseline.querySelectorAll('.chat-a2ui-chart-group')].map(group => Number(group.querySelector('.chat-a2ui-chart-bar')?.getAttribute('height') ?? 0));
  check(heights[0] === 0 && heights[1] === 0 && heights[2] > 0, 'positive baseline incorrectly draws a visible bar');
  frames.baselineHeights = heights;
  frames.narrowLabels = [longBar, longLine].map(figure => {
   const svg = figure.querySelector('svg');
   const viewport = svg.getBoundingClientRect();
   const labels = [...svg.querySelectorAll('.chat-a2ui-chart-label')];
   check(labels[0]?.textContent.startsWith('First') && labels.at(-1)?.textContent.startsWith('末'), 'endpoint labels were omitted');
   const boxes = labels.map(label => label.getBoundingClientRect());
   check(boxes.every((box, i) => box.left >= viewport.left && box.right <= viewport.right && (!i || boxes[i - 1].right < box.left)), 'category labels overflow or overlap');
   return {chart: figure.dataset.chart, width: viewport.width, endpoints: [labels[0].textContent, labels.at(-1).textContent]};
  });
  const scroll = document.querySelector('.chat-scroll');
  check(scroll.scrollWidth <= scroll.clientWidth + 1, 'chart widened the chat: ' + scroll.scrollWidth + ' > ' + scroll.clientWidth);
  const scrollTo = async top => {
   scroll.dispatchEvent(new WheelEvent('wheel', {bubbles: true, deltaY: top - scroll.scrollTop}));
   scroll.scrollTop = top;
   await paint();
  };

  const [ring, disk, sharing] = row('pies').querySelectorAll('figure');
  const total = () => ring.querySelector('.chat-a2ui-pie-sublabel').textContent;
  const readout = chart => chart.querySelector('.chat-a2ui-chart-readout');
  const pieHeaders = () => Array.from(ring.querySelectorAll('thead th'), el => el.textContent).join('/');
  const barHeader = () => signed.querySelector('thead th').textContent;
  const language = (locale, rev) => window.dispatchEvent(new CustomEvent('language-changed', {detail: {preference: locale, locale, revision: rev}}));
  language('en', 10);
  await wait('English aggregate and accessible table headers', () => total() === 'Total' && pieHeaders() === 'Item/Value/Share' && barHeader() === 'Category');
  const tap = target => {
   check(target, 'missing rendered slice');
   const pointer = {bubbles: true, pointerType: 'touch', isPrimary: true};
   target.dispatchEvent(new PointerEvent('pointerover', pointer));
   target.dispatchEvent(new PointerEvent('pointerdown', pointer));
   target.dispatchEvent(new PointerEvent('pointerup', pointer));
   target.dispatchEvent(new PointerEvent('pointerout', pointer));
   // Touch input can also generate a compatibility mouseover before click.
   target.dispatchEvent(new MouseEvent('mouseover', {bubbles: true}));
   target.dispatchEvent(new PointerEvent('click', pointer));
  };
  const circle = ring.querySelector('circle.chat-a2ui-pie-slice');
  check(circle && parseFloat(getComputedStyle(circle).strokeWidth) === 34, 'full donut stroke did not match its ring');
  for (const [chart, selector] of [[ring, 'circle'], [disk, 'circle'], [sharing, 'path']]) {
   const slice = chart.querySelector('.chat-a2ui-pie-slice:is(' + selector + ')');
   const svg = chart.querySelector('svg');
   await scrollTo(scroll.scrollTop + svg.getBoundingClientRect().top - scroll.getBoundingClientRect().top - 30);
   const {left, top, width, height} = svg.getBoundingClientRect();
   const hit = document.elementFromPoint(left + width * (chart === disk ? 0.5 : 159 / 188), top + height / 2);
   check(hit === slice, 'rendered ' + selector + ' at y=' + Math.round(top + height / 2) + ' was hit as ' + hit?.localName);
   tap(hit);
   await wait('touch enables ' + selector + ' readout', () => readout(chart)?.textContent.includes('Archive'));
   tap(slice);
   await wait('touch clears ' + selector + ' readout', () => !readout(chart));
  }
  tap(circle);
  await wait('active ring readout before locale change', () => readout(ring)?.textContent.includes('Archive'));
  language('zh-CN', 11);
  await wait('Chinese table headers on mounted charts', () => pieHeaders() === '项目/数值/占比' && barHeader() === '类别');
  check(circle === ring.querySelector('circle') && readout(ring)?.textContent.includes('Archive'), 'locale switch replaced the slice or discarded selection');
  tap(circle);
  await wait('Chinese aggregate after clearing selection', () => total() === '合计' && !readout(ring));
  for (const figure of [signed, baseline, longBar, longLine, ring, disk, sharing]) {
   const caption = document.getElementById(figure.getAttribute('aria-labelledby'));
   const summary = figure.querySelector('svg[role=img]').getAttribute('aria-label');
   const row = figure.querySelector('tbody tr');
   check(caption?.matches('figcaption:first-child') && caption.parentElement === figure &&
    summary.startsWith(caption.textContent.split(' (')[0] + ':') && summary.includes(row.querySelector('th').textContent) &&
    summary.includes(row.querySelector('td').textContent), 'figure caption did not label the chart or SVG summary lost data');
   check(row.querySelector('th')?.scope === 'row' && [...figure.querySelectorAll('thead th')].every(th => th.scope === 'col'), 'accessible table header scopes missing');
  }
  check(sharing.querySelector('figcaption').textContent === '饼图', 'missing localized untitled pie caption');
  language('en', 12);
  await wait('English restored on same charts', () => total() === 'Total' && pieHeaders() === 'Item/Value/Share' && barHeader() === 'Category');
  frames.touchReadouts = ['donut circle', 'pie circle', 'multi-slice path'];
  frames.languages = ['en', 'zh-CN', 'en'];
  snapshot.items = [{...items[0], id: 'readings', turnKey: 'readings', text: '<a2ui>\n' + ${JSON.stringify(readings)} + '\n</a2ui>'}];
  revision++;
  await wait('precision charts', () => row('readings')?.querySelectorAll('figure').length === 3);
  const checkLabels = figure => {
   const svg = figure.querySelector('svg');
   const viewport = svg.getBoundingClientRect();
   const boxes = [...svg.querySelectorAll('text')].map(el => el.getBoundingClientRect());
   check(boxes.every(b => b.left >= viewport.left - 1 && b.right <= viewport.right + 1), 'clipped chart text');
   check(boxes.every((a, i) => boxes.slice(i + 1).every(b =>
    a.right <= b.left || b.right <= a.left || a.bottom <= b.top || b.bottom <= a.top)), 'overlapping chart text');
  };
  for (const width of [380, 960]) {
   await resize(width);
   const expected = [['0.003 元'], ['143852907 元', '131071521 元'], ['335', '337', '339']];
   for (const [i, figure] of [...row('readings').querySelectorAll('figure')].entries()) {
    checkLabels(figure);
    const exact = () => expected[i].every(value => readout(figure)?.textContent.includes(value));
    const hit = figure.querySelectorAll('.chat-a2ui-chart-hit-line, .chat-a2ui-chart-hit')[1];
    hit.dispatchEvent(new MouseEvent('mouseover', {bubbles: true}));
    await wait('precise pointer reading', exact);
    checkLabels(figure);
    hit.dispatchEvent(new MouseEvent('mouseout', {bubbles: true}));
    await wait('clear pointer reading', () => !readout(figure));
    figure.focus({preventScroll:true});
    check(document.activeElement === figure, 'chart not keyboard reachable');
    const press = key => figure.dispatchEvent(new KeyboardEvent('keydown', {key, bubbles: true}));
    press('Home');
    await wait('first reading', () => readout(figure)?.textContent.startsWith(['周一', '上海', '一月'][i]));
    press('ArrowRight');
    await wait('precise keyboard reading', exact);
    checkLabels(figure);
    press('Escape');
    await wait('clear keyboard reading', () => !readout(figure));
    figure.blur();
   }
  }
  await resize(380);
  snapshot.items = items.filter(item => item.id === window.fixtureTarget);
  revision++;
  await wait('capture reply is the only remaining message', () => row(window.fixtureTarget)?.querySelector('figure') && !row('readings'));
  await scrollTo(0);
  window.fixtureExpected = {ok: true, mode, viewport: innerWidth, ...frames};
 } catch (error) {
  window.fixtureExpected = {ok: false, mode, error: String(error), ...frames};
 } finally {
  window.ResizeObserver = originalResizeObserver;
 }
};
`;
