import type {Question} from './chat-a2ui-study.ts';
import {DataContext} from '@a2ui/web_core';
import {inspectChatSurface} from './chat-a2ui-compile.ts';
import type {FlowChart, Timeline} from './chat-a2ui-catalog.ts';
import {fieldText} from './chat-a2ui-functions.ts';
import {formatChartPercent, formatChartValue, normalizeCartesianChart, normalizePieChart} from './chat-a2ui-chart-data.ts';

const labels = {
 en: {status: {done:'Done', running:'In progress', pending:'Pending', blocked:'Blocked', failed:'Failed'}, button: 'Button label', options: 'Options', value: 'Value', yes: 'Yes', no: 'No', category: 'Category', item: 'Item', share: 'Share',
  chartUnavailable: 'Chart data is missing or invalid.'},
 zh: {status: {done:'已完成', running:'进行中', pending:'待开始', blocked:'受阻', failed:'失败'}, button: '按钮标签', options: '选项', value: '数值', yes: '是', no: '否', category: '项目', item: '项目', share: '占比',
  chartUnavailable: '图表数据不完整或有误，无法显示。'},
};

function literal(value: unknown) {
 return (fieldText(value) ?? '').replace(/[\r\n\t]+/g, ' ').trim()
  .replace(/(?:file:\/\/|[A-Za-z]:[\\/]|\/(?:Users|home|private|tmp|var|mnt|Volumes|etc|opt|root)\/)[^\s"'<>|]+/gi, '…')
  .replace(/[\\`*_{}\[\]<>|]/g, '\\$&')
  .replace(/^([#~+!-]|\d+[.)])(?=\s|$)/, marker => marker.replace(/.$/, '\\$&'));
}

const bold = (value: string) => value ? `**${value}**` : '';
const join = (pieces: string[], separator = '\n\n') => pieces.filter(Boolean).join(separator);

function chartValue(context: DataContext, value: unknown) {
 try { return context.resolveDynamicValue<unknown>(value); }
 catch { return undefined; }
}

export function projectChannelCard(source: string, chinese: boolean): string {
 const copy = labels[chinese ? 'zh' : 'en'];
 let projected = '';
 inspectChatSurface(source, (message, surface) => {
  const components = new Map(message.createSurface.components?.map(component => [component.id, component]));
  function render(id: unknown, context: DataContext): string {
   const node = typeof id === 'string' ? components.get(id) : undefined;
   if (!node) return '';
   const resolve = (value: unknown) => context.resolveDynamicValue<unknown>(value);
   const display = (value: unknown) => literal(resolve(value));
   const field = (label: string, value: string) => join([bold(label), value], ' · ');
   const children = (): string[] => {
    if (Array.isArray(node.children)) return node.children.map((child: unknown) => render(child, context));
    const template = node.children as {path: string; componentId: string} | undefined;
    if (!template) return [];
    const items = resolve({'@path': template.path});
    if (!Array.isArray(items)) return [];
    return items.slice(0, 12).map((_, index) =>
     render(template.componentId, context.nested(`${template.path}/${index}`, index)));
   };
   switch (node.component) {
    case 'Flashcard': return join([bold(display(node.front)), display(node.back)]);
    case 'Quiz': return join((node.questions as Question[]).map(({prompt, options}, index) =>
     join([String(index + 1) + '. ' + literal(prompt), ...(options ?? []).map(option => '- ' + literal(option))], '\n')));
    case 'Setting': return join([bold(display(node.label)), display(node.description), render(node.child, context)], ' · ');
    case 'Toolbar':
    case 'Disclosure': return join([bold(display(node.title)), render(node.child, context)]);
    case 'CodeBlock': return node.code.split('\n').map(literal).join('\n');
    case 'Text': {
     const value = display(node.text);
     return node.variant === 'heading' || node.variant === 'title' || /^h[1-6]$/.test(String(node.variant)) ? bold(value) : value;
    }
    case 'Row':
    case 'Grid': {
     const cells = children();
     return join(cells, cells.some(value => value.includes('\n')) ? '\n\n' : ' · ');
    }
    case 'Column': return join(children());
    case 'List': return join(children().filter(Boolean).map(child => '- ' + child.replaceAll('\n', '\n  ')), '\n');
    case 'Card':
    case 'Cell': return render(node.child, context);
    case 'Form': return join([bold(display(node.title)), render(node.child, context)]);
    case 'Show': return resolve(node.when) === true ? render(node.child, context) : '';
    case 'Tabs': return join((node.tabs as {title: unknown; child: string}[]).map(tab =>
     join([bold(display(tab.title)), render(tab.child, context)])));
    case 'Status': return join((node.rows as [keyof typeof copy.status, string][]).map(([state, label]) =>
     '- ' + field(copy.status[state], literal(label))), '\n');
    case 'Metrics': return join((node.rows as string[][]).map(([label, value]) =>
     '- ' + field(literal(label), literal(value))), '\n');
    case 'Details': return join([bold(literal(node.title)), literal(node.body)]);
    case 'Table': {
     const headers = (node.headers as string[]).map(literal);
     const rows = resolve(node.rows);
     const line = (cells: string[]) => '| ' + cells.join(' | ') + ' |';
     return join([line(headers), line(headers.map(() => '---')),
      ...(Array.isArray(rows) ? rows.filter(Array.isArray).map(row => line(headers.map((_, index) => literal(row[index])))) : [])], '\n');
    }
    case 'FlowChart': {
     const {nodes, edges}: FlowChart = {nodes: node.nodes, edges: node.edges};
     const steps = nodes.map((name, index) => {
      const paths = edges?.filter(edge => edge.from === index + 1).map(edge =>
       join([literal(edge.label), `→ ${edge.to}. ${literal(nodes[edge.to - 1])}`], ' '));
      return join([`${index + 1}. ${literal(name)}`, ...(paths ?? []).map(path => `   - ${path}`)], '\n');
     });
     return join([bold(literal(node.title)), steps.join('\n')]);
    }
    case 'Timeline': {
     const events: Timeline['events'] = node.events;
     return join([bold(literal(node.title)), events.map(event => '- ' + join([
      bold(literal(event.date)), literal(event.title), literal(event.detail),
     ], ' · ')).join('\n')]);
    }
    case 'LineChart':
    case 'BarChart': {
     const parsed = normalizeCartesianChart({
      title: node.title, categories: chartValue(context, node.categories),
      series: chartValue(context, node.series), values: chartValue(context, node.values),
      yMin: node.yMin,
      yMax: node.yMax,
      unit: node.unit,
     }, copy.value);
     if (!parsed.data) return field(literal(node.title), copy.chartUnavailable);
     const {categories, series, unit} = parsed.data;
     const headers = [literal(copy.category), ...series.map(s => literal(s.name))];
     const line = (cells: string[]) => '| ' + cells.join(' | ') + ' |';
     const table = join([
      line(headers),
      line(headers.map(() => '---')),
      ...categories.map((category, row) => line([literal(category), ...series.map(s => literal(formatChartValue(s.values[row], unit)))])),
     ], '\n');
     return join([bold(literal(node.title)), table]);
    }
    case 'PieChart': {
     const parsed = normalizePieChart({
      slices: chartValue(context, node.slices),
      unit: node.unit,
     });
     if (!parsed.data) return field(literal(node.title), copy.chartUnavailable);
     const {slices, unit} = parsed.data;
     const showPercent = node.showPercent !== false;
     const headers = showPercent ? [literal(copy.item), literal(copy.value), literal(copy.share)] : [literal(copy.item), literal(copy.value)];
     const line = (cells: string[]) => '| ' + cells.join(' | ') + ' |';
     const table = join([
      line(headers),
      line(headers.map(() => '---')),
      ...slices.map(slice => line(showPercent
       ? [literal(slice.label), literal(formatChartValue(slice.value, unit)), literal(formatChartPercent(slice.share))]
       : [literal(slice.label), literal(formatChartValue(slice.value, unit))])),
     ], '\n');
     return join([bold(literal(node.title)), table]);
    }
    case 'TextField': return field(display(node.label), node.variant === 'obscured' ? '' : display(node.value) || display(node.placeholder));
    case 'CheckBox': return field(display(node.label), resolve(node.value) === true ? copy.yes : copy.no);
    case 'Slider': return field(display(node.label) || copy.value, display(node.value ?? node.min) || '0');
    case 'ChoicePicker': {
     const value = resolve(node.value);
     const selected = Array.isArray(value) ? value : [value];
     const options = (node.options as {label: unknown; value: unknown}[]).map(option =>
      '- ' + (selected.includes(resolve(option.value)) ? '✓ ' : '') + display(option.label));
     return join([bold(display(node.label) || copy.options), options.join('\n')]);
    }
    case 'Button': return field(copy.button, display(node.label) || render(node.child, context));
    case 'Image': return display(node.description);
    case 'Icon': return display(node.label);
    case 'Divider': return '';
    default: return '';
   }
  }
  projected = render(surface.rootId, new DataContext(surface, '/'));
 });
 return projected;
}

// Load the pinned parser's DFA and catalog schema caches with trusted input
// before the Go host applies a per-card budget to model input.
const bootstrapSource = `
$/form = {day:"Saturday",choice:["a"]}
root = Card(Column([Text("Sample", "title"), comparison, bar, line, pie, options, TextField("Day", $/form/day), choice, Button(Text("Reset"), action=Event("set", {"/form/choice":[]}))]))
comparison = Table(headers=["Option"],rows=[["A"],["B"]])
bar = BarChart(title="Bars",categories=["A","B"],series=[{name:"Now",values:[10,20]}],unit="%")
line = LineChart(title="Trend",categories=["D1","D2"],series=[{name:"Rate",values:[1,2]}])
pie = PieChart(title="Share",slices=[{label:"A",value:60},{label:"B",value:40}])
options = List(_template($/rows, row))
$/rows = [{label:"A",price:12.5},{label:"B",price:18}]
row = Row([Text($label),Text(formatNumber($price,2))])
choice = ChoicePicker(label="Choice",options=[{label:"A",value:"a"},{label:"B",value:"b"}],value=$/form/choice)
`;
if (!projectChannelCard(bootstrapSource, false)) {
 throw new Error('Could not initialize the channel card catalog.');
}
