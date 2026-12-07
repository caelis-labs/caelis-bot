import {DataContext} from '@a2ui/web_core';
import {inspectChatSurface} from './chat-a2ui-compile.ts';
import {fieldText} from './chat-a2ui-functions.ts';

const labels = {
 en: {button: 'Button label', options: 'Options', value: 'Value', yes: 'Yes', no: 'No'},
 zh: {button: '按钮标签', options: '选项', value: '数值', yes: '是', no: '否'},
};

function literal(value: unknown) {
 return (fieldText(value) ?? '').replace(/[\r\n\t]+/g, ' ').trim()
  .replace(/(?:file:\/\/|[A-Za-z]:[\\/]|\/(?:Users|home|private|tmp|var|mnt|Volumes|etc|opt|root)\/)[^\s"'<>|]+/gi, '…')
  .replace(/[\\`*_{}\[\]<>|]/g, '\\$&')
  .replace(/^([#~+!-]|\d+[.)])(?=\s|$)/, marker => marker.replace(/.$/, '\\$&'));
}

const bold = (value: string) => value ? `**${value}**` : '';
const join = (pieces: string[], separator = '\n\n') => pieces.filter(Boolean).join(separator);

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
    case 'Text': {
     const value = display(node.text);
     return node.variant === 'title' || /^h[1-6]$/.test(String(node.variant)) ? bold(value) : value;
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
    case 'Table': {
     const headers = (node.headers as string[]).map(literal);
     const rows = resolve(node.rows);
     const line = (cells: string[]) => '| ' + cells.join(' | ') + ' |';
     return join([line(headers), line(headers.map(() => '---')),
      ...(Array.isArray(rows) ? rows.filter(Array.isArray).map(row => line(headers.map((_, index) => literal(row[index])))) : [])], '\n');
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
    case 'Button': return field(copy.button, render(node.child, context));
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
root = Card(Column([Text("Sample", "title"), comparison, options, TextField("Day", $/form/day), choice, Button(Text("Reset"), action=Event("set", {"/form/choice":[]}))]))
comparison = Table(headers=["Option"],rows=[["A"],["B"]])
options = List(_template($/rows, row))
$/rows = [{label:"A",price:12.5},{label:"B",price:18}]
row = Row([Text($label),Text(formatNumber($price,2))])
choice = ChoicePicker(label="Choice",options=[{label:"A",value:"a"},{label:"B",value:"b"}],value=$/form/choice)
`;
if (!projectChannelCard(bootstrapSource, false)) {
 throw new Error('Could not initialize the channel card catalog.');
}
