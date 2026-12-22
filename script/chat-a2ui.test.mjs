import assert from 'node:assert/strict';
import test from 'node:test';
import {createHash} from 'node:crypto';
import {readFileSync, mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {spawnSync} from 'node:child_process';
import {createElement} from 'react';
import {renderToStaticMarkup} from 'react-dom/server';
import Markdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {readableChatReply, remarkChatA2ui} from '../frontend/src/chat-a2ui-markdown.ts';
import {recoverChatText} from '../frontend/src/chat-a2ui-recovery.ts';
import {previewRows} from '../frontend/src/chat-a2ui-stream.ts';
import {streamChatRows, chatValidation, compileChatSurface, inspectChatSurface} from '../frontend/src/chat-a2ui-compile.ts';
import {chatTurnImages, mediaReference, resolveMediaURL, retainedChatImage, selectedPreviewImage} from '../frontend/src/chat-a2ui-media.ts';
import {chatCatalog} from '../frontend/src/chat-a2ui-catalog.ts';
import {projectChannelCard} from '../frontend/src/chat-a2ui-channel.ts';
import {computeAxisScale, formatChartPercent, formatChartValue, normalizeCartesianChart, normalizePieChart} from '../frontend/src/chat-a2ui-chart-data.ts';
import {DataContext, DataModel, isComponentNode, MessageProcessor, NodeResolver} from '@a2ui/web_core';
import {canRenderChatA2ui} from '../frontend/src/chat-a2ui-capabilities.ts';
import {applyChatState, fillChatTemplate} from '../frontend/src/chat-a2ui-actions.ts';
import {markdownChunks, messageChunks} from '../frontend/src/markdown-chunks.ts';
import {budget, calculator, charts, collection, comparison, draft, exam, practice, weather} from './a2ui-chat-examples.mjs';

function render(text, receiving = false, enabled = true, blockOffset = 0) {
 const blocks = [];
 const html = renderToStaticMarkup(createElement(Markdown, {
  skipHtml: true,
  remarkPlugins: enabled ? [remarkGfm, [remarkChatA2ui, {source: text, receiving, blockOffset}]] : [remarkGfm],
  components: {'chat-a2ui-block': ({node}) => {
   const {body, source, closed, receiving, permitted} = node.properties;
   blocks.push({body, source, closed, receiving, permitted});
   return createElement('div', null, `surface-${blocks.length}`);
  }},
 }, text));
 return {blocks, html};
}

const one = '<a2ui>\nroot = Text("one")\n</a2ui>';
const two = '<a2ui>\nroot = Text("two")\n\n</a2ui>';

test('retains Markdown, references and independent blocks in their original order', () => {
 const input = `**Before** [guide][ref]\n\n${one}\nMiddle\n\n${two}\n\nAfter\n\n[ref]: https://example.test/guide`;
 const {blocks, html} = render(input);
 assert.deepEqual(blocks.map(b => b.source), [one, two]);
 assert.deepEqual(blocks.map(b => b.body), ['root = Text("one")', 'root = Text("two")']);
 assert.ok(blocks.every(b => b.closed));
 assert.match(html, /<strong>Before<\/strong>.*href="https:\/\/example.test\/guide"[\s\S]+surface-1[\s\S]+Middle[\s\S]+surface-2[\s\S]+After/);
 assert.deepEqual(render(input).blocks, blocks);
 assert.equal(render(input, false, false).blocks.length, 0);
});

test('keeps literal fenced, inline, indented and quoted examples out of the renderer', () => {
 const input = ['```text', one, '```', '', '~~~~', one, '~~~~', '', '`<a2ui>`', '',
  '`literal', one, 'closing`', '', ...one.split('\n').map(line => '    ' + line), '',
  ...one.split('\n').map(line => '> ' + line), '', '\\<a2ui>', '', one].join('\n');
 const {blocks, html} = render(input);
 assert.equal(blocks.length, 1);
 assert.match(html, /<pre><code class="language-text">&lt;a2ui&gt;/);
 assert.match(html, /<code>&lt;a2ui&gt;<\/code>/);
 assert.match(html, /<code>literal &lt;a2ui&gt; root = Text/);
});

test('an incomplete block stays incomplete across chunks and finalization', () => {
 for (let length = 3; length <= one.length; length++) {
  const partial = one.slice(0, length);
  const live = render(`Before\n\n${partial}`, true).blocks;
  assert.equal(live.length, 1, partial);
  assert.deepEqual(live[0], {source: partial, closed: length === one.length, permitted: true, receiving: true, body: length === one.length ? 'root = Text("one")' : ''});
  assert.deepEqual(render(`Before\n\n${partial}`).blocks[0], {...live[0], receiving: false});
 }
});

test('CRLF and escaped close-tag text survive source extraction', () => {
 const block = '<a2ui>\r\nroot = Text("literal </a2ui>")\r\n</a2ui>';
 assert.deepEqual(render(block).blocks[0], {source: block, body: 'root = Text("literal </a2ui>")', closed: true, permitted: true, receiving: false});
});

test('the examples compile to one v1.0 surface each and are accepted by the pinned processor', () => {
 for (const body of [comparison, collection, draft, exam, budget, calculator, weather, practice, charts, 'root = Text("Saved heading", "title")']) {
  const message = compileChatSurface(body);
  assert.equal(message?.version, '1.0');
  const processor = new MessageProcessor([chatCatalog], undefined, {version: 'v1.0', validationConfig: chatValidation});
  try {
   processor.processMessages(message);
   assert.equal(processor.model.surfacesMap.size, 1);
  } finally { processor.dispose(); }
 }
});

test('caelis-visualization inline and file examples compile and retain useful text on static channels', async () => {
 const guide = ['a2ui-chat', 'charts', 'flows', 'interactions'].map(name =>
  readFileSync(new URL(`../internal/botskills/skills/caelis-visualization/references/${name}.md`, import.meta.url), 'utf8')
 ).join('\n').replaceAll('\r\n', '\n');
 const examples = [...guide.matchAll(/^```text\n([\s\S]*?)\n```$/gm)];
 const cards = new Map();
 for (const [, example] of examples) {
  const {blocks} = render(example);
  assert.equal(blocks.length, 1, example);
  const [{body, closed, permitted}] = blocks;
  assert.ok(closed && permitted, example);
  const prose = readableChatReply(example, false, '');
  assert.ok(prose && example.startsWith(prose + '\n\n<a2ui>'), 'keep a readable lead outside the card');
  const {message, diagnostic} = inspectChatSurface(body);
  assert.equal(diagnostic, undefined, JSON.stringify(diagnostic));
  assert.equal(message.version, '1.0');
  const kind = message.createSurface.components.find(c => ['List', 'Table', 'ChoicePicker', 'FlowChart', 'Timeline', 'LineChart', 'BarChart', 'PieChart'].includes(c.component))?.component;
  assert.ok(kind && !cards.has(kind), example);
  cards.set(kind, body);
 }
 const files = [...guide.matchAll(/^```a2ui\n([\s\S]*?)\n```$/gm)].map(match => match[1]);
 assert.equal(files.length, 2);
 const flow = files.find(body => body.includes('FlowChart('));
 const prototype = files.find(body => body.includes('compare('));
 assert.ok(compileChatSurface(flow));
 cards.set('FlowChart', flow);
 await withCard(prototype, async ({data, press, sent}) => {
  assert.equal(data.get('/selected'), 'train');
  await press('pick');
  assert.equal(data.get('/selected'), 'bike');
  assert.deepEqual(sent, []);
 });
 assert.deepEqual([...cards.keys()].sort(), ['BarChart', 'ChoicePicker', 'FlowChart', 'LineChart', 'List', 'PieChart', 'Table', 'Timeline']);
 for (const chinese of [false, true]) {
  assert.match(projectChannelCard(cards.get('List'), chinese), /Library.*10:00[\s\S]*Florist.*10:45[\s\S]*Bakery.*11:30/);
  assert.match(projectChannelCard(cards.get('Table'), chinese), /Train.*25 min.*\$8[\s\S]*Bus.*45 min.*\$3/);
  assert.match(projectChannelCard(cards.get('ChoicePicker'), chinese), /Walking[\s\S]*Cycling[\s\S]*Suggest a route/);
  assert.match(projectChannelCard(cards.get('FlowChart'), chinese), /Dry → 2\. Cycle[\s\S]*Rain → 3\. Take the train/);
  assert.match(projectChannelCard(cards.get('Timeline'), chinese), /May 1.*Confirm riders[\s\S]*May 8.*8 pm/);
  assert.match(projectChannelCard(cards.get('LineChart'), chinese), /Wed.*8/);
  assert.match(projectChannelCard(cards.get('BarChart'), chinese), /Sun.*5 km.*8 km/);
  assert.match(projectChannelCard(cards.get('PieChart'), chinese), /Lake.*75%/);
 }
 await withCard(cards.get('ChoicePicker'), async ({data, press, find, sent}) => {
  assert.equal(find('send').toJSON().enabled, false);
  data.set('/mode', ['walking']);
  assert.equal(find('send').toJSON().enabled, true);
  await press('clear');
  assert.deepEqual(data.get('/mode'), []);
  assert.equal(find('send').toJSON().enabled, false);
  data.set('/mode', ['cycling']);
  assert.deepEqual(sent, []);
  await press('send');
  assert.deepEqual(sent, ['Suggest a cycling route to the park.']);
 });
});

test('composed layouts compile, project initial data, and open in the packaged authoring preview', () => {
 const fixtures = [
  ['telegram-connection', /连接 Telegram/, 40],
  ['two-column-settings', /通知偏好/, 31],
  ['list-detail', /欢迎手册/, 22],
 ];
 const output = mkdtempSync(join(tmpdir(), 'bot-a2ui-layout-'));
 const checker = fileURLToPath(new URL('../frontend/dist/a2ui-authoring/a2ui-check.mjs', import.meta.url));
 try {
  for (const [name, text, count] of fixtures) {
   const file = fileURLToPath(new URL('./fixtures/a2ui/'+name+'.a2ui', import.meta.url));
   const bytes = readFileSync(file);
   const body = bytes.toString('utf8');
   const {message, diagnostic} = inspectChatSurface(body);
   assert.equal(diagnostic, undefined, name);
   assert.equal(message.version, '1.0');
   assert.equal(message.createSurface.components.length, count);
   assert.match(projectChannelCard(body, true), text);
   const preview = join(output, name+'.html');
   const result = spawnSync(process.execPath, [checker, file, '--preview', preview], {encoding:'utf8'});
   assert.equal(result.status, 0, result.stdout || result.stderr);
   assert.ok(readFileSync(preview, 'utf8').includes('id="a2ui-source">'+bytes.toString('base64')));
  }
 } finally { rmSync(output, {recursive:true, force:true}); }
});

test('compiled media preserve standard values and dynamic bindings, including larger inline data', () => {
 const sources = [
  'asset:caelis-avatar', 'https://example.test/image.png', 'http://example.test/image.png',
  './images/photo.png', 'data:image/png;base64,' + 'A'.repeat(20000),
 ];
 for (const url of sources) {
  const literal = JSON.stringify(url);
  const image = 'root = Image(' + literal + ',description="Author picture",fit="scaleDown",variant="largeFeature")';
  assert.equal(compileChatSurface(image)?.createSurface.components[0].url, url);
  assert.equal(projectChannelCard(image, false), 'Author picture');
  assert.deepEqual(compileChatSurface('$/url = ' + literal + '\nroot = Image($/url)')?.createSurface.components[0].url, {'@path':'/url'});
 }
 assert.ok(compileChatSurface('root = Icon("visibilityOff")'));
 assert.ok(compileChatSurface('root = Icon({svgPath:"M 0 0"})'));
 assert.ok(compileChatSurface('$/name = "home"\nroot = Icon($/name)'));
 assert.ok(compileChatSurface('$/path = "M 0 0"\nroot = Icon({svgPath:$/path})'));
 assert.ok(compileChatSurface('root = Grid([Cell(Text("One"),span=8)],columns=8,maxWidth=900,accent="success",gap="roomy")'));
 for (const source of [
  'root = Row([Text("One")],narrow="720px")',
  'root = Column([Text("One")],gap="2vh")',
  'root = Card(Text("One"),width="100vw")',
 ]) assert.ok(inspectChatSurface(source).diagnostic, source);
});

test('image URL policy treats file authorization and public URL resolution independently', () => {
 const base = 'http://wails.localhost/chat/';
 const resolve = value => {
  const source = mediaReference(value);
  return source && resolveMediaURL(source, base, true);
 };
 assert.equal(resolve(' \u0001https://images.example.test/a.png '), 'https://images.example.test/a.png');
 assert.equal(resolve('/icons/sample.png'), 'http://wails.localhost/icons/sample.png');
 assert.equal(resolve('../sample.png'), 'http://wails.localhost/sample.png');
 assert.equal(resolve('data:image/svg+xml,%3Csvg%3E'), 'data:image/svg+xml,%3Csvg%3E');
 for (const invalid of [
  'file:///tmp/image.png', 'asset:unknown', 'blob:https://x.test/123', 'javascript:alert(1)',
  'ja\tvascript:alert(1)', 'ht\ttps://example.test', 'https:example.test', 'https:///example.test',
  '/\t/example.test/a.png', '/\\example.test/a.png', '//example.test/a.png', 'data:text/html,example',
  '/api/v1/artifacts/a', '/%61pi/v1/artifacts/a', '/assets/..%2fapi/v1/artifacts/a',
  '/%2fapi/v1/artifacts/a', '/content/a', 'http://wails.localhost/a/../wails/runtime',
 ]) assert.equal(resolve(invalid), undefined, invalid);
 assert.equal(resolveMediaURL('./sample.png', 'file:///tmp/preview.html', false), undefined);
 const attachment = {id:'local-chat-file:retained', name:'image proof.png'};
 const generated = {id:'generated', name:'result.png'};
 const links = [{destination:'files/image%20proof.png', image:attachment}];
 assert.equal(retainedChatImage('./files/image proof.png', links), attachment);
 assert.equal(retainedChatImage(attachment.id, links), attachment);
 assert.equal(retainedChatImage('file:///tmp/image%20proof.png', links), undefined);
 assert.equal(retainedChatImage('/tmp/result.png', links, [generated]), undefined);
 assert.equal(retainedChatImage('result.png', links, [generated, {...generated,id:'another'}]), undefined);
 const turnImages = chatTurnImages([
  {kind:'tool', turnKey:'owner', status:'completed', media:{images:[generated]}},
  {kind:'user', turnKey:'owner', status:'completed', media:{images:[attachment]}},
  {kind:'tool', turnKey:'other', status:'pending', media:{images:[generated]}},
 ]);
 assert.deepEqual(turnImages.get('owner'), [generated,attachment]);
 assert.equal(retainedChatImage('./result.png', links, turnImages.get('owner')), generated);
 assert.equal(retainedChatImage('result.png', links, turnImages.get('other')), undefined);
 assert.equal(retainedChatImage(generated.id, links, turnImages.get('other')), undefined);
 const file = {name:'image proof.png'};
 assert.equal(selectedPreviewImage('./image%20proof.png?cache=1', [file]), file);
 assert.equal(selectedPreviewImage('../examples/image%20proof.png', [file]), file);
 assert.equal(selectedPreviewImage('https://example.test/image%20proof.png', [file]), undefined);
});

test('standard formatters resolve data and link actions preserve the standard wire shape', () => {
 const source = [
  '$/count = 2',
  'root = Column([Text(formatString("Count: ${/count}")),Text(formatCurrency(1234.5,"USD")),',
  ' Text(formatDate("2026-06-10","EEEE, MMMM d, yyyy")),Text(pluralize(value=$/count,one="one item",other="many items")),',
  ' Button(Icon("home"),label="Open guide",action=openUrl("https://example.test/guide"))])',
 ].join('\n');
 const message = compileChatSurface(source);
 assert.ok(message);
 assert.equal(projectChannelCard(source, false), 'Count: 2\n\n$1,234.50\n\nWednesday, June 10, 2026\n\nmany items\n\n**Button label** · Open guide');
 assert.deepEqual(message.createSurface.components.find(c => c.component === 'Button').action,
  {functionCall:{'@call':'openUrl',args:{url:'https://example.test/guide'}}});
 assert.ok(compileChatSurface('$/url = "/guide"\nroot = Button(Text("Open guide"),action=openUrl($/url))'));
 const check = '$/value = "AB"\nroot = TextField("Code",$/value,?regex("^[A-Z]+$","Use uppercase"))';
 assert.ok(compileChatSurface(check), inspectChatSurface(check).diagnostic?.reason);
});

test('button labels reject controls and layouts before rendering', () => {
 const action = 'action=Event("set",{"/value":"next"})';
 for (const label of ['TextField("Field",$/value)', `Button(Text("Inner"),${action})`, 'Card(Text("Wrapped"))']) {
  const body = `$/value = "initial"\nroot = Button(${label},${action})`;
  const {diagnostic} = inspectChatSurface(body);
  assert.match(diagnostic?.reason ?? '', /Allowed children: \["Text","Icon"\]/);
 }
});

test('only the form root can submit and an obscured value cannot become an answer', () => {
 assert.ok(compileChatSurface(exam));
 assert.equal(compileChatSurface(exam.replace('root = Form', 'root = Card(form)\nform = Form')), undefined);
 assert.equal(compileChatSurface(exam.replace('placeholder="例如 Windows"', 'variant="obscured"')), undefined);
 assert.equal(compileChatSurface('root = Form(child=label,title="Title")\nlabel = Text("Read this")'), undefined);
});

test('blocks unsupported actions and updates, oversized collections and unsafe paths', () => {
 const opening = 'root = Text("safe")';
 for (const body of [
  'root = Button(Text("submit"),Event("submit"))',
  'root = Button(Text("link"),action=Event("openUrl",{url:"https://example.test"}))',
  'root = Button(Text("send"),action=Event("submit",{hidden:$/secret},userMessage="Send this"))',
  'root = Button(Text("send"),action=Event("submit",{},userMessage="Send {undeclared}"))',
  'root = Button(Text("change"),action=Event("set",{"/__proto__/marker":true}))',
  weather.replace('placeholder="例如上海浦东"', 'variant="obscured"'),
  'root = Text(openUrl("https://example.test"))',
  `${opening}\nsurface chat\nroot = Text("replace")`,
  `$/__proto__/a2uiMarker = 1\n${opening}`,
  `$/items = {"\\u005f_proto__": {a2uiMarker: 1}}\n${opening}`,
  `$/items/10000 = "far"\n${opening}`,
  `$/items = [${Array(13).fill('1').join(',')}]\n${opening}`,
 ]) {
  let compiled;
  try { compiled = compileChatSurface(body); }
  catch { compiled = undefined; }
  assert.equal(compiled, undefined, body);
  assert.equal(Object.prototype.a2uiMarker, undefined);
 }
});

test('an invalid or truncated region leaves later Markdown and valid surfaces intact', () => {
 const input = one + ' \t\r\n\r\n## Keep this\r\n\r\n- List';
 assert.equal(render(input).blocks[0].body, 'root = Text("one")');
 assert.match(render(input, true).html, /<h2>Keep this<\/h2>[\s\S]*<li>List<\/li>/);
 const truncated = '<a2ui>\nroot = Text("truncated")\n\n## Keep this\n\n- List\n\n';
 for (const receiving of [false, true]) {
  const {blocks, html} = render(truncated + two, receiving);
  assert.deepEqual(blocks.map(block => block.closed), [false, true]);
  assert.match(html, /surface-1[\s\S]*<h2>Keep this<\/h2>[\s\S]*<li>List<\/li>[\s\S]*surface-2/);
 }
 assert.equal(render('<a2ui>\nroot = Text("truncated")\n' + two).blocks.length, 2);
 assert.equal(render('<a2ui>\nmalformed\n\n## Inside closed block\n</a2ui>').blocks[0].closed, true);
});

test('only final unclosed blocks release a plain trailing paragraph without syntax', () => {
 for (const eol of ['\n','\r\n']) {
  const prefix = ['Before','','<a2ui>', 'root = Card(broken)', '', ''].join(eol);
  const source = prefix + '保留后文。';
  assert.doesNotMatch(render(source,true).html, /保留后文/);
  assert.match(render(source).html, /Before[\s\S]*surface-1[\s\S]*保留后文。/);
  assert.doesNotMatch(render(prefix+'secret = Text("private")').html, /secret|private/);
  assert.doesNotMatch(render(source + eol + '</a2ui>').html, /保留后文/);
 }
});

test('desktop blocks preserve stable Markdown chunks', () => {
 const prefix = Array.from({length: 800}, (_, i) => `Plain paragraph with index ${i}.\n\n`).join('');
 const original = markdownChunks(prefix, true);
 const live = markdownChunks(prefix + '<a2', true);
 const finished = markdownChunks(prefix + one + '\n\nAfter', true);
 assert.ok(original.length > 5);
 assert.deepEqual(live.slice(0, original.length - 1), original.slice(0, -1));
 assert.deepEqual(finished.slice(0, original.length - 1), original.slice(0, -1));
});

test('the original decision card is admitted seventh in a nine-card reply, even across streaming chunks', () => {
 const decision = fileSource('session-decision').trim();
 assert.ok(compileChatSurface(decision));
 const table = 'root = Table(headers=["Example"],rows=[["A"]])';
 const bodies = [table, table, table,
  'root = LineChart(categories=["A"],series=[{name:"Rate",values:[1]}])',
  'root = PieChart(slices=[{label:"A",value:1}])',
  'root = BarChart(categories=["A"],series=[{name:"Rate",values:[1]}])',
  decision, table, 'root = Text("Roadmap")'];
 const input = bodies.map(body => `<a2ui>\n${body}\n</a2ui>`).join('\n\n' + 'Paragraph. '.repeat(310) + '\n\n');
 const chunks = messageChunks(input, true);
 assert.ok(chunks.length > 1);
 const renderParts = (parts, receiving) => parts.flatMap(({source, blockOffset}) => render(source, receiving, true, blockOffset).blocks);
 for (const parts of [[{source: input, blockOffset: 0}], chunks]) {
  for (const receiving of [true, false]) {
   const blocks = renderParts(parts, receiving);
   assert.deepEqual(blocks.map(block => block.body), bodies);
   assert.deepEqual(blocks.map(block => block.permitted), Array(9).fill(true));
   assert.ok(blocks.every(block => block.closed && compileChatSurface(block.body)));
  }
 }
 const extended = messageChunks([input, ...Array(91).fill(one)].join('\n\n'), true);
 for (const receiving of [true, false]) {
  assert.deepEqual(renderParts(extended, receiving).map(b => b.permitted), Array(100).fill(true));
 }
 assert.equal(render(one).blocks[0].permitted, true);
});

test('bubble projection keeps literal examples and never reveals a desktop-only block', () => {
 const example = '```text\n' + two + '\n```';
 const indented = two.split('\n').map(line => '    ' + line).join('\n');
 for (let length = 3; length <= one.length; length++) {
  const fragment = one.slice(0, length);
  assert.equal(readableChatReply('Readable\n\n' + fragment, true, 'Open chat'), 'Readable');
  assert.equal(readableChatReply(fragment, true, 'Open chat'), '');
 }
 assert.equal(readableChatReply(one, false, 'Open chat'), 'Open chat');
 assert.equal(readableChatReply(example, false, 'Open chat'), example);
 assert.equal(readableChatReply(indented + '\n\n' + one, false, 'Open chat'), indented);
 const source = 'Readable\n\n' + one + '\n\n' + example;
 assert.equal(readableChatReply(source, false, 'Open chat'), 'Readable\n\n\n\n' + example);
 assert.match(source, /Text\("one"\)/);
});

test('indices 10 and 11 work for a 12-item array and 12 is out of range', () => {
 const items = JSON.stringify(Array.from({length: 12}, (_, i) => String(i)));
 for (const index of [10, 11]) {
  const source = `$/items = ${items}\n$/items/${index} = "edited"\nroot = Text($/items/${index})`;
  const message = compileChatSurface(source);
  assert.equal(message?.createSurface.dataModel.items[index], 'edited');
 }
 assert.equal(compileChatSurface(`$/items = ${items}\nroot = Text($/items/12)`), undefined);
 assert.equal(compileChatSurface('$/items/12 = "too far"\nroot = Text("ok")'), undefined);
 for (const literal of ['Event', 'constructor', '/12', '2026/12/10', '$/items/12']) {
  assert.equal(compileChatSurface(`root = Text("${literal}")`)?.createSurface.components[0].text, literal);
 }
});

test('budgets count repeated references and templates before resolution', () => {
 const normal = '$/items = ["1", "2"]\nroot = List(_template($/items, item))\nitem = Text($)';
 const branching = '$/items = ["1", "2"]\nroot = List(_template($/items, row))\nrow = List(_template($/items, cell))\ncell = List(_template($/items, item))\nitem = Text($)';
 assert.ok(compileChatSurface(normal));
 assert.equal(compileChatSurface(branching), undefined);
 assert.equal(compileChatSurface('root = Column([missing])'), undefined);
 assert.equal(compileChatSurface('root = Column([root])'), undefined);
 const refs = ids => JSON.stringify(ids).replaceAll('"', '');
 const duplicateGraph = `root = Column(${refs(Array(12).fill('a'))})\na = Row(${refs(Array(12).fill('b'))})\nb = Card(label)\nlabel = Text("Repeated")`;
 assert.equal(compileChatSurface(duplicateGraph), undefined);
});

test('pinned resolver emits a fatal error for a broken expression, not an invalid field value', () => {
 // web_core 0.18 accepts string values, but decimals must still be numeric.
 const broken = '$/digits = "words"\nroot = Text(formatNumber(42,$/digits))';
 const invalidValue = '$/price = "text"\nroot = Text(formatNumber($/price,2))';
 for (const [source, expected] of [[broken, ['EXPRESSION_ERROR']], [invalidValue, []], [draft, []]]) {
  const processor = new MessageProcessor([chatCatalog], undefined, {version: 'v1.0', validationConfig: chatValidation});
  try {
   processor.processMessages(compileChatSurface(source));
   const surface = processor.model.surfacesMap.get('chat');
   const errors = [];
   surface.onError.subscribe(error => errors.push(error.code));
   const resolver = new NodeResolver(surface);
   if (source === invalidValue) assert.equal(resolver.rootNode.value.props.value.text.value, '');
   resolver.dispose();
   assert.deepEqual([...new Set(errors)], expected);
  } finally { processor.dispose(); }
 }
});

test('the desktop feature gate checks the primitives required by the pinned WebView SDK', () => {
 class StyleSheet {replaceSync(){}}
 class Document {}
 class ShadowRoot {}
 Document.prototype.adoptedStyleSheets = [];
 ShadowRoot.prototype.adoptedStyleSheets = [];
 const capable = {Object, CSSStyleSheet: StyleSheet, Document, ShadowRoot};
 assert.equal(canRenderChatA2ui(capable), true);
 assert.equal(canRenderChatA2ui({...capable, Object: {}}), false);
 assert.equal(canRenderChatA2ui({...capable, CSSStyleSheet: class {}}), false);
 assert.equal(canRenderChatA2ui({...capable, ShadowRoot: class {}}), false);
});

const calculatorFile = name => new URL(`./fixtures/a2ui/${name}.a2ui`, import.meta.url);

test('study cards project prompts without local grading or answer keys', () => {
 const source = readFileSync(calculatorFile('study'), 'utf8');
 const projected = projectChannelCard(source, true);
 assert.match(projected, /均匀硬币[\s\S]*发送简答给 Bot 批改/);
 assert.doesNotMatch(projected, /每次独立，反面|偶数点面是 2/);
 assert.match(projectChannelCard(readFileSync(calculatorFile('memory'), 'utf8'), false), /唯一的偶质数/);
 for (const fields of [
  'answer:[]', 'options:["a","b"],answer:["c"]', 'options:["a","a"],answer:["a"]',
  'options:["a","b"],answer:["a","b"]', 'answer:["a"],multiple:true',
  'answer:["a"],style:"red"', 'answer:["a","a"]', 'answer:[" "]',
 ]) assert.ok(!compileChatSurface('root = Quiz([{prompt:"Q",'+fields+'}])'),fields);
});

test('prototype fixtures project details and preserve static code as data', () => {
 for (const [file, pattern] of [['workbench', /metrics\.json[\s\S]*month,count/], ['settings', /锁屏预览[\s\S]*每日摘要/]]) {
  const source = readFileSync(calculatorFile(file), 'utf8');
  assert.ok(compileChatSurface(source));
  assert.match(projectChannelCard(source, true), pattern);
 }
 assert.ok(!compileChatSurface('root = Disclosure("Label",Text("x"),style="position:fixed")'));
 assert.ok(!compileChatSurface('root = CodeBlock("x",script="run")'));
});

const fileSource = name => readFileSync(calculatorFile(name), 'utf8');

test('authoring and inline chat diagnose the original digit write and retain strict SDK validation', () => {
 const original = fileSource('calculator-original');
 const revised = fileSource('calculator-revised');
 const {diagnostic} = inspectChatSurface(original);
 assert.deepEqual(
  [diagnostic.code, diagnostic.component, diagnostic.componentType, diagnostic.property, diagnostic.line, diagnostic.limit],
  ['expression-depth', 'digit', 'Button', 'action.event.context./c/n', 25, 5],
 );
 const badKey = revised.replace('digit = Button(Text(display($,"0")),weight=', 'digit = Button(Text(display($,"0")),badKey =');
 assert.deepEqual(
  (({component, componentType, property, line}) => [component, componentType, property, line])(inspectChatSurface(badKey).diagnostic),
  ['digit', 'Button', 'badKey', 25],
 );
 assert.ok(compileChatSurface(revised));
 const overBudget = inspectChatSurface('root = Grid([Text("a")],columns=161)').diagnostic;
 assert.deepEqual([overBudget.code, overBudget.component, overBudget.property], ['strict', 'root', 'columns']);
 const span = inspectChatSurface('root = Grid([wide],columns=2)\nwide = Cell(Text("a"),span=3)').diagnostic;
 assert.deepEqual([span.code, span.component, span.property, span.limit], ['grid-span', 'wide', 'span', 2]);

 const inline = render('<a2ui>\n' + original + '</a2ui>').blocks[0];
 assert.deepEqual(inspectChatSurface(inline.body).diagnostic, diagnostic);
 const data = '{a:'.repeat(24) + '1' + '}'.repeat(24);
 assert.ok(compileChatSurface(`$/nested = ${data}\nroot = Text("deep data")`));
 const nested = 'Card('.repeat(20) + 'Text("deep layout")' + ')'.repeat(20);
 assert.equal(compileChatSurface('root = ' + nested)?.createSurface.components.length, 21);
 assert.equal(inspectChatSurface('root = Column([other])\nother = Row([root])').diagnostic?.code, 'graph-cycle');
});

test('the chat expression budget counts nested calls per branch', () => {
 const sum = depth => 'sum(['.repeat(depth) + '1' + ',1])'.repeat(depth);
 const text = depth => `root = Text(display(${sum(depth - 1)},"0"))`;
 assert.ok(compileChatSurface(text(5)));
 const {diagnostic} = inspectChatSurface(text(6));
 assert.deepEqual([diagnostic.code, diagnostic.component, diagnostic.property, diagnostic.limit],
  ['expression-depth', 'root', 'text', 5]);
 assert.ok(compileChatSurface(`root = Text(display(sum([${sum(3)},${sum(3)}]),"0"))`));
});

test('strict compare diagnostics follow the catalog operator, not the number of arguments', () => {
 const show = args => `$/selected = "tickets"\nroot = Show(compare(${args}),Text("详情"))`;
 for (const args of ['$/selected,"tickets"', 'left=1,right=1', '"unknown",1,2']) {
  const {diagnostic} = inspectChatSurface(show(args));
  assert.deepEqual([diagnostic.code, diagnostic.line, diagnostic.component, diagnostic.property],
   ['strict', 2, 'root', 'when/args/op']);
  assert.match(diagnostic.reason, /compare\("eq",\$\/selected,"tickets"\)/);
  assert.equal(recoverChatText(show(args)), '');
 }
 for (const args of ['"eq",$/selected,"tickets"', 'left=1,right=1,op="eq"', '"eq"', '"ne",1', '"eq",null,null']) {
  assert.ok(compileChatSurface(show(args)), args);
 }
 const body = '$/selected = "tickets"\nroot = Column([Text("今日待办"),ticket])\n' +
  'ticket = Button(Text("订车票"),selected=compare($/selected,"tickets"),action=Event("set",{"/selected":"tickets"}))';
 const {diagnostic} = inspectChatSurface(body);
 assert.deepEqual([diagnostic.line, diagnostic.component, diagnostic.property], [3, 'ticket', 'selected/args/op']);
 assert.equal(recoverChatText(body), '今日待办');
});

test('checker preserves valid label reuse and pins the original bytes even with placement notes', () => {
 const dir = mkdtempSync(join(tmpdir(), 'bot-a2ui-check-'));
 const file = join(dir, 'sample.a2ui');
 const bundle = fileURLToPath(new URL('../frontend/dist/a2ui-authoring/a2ui-check.mjs', import.meta.url));
 function check(body) {
  writeFileSync(file, body);
  const result = spawnSync(process.execPath, [bundle, file], {encoding:'utf8'});
  assert.equal(result.status, 0, result.stdout || result.stderr);
  const output = JSON.parse(result.stdout);
  assert.equal(output.ok, true);
  assert.equal(output.fragment, '#sha256='+createHash('sha256').update(body).digest('hex'));
  assert.equal(readFileSync(file, 'utf8'), body);
  return output;
 }
 try {
  const card = children => `$/done = false
root = Column([${children}])
toggle = Button(label,action=Event("set",{"/done":not($/done)}))
label = Text(choose($/done,"恢复为待办","标记为已完成"))`;
  const {notes} = check(card('toggle,label'));
  assert.deepEqual(notes.map(n => [n.component, n.property]), [['root', 'children.1']]);
  assert.match(notes[0].reason, /Text 'label'.*Button 'toggle'/);
  assert.equal(check(card('toggle')).notes, undefined);
  assert.equal(check(card('toggle,Text("标记为已完成")')).notes, undefined);
 } finally { rmSync(dir, {recursive:true, force:true}); }
});

test('packaged checker accepts and diagnoses the same files', () => {
 const offline = readFileSync(new URL('../frontend/dist/a2ui-authoring/a2ui-preview.html', import.meta.url), 'utf8');
 assert.doesNotMatch(offline, /process\.env\.NODE_ENV/, 'React browser bundle needs a build-time mode');

 const bundle = new URL('../frontend/dist/a2ui-authoring/a2ui-check.mjs', import.meta.url);
 for (const [file, status] of [['calculator-original', 1], ['calculator-revised', 0], ['session-decision', 0], ['flow-timeline', 0]]) {
  const result = spawnSync(process.execPath, [fileURLToPath(bundle), fileURLToPath(calculatorFile(file))], {encoding: 'utf8'});
  assert.ifError(result.error);
  assert.ok(result.stdout.trim(), `Checker returned no JSON for ${file} (exit ${result.status}): ${result.stderr}`);
  assert.equal(result.status, status, result.stderr);
  const output = JSON.parse(result.stdout);
  assert.equal(output.ok, status === 0);
  assert.deepEqual(output.diagnostic, JSON.parse(JSON.stringify(inspectChatSurface(fileSource(file)))).diagnostic);
  if (!status) assert.match(output.fragment, /^#sha256=[0-9a-f]{64}$/);
 }
});

function findNode(node, componentId, path) {
 if (node.componentId === componentId && (!path || path === node.dataPath)) return node;
 for (const value of Object.values(node.props.value)) {
  const children = Array.isArray(value) ? value.flatMap(entry => entry?.child ?? entry) : [value];
  for (const child of children.filter(isComponentNode)) {
   const match = findNode(child, componentId, path);
   if (match) return match;
  }
 }
}

async function withCard(body, verify) {
 const processor = new MessageProcessor([chatCatalog], undefined, {version: 'v1.0', validationConfig: chatValidation});
 try {
  processor.processMessages(compileChatSurface(body));
  const surface = processor.model.surfacesMap.get('chat');
  const sent = [], errors = [];
  surface.onError.subscribe(error => errors.push(error.code));
  surface.onAction.subscribe(action => {
   if (action.name === 'set') assert.equal(applyChatState(surface.dataModel, action.context), true);
   if (action.name === 'submit') sent.push(fillChatTemplate(action.userMessage, action.context));
  });
  const resolver = new NodeResolver(surface);
  try {
   const find = (id, path) => findNode(resolver.rootNode.value, id, path);
   const press = (id, path) => find(id, path).props.value.action();
   await verify({press, find, data: surface.dataModel, sent});
   assert.deepEqual(errors, []);
  } finally { resolver.dispose(); }
 } finally { processor.dispose(); }
}

test('repeated buttons resolve a referenced Text label in their own item context', async () => {
 const body = [
  '$/items = [{name:"First"},{name:"Second"}]',
  '$/value = ""',
  'root = List(_template($/items,entry))',
  'entry = Button(label,action=Event("set",{"/value":$name}))',
  'label = Text($name)',
 ].join('\n');
 await withCard(body, async ({find, press, data}) => {
  assert.equal(find('label', '/items/0').toJSON().text, 'First');
  assert.equal(find('label', '/items/1').toJSON().text, 'Second');
  await press('entry', '/items/1');
  assert.equal(data.get('/value'), 'Second');
 });
});

test('local calculator actions are scoped, compose, recover from division by zero and emit no submit events', async () => {
 await withCard(calculator, async ({press, find, data, sent}) => {
  const digit = digit => press('digit', '/digits/' + ((digit + 9) % 10));
  await digit(1);
  await digit(2);
  await press('operation', '/operators/0');
  await digit(3);
  await press('equals');
  assert.equal(data.get('/calc/entry'), 15);
  await press('operation', '/operators/2');
  await digit(2);
  await press('equals');
  assert.equal(data.get('/calc/entry'), 30);
  await press('operation', '/operators/3');
  await digit(0);
  await press('equals');
  assert.equal(find('screen').toJSON().text, '无法计算，请输入新数字');
  await press('clear');
  assert.equal(data.get('/calc/entry'), 0);
  assert.deepEqual(sent, []);
 });
});

test('the revised conversation calculator preserves digits, visible operands and chained operations', async () => {
 for (const version of ['calculator-revised', 'calculator']) {
  await withCard(fileSource(version), async ({press, data, sent}) => {
   await press('digit', '/high/1');
   await press('operation', '/ops/1');
   assert.equal(data.get('/c/mark'), '×');
   assert.equal(data.get('/c/left'), 8);
   await press('digit', '/high/2');
   await press('equals');
   assert.equal(data.get('/c/n'), 72);
   assert.equal(data.get('/c/right'), 9);
   await press('operation', '/ops/0');
   await press('digit', '/low/1');
   await press('operation', '/ops/3');
   await press('digit', '/low/2');
   await press('equals');
   assert.equal(data.get('/c/n'), 39);
   await press('clear');
   await press('dot');
   await press('digit', '/mid/1');
   assert.equal(data.get('/c/n'), 0.5);
   assert.deepEqual(sent, []);
  });
 }
});

test('budget reacts to text input and reports validation and arithmetic errors locally', async () => {
 await withCard(budget, async ({find, data, press, sent}) => {
  const total = () => find('total_children_1').toJSON().text;
  const share = () => find('share_children_1').toJSON().text;
  assert.equal(share(), '70.00');
  data.set('/budget/people', '0');
  assert.equal(share(), '请输入有效人数及费用');
  assert.equal(find('people').toJSON().isValid, false);
  assert.equal(find('send').toJSON().enabled, false);
  data.set('/budget/people', '4');
  data.set('/budget/food', '90');
  assert.equal(total(), '240.00');
  assert.equal(share(), '60.00');
  assert.equal(find('people').toJSON().isValid, true);
  assert.equal(find('send').toJSON().enabled, true);
  assert.deepEqual(sent, []);
  await press('send');
  assert.deepEqual(sent, ['请优化 4 人的预算，场地 120 元，餐费 90 元，交通 30 元。']);
 });
});

test('submit interpolates current values into ordinary message text', async () => {
 await withCard(weather, async ({data, press, sent}) => {
  data.set('/weather/city', ' 上海浦东 ');
  data.set('/weather/period', '未来七天');
  await press('send');
  data.set('/weather/period', '今天');
  await press('send');
  assert.deepEqual(sent, ['查一下上海浦东未来七天的天气', '查一下上海浦东今天的天气']);
  assert.equal(fillChatTemplate('Literal {field}', {field: '{another}'}), 'Literal {another}');
 });
 await withCard(practice, async ({data, press, find, sent}) => {
  data.set('/quiz/first', ['12']);
  data.set('/quiz/second', ['5', '3']);
  data.set('/quiz/note', 'private local note');
  await press('grade');
  assert.deepEqual(find('scores').toJSON().rows, [[2,['12'],['5','3']]]);
  assert.deepEqual(sent, []);
  await press('send');
  data.set('/quiz/first', ['10']);
  assert.deepEqual(find('scores').toJSON().rows, [[2,['12'],['5','3']]]);
  assert.deepEqual(sent, ['请批改这份练习。第一题选了 12，第二题选了 5、3。']);
 });
});

test('local mutations are atomic and reject undeclared or forbidden paths', () => {
 const data = new DataModel({cost: 1, items: ['x']});
 const read = () => data.get('/');
 assert.equal(applyChatState(data, {'/cost': 2, '/items/1': 'new'}), false);
 assert.equal(applyChatState(data, {'/cost': 2, '/__proto__/value': 'unsafe'}), false);
 assert.deepEqual(read(), {cost: 1, items: ['x']});
 const observed = [];
 data.subscribe('/cost', () => observed.push(data.get('/items/0')));
 assert.equal(applyChatState(data, {'/cost': 2, '/items/0': 'y'}), true);
 assert.deepEqual(observed, ['y']);
});

test('chart components validate data strictly at compile time and diagnose malformed inputs', () => {
 const resourceSource = fileSource('resource-utilization');
 assert.ok(compileChatSurface(resourceSource));
 assert.ok(compileChatSurface(charts));

 const badCases = [
  ['mismatched series length', 'root = BarChart(categories=["A","B"],series=[{name:"S1",values:[10]}])', 'series.0.values'],
  ['empty categories', 'root = LineChart(categories=[],series=[{name:"S1",values:[]}])', 'categories'],
  ['too many series', `root = BarChart(categories=["A"],series=[${Array.from({length: 7}, (_, i) => `{name:"S${i}",values:[${i}]}`).join(',')}])`, 'series'],
  ['inverted y bounds', 'root = BarChart(categories=["A"],series=[{name:"S1",values:[10]}],yMin=100,yMax=50)', 'yMax'],
  ['non-numeric series value', 'root = LineChart(categories=["A","B"],series=[{name:"S1",values:[1,"two"]}])', 'series.0.values.1'],
  ['invalid tone', 'root = BarChart(categories=["A"],series=[{name:"S1",values:[1],tone:"neon"}])', 'series.0.tone'],
  ['negative pie slice', 'root = PieChart(slices=[{label:"A",value:-1},{label:"B",value:5}])', 'slices.0.value'],
  ['zero total pie', 'root = PieChart(slices=[{label:"A",value:0},{label:"B",value:0}])', 'slices'],
  ['empty pie slices', 'root = PieChart(slices=[])', 'slices'],
 ];
 for (const [label, body, property] of badCases) {
  const {diagnostic} = inspectChatSurface(body);
  assert.equal(diagnostic?.code, 'chart-data', label);
  assert.equal(diagnostic?.property, property, label);
 }
});

test('forward branches, joins and dated events survive inline and static rendering', async () => {
 const source = fileSource('flow-timeline');
 const [{body}] = render(`<a2ui>\n${source}</a2ui>`).blocks;
 assert.ok(compileChatSurface('root = FlowChart(["Start","Finish"])'));
 await withCard(body, async ({find}) => {
  assert.equal(find('flow').toJSON().edges[1].to, 3);
  assert.equal(find('dates').toJSON().events[2].date, '2026-05-09');
  assert.equal(find('trend').toJSON().values.length, 30);
 });
 for (const chinese of [true, false]) {
  const text = projectChannelCard(body, chinese);
  assert.match(text, /天气晴好 → 2\. 沿湖骑行[\s\S]*下雨 → 3\. 改乘地铁[\s\S]*→ 4\. 在市集北门集合/);
  assert.match(text, /2026-05-01.*确认人数[\s\S]*2026-05-09.*市集见面.*上午 10 点/);
  assert.match(text, /\| 30 \| 14 km \|/);
  assert.doesNotMatch(text, /FlowChart|Timeline|<a2ui>/);
 }
 const escaped = projectChannelCard('root = Timeline(events=[{date:"May",title:"[link](x)",detail:"/Users/private/file"}])', false);
 assert.ok(escaped.includes('\\[link\\](x)') && !escaped.includes('private'));
});

test('chat identifies the reverse edge without changing the submitted retry path', () => {
 for (const to of [1, 2]) {
  const body = `root = FlowChart(nodes=["提交","查票","补票"],edges=[{from:1,to:2},{from:2,to:3},{from:3,to:${to}}])`;
  const {diagnostic} = inspectChatSurface(body);
  assert.equal(diagnostic.property, 'edges.2');
  assert.ok(diagnostic.reason.includes(`edge 3 (3 to ${to})`));
  assert.match(diagnostic.reason, /from < to.*Correct and resubmit/);
  assert.equal(recoverChatText(body), '');
 }
 assert.ok(compileChatSurface('root = FlowChart(nodes=["提交","补齐后重交"],edges=[{from:1,to:2}])'));
 const range = inspectChatSurface('root = FlowChart(nodes=["A","B"],edges=[{from:1,to:3}])');
 assert.match(range.diagnostic.reason, /out of range.*1 to 2/);
});

test('rejects malformed flows and timelines at the owning property', () => {
 for (const edges of ['[{from:1,to:4}]', '[{from:2,to:1}]', '[{from:1,to:1}]', '[{from:1,to:3}]',
  '[{from:1,to:2},{from:1,to:3}]', '[{from:1,to:2,label:"Y"},{from:1,to:3,label:"Y"}]']) {
  const body = `root = Card(flow)\nflow = FlowChart(nodes=["A","B","C"],edges=${edges})`;
  const {diagnostic} = inspectChatSurface(body);
  assert.equal(diagnostic.code, 'flow-links');
  assert.equal(diagnostic.line, 2);
  assert.match(diagnostic.property, /^(edges|nodes)\./);
  assert.equal(projectChannelCard(body, false), '');
 }
 for (const source of ['FlowChart(nodes=["A","B"],edges=[{from:0,to:2}])', 'FlowChart(nodes=[" "])',
  'Timeline(events=[])', 'Timeline(events=[{title:"Start"}])', 'Timeline(events=[{title:" ",date:"Today"}])',
  'Timeline(events=[{title:"Start",date:"May",action:"submit"}])']) assert.equal(compileChatSurface('root = '+source), undefined, source);
});

test('only inline Cartesian labels and points get the larger budget', () => {
 const list = n => JSON.stringify(Array.from({length:n}, (_,i) => i+1));
 for (const kind of ['BarChart', 'LineChart']) {
  for (const n of [30, 31, 60]) {
   const pts = list(n);
   const single = `root = ${kind}(title="Days",categories=${pts},values=${pts})`;
   const named = `root = ${kind}(title="Days",categories=${pts},series=[{name:"Days",values:${pts}}])`;
   assert.ok(compileChatSurface(single));
   assert.ok(compileChatSurface(named));
   assert.equal(projectChannelCard(single, false), projectChannelCard(named, false));
  }
  assert.equal(inspectChatSurface(`root = ${kind}(categories=${list(61)},values=${list(61)})`).diagnostic.limit, 60);
  for (const spec of ['values=[1,2]', 'values=["one"]', 'values=[1],series=[{name:"X",values:[1]}]', 'series=$relative,values=[1]']) {
   assert.match(inspectChatSurface(`root = ${kind}(categories=["D"],${spec})`).diagnostic.property, /^values/);
  }
 }
 assert.ok(inspectChatSurface(`root = LineChart(title="${' '.repeat(160)}x",categories=[1],values=[1])`).diagnostic);
 for (const source of [`$/points = ${list(13)}\nroot = LineChart(categories=${list(13)},values=$/points)`,
  `root = Table(headers=["A"],rows=[${list(13)}])`, `root = PieChart(slices=${list(13)})`,
  `root = BarChart(categories=[1],series=${list(13)})`, `root = BarChart(categories=[1],values=[${list(13)}])`,
  `root = BarChart(categories=[1],series=[{name:"X",values:[1],other:${list(13)}}])`,
  `root = LineChart(categories=${list(13)},values=sum(${list(13)}))`]) {
  assert.equal(inspectChatSurface(source).diagnostic?.limit, 12, source);
 }
});

test('template charts defer relative data but still validate static axis bounds', () => {
 for (const componentType of ['BarChart', 'LineChart']) {
  const template = [
   '$/rows = [{categories:["A"],series:[{name:"One",values:[4]}]}]',
   'root = List(_template($/rows,chart))',
   `chart = ${componentType}(categories=$categories,series=$series,yMin=2,yMax=6)`,
  ].join('\n');
  assert.ok(compileChatSurface(template));
  const {diagnostic} = inspectChatSurface(template.replace('yMax=6', 'yMax=1'));
  assert.deepEqual(diagnostic, {
   code: 'chart-data', property: 'yMax', reason: 'yMax must be greater than yMin.',
   component: 'chart', componentType, line: 3, column: 1,
  });
 }
});

test('template charts check literal fields and known lengths independently of row bindings', () => {
 for (const [chart, property] of [
  ['BarChart(categories=$labels,values=["bad"])', 'values.0'],
  ['LineChart(categories=$labels,values=$/missing)', 'values'],
  ['LineChart(categories=[],values=$points)', 'categories'],
  ['LineChart(categories=[$label," "],series=$series)', 'categories.1'],
  ['BarChart(categories=[$label],values=[1,$point])', 'values'],
  ['BarChart(categories=$labels,series=[{name:"A",values:[]}])', 'series.0.values'],
  ['LineChart(categories=$labels,series=[{name:$name,values:[1]},{name:"B",values:[1,2]}])', 'series.1.values'],
  ['LineChart(categories=["A"],series=[{name:" ",values:$points}])', 'series.0.name'],
  ['BarChart(categories=$labels,series=[{name:"A",values:$points,tone:"neon"}])', 'series.0.tone'],
  ['BarChart(categories=$labels,series=[$a,$b,$c,$d,$e,$f,$g])', 'series'],
  ['LineChart(categories=["A","B"],values=[round($point),$/bad])', 'values.1'],
  ['PieChart(slices=[$slice,{label:$label,value:-1}])', 'slices.1.value'],
  ['PieChart(slices=[{label:" ",value:$point}])', 'slices.0.label'],
  ['PieChart(slices=[{label:"A",value:$point,tone:"neon"}])', 'slices.0.tone'],
  ['PieChart(slices=[{label:$label,value:0}])', 'slices'],
 ]) {
  const body = `$/bad = "bad"\n$/rows = []\nroot = List(_template($/rows,chart))\nchart = ${chart}`;
  const {diagnostic} = inspectChatSurface(body);
  assert.equal(diagnostic?.code, 'chart-data', chart);
  assert.equal(diagnostic.property, property, chart);
  assert.equal(diagnostic.component, 'chart');
  assert.equal(diagnostic.line, 4);
 }
});

test('chat omits invalid chart rows while channels keep their static projection', async () => {
 const {createServer} = await import('vite');
 const server = await createServer({server:{middlewareMode:true,watch:null,hmr:false}, optimizeDeps:{noDiscovery:true}});
 try {
  const views = await server.ssrLoadModule('/src/ChatA2uiCharts.tsx');
  for (const [kind, args] of [
   ['BarChart', 'categories=$labels,values=$points'],
   ['LineChart', 'categories=["A"],series=[{name:$name,values:[calculate("+",round($point),@index())],tone:$tone}]'],
   ['PieChart', 'slices=[{label:"A",value:$point},{label:$name,value:0}]'],
  ]) {
   const body = [
    '$/rows = [{labels:["A"],points:[7],name:"One",point:7,tone:"success"},{name:"Missing"},{labels:["B"],points:[2,3],name:"Invalid",point:-1,tone:"neon"}]',
    'root = Column([Text("Before"),List(_template($/rows,chart)),Text("After")])',
    `chart = ${kind}(title="Report",${args})`,
   ].join('\n');
   await withCard(body, async ({find}) => {
    const view = row => renderToStaticMarkup(createElement(views[`Chat${kind}View`], find('chart', `/rows/${row}`).toJSON()));
    assert.match(view(0), /<svg.*A.*7/, kind);
    for (const row of [1, 2]) {
     const html = view(row);
     assert.equal(html, '', kind);
    }
   });
   for (const [chinese, fallback] of [[false, 'Chart data is missing or invalid.'], [true, '图表数据不完整或有误，无法显示。']]) {
    const text = projectChannelCard(body, chinese);
    assert.match(text, /^Before[\s\S]*\| A \| 7 \|[\s\S]*After$/, kind);
    assert.equal(text.split(`**Report** · ${fallback}`).length, 3, kind);
    assert.doesNotMatch(text, /@path|neon/);
   }
  }
 } finally { await server.close(); }
});

test('chart resolution exceptions stay local to the affected row in static channels', t => {
 const resolve = DataContext.prototype.resolveDynamicValue;
 t.mock.method(DataContext.prototype, 'resolveDynamicValue', function(value, ...args) {
  if (value?.['@path'] === 'points' && this.path === '/rows/0') throw Error('private expression failure');
  return resolve.call(this, value, ...args);
 });
 const body = '$/rows = [{points:[1]},{points:[2]}]\nroot = List(_template($/rows,chart))\nchart = BarChart(categories=["A"],values=$points)';
 const text = projectChannelCard(body, false);
 assert.match(text, /^- Chart data is missing or invalid\.\n- \| Category[\s\S]*\| A \| 2 \|$/);
 assert.doesNotMatch(text, /private expression|\| A \| 1 \|/);
});

test('chart resolution exceptions become field diagnostics at the compiler boundary', t => {
 const resolve = DataContext.prototype.resolveDynamicValue;
 t.mock.method(DataContext.prototype, 'resolveDynamicValue', function(value, ...args) {
  if (value?.['@path'] === '/unavailable') throw Error('private expression failure');
  return resolve.call(this, value, ...args);
 });
 for (const [componentType, args, property] of [
  ['BarChart', 'categories=$/unavailable,series=[{name:"One",values:[4]}]', 'categories'],
  ['LineChart', 'categories=["A"],series=$/unavailable', 'series'],
  ['PieChart', 'slices=$/unavailable', 'slices'],
 ]) {
  const {diagnostic} = inspectChatSurface(`root = ${componentType}(${args})`);
  assert.deepEqual(diagnostic, {
   code: 'chart-data', property, reason: 'Chart data could not be resolved.',
   component: 'root', componentType, line: 1, column: 1,
  });
 }
 assert.ok(compileChatSurface(charts));
});

test('deliverable resource-utilization.a2ui passes packaged checker and embeds offline preview', () => {
 const bundle = new URL('../frontend/dist/a2ui-authoring/a2ui-check.mjs', import.meta.url);
 const dir = mkdtempSync(join(tmpdir(), 'a2ui-chart-preview-'));
 try {
  const previewPath = join(dir, 'resource-preview.html');
  const result = spawnSync(process.execPath, [fileURLToPath(bundle), fileURLToPath(calculatorFile('resource-utilization')), '--preview', previewPath], {encoding: 'utf8'});
  assert.ifError(result.error);
  assert.equal(result.status, 0, result.stderr);
  const output = JSON.parse(result.stdout);
  assert.equal(output.ok, true);
  assert.match(output.fragment, /^#sha256=[0-9a-f]{64}$/);
  assert.equal(output.preview, previewPath);
  const html = readFileSync(previewPath, 'utf8');
  assert.match(html, /id="a2ui-source">[A-Za-z0-9+/=]+<\/script>/);
  assert.match(html, /container:chat-content \/ inline-size/);
  assert.doesNotMatch(html, /max-width:600px/);
 } finally {
  rmSync(dir, {recursive: true, force: true});
 }
});

test('chart values retain the input precision in both channel languages and accessible tables', async () => {
 const values = [0.001, 0.003, 0.002, 0.004, 123.456, 123456789.01];
 assert.equal(formatChartValue(-0.0001, '%'), '-0.0001%');
 assert.equal(formatChartValue(1e-14), '1e-14');
 assert.equal(formatChartValue(-0), '0');
 const axis = computeAxisScale([123456789.0001, 123456789.0005], {includeZero: false});
 assert.ok(axis.ticks.length >= 2 && axis.ticks.every((t, i) => !i || t > axis.ticks[i - 1]));
 const {createServer} = await import('vite');
 const server = await createServer({server:{middlewareMode:true, watch:null, hmr:false}, optimizeDeps:{noDiscovery:true}});
 try {
  const views = await server.ssrLoadModule('/src/ChatA2uiCharts.tsx');
  for (const kind of ['LineChart', 'BarChart', 'PieChart']) {
   const categories = values.map((_, i) => 'Day ' + i);
   const args = kind === 'PieChart'
    ? {slices: values.map((value, i) => ({label: categories[i], value})), donut: true}
    : {categories, values, showValues: true};
   const body = 'root = ' + kind + '(unit="元",' + Object.entries(args).map(([k,v]) => k + '=' + JSON.stringify(v)).join(',') + ')';
   const html = renderToStaticMarkup(createElement(views['Chat' + kind + 'View'], {...args, unit: '元'}));
   const en = projectChannelCard(body, false);
   const zh = projectChannelCard(body, true);
   for (const [i, value] of values.entries()) {
    const row = '| Day ' + i + ' | ' + value + ' 元 |';
    assert.ok(en.includes(row) && zh.includes(row), kind + ' ' + row);
    assert.ok(html.includes('<td>' + value + ' 元</td>'), kind + ' table ' + value);
   }
  }
 } finally { await server.close(); }
});

test('chart data normalization, axis scaling, and formatting preserve small values and bounds', () => {
 const res = normalizeCartesianChart({
  categories: ['内存', 'CPU', 'Ceph', 'SFS', 'OSS'],
  series: [
   {name: '当前利用率', values: [68.8, 63.7, 56.2, 33.3, 0.77]},
   {name: '30天预测', values: [62.6, 59.4, 60.4, 30.4, 0.73]},
  ],
  unit: '%',
  yMin: 0,
  yMax: 100,
 });
 assert.ok(res.data);
 assert.equal(formatChartValue(68.8, '%'), '68.8%');
 assert.equal(formatChartValue(0.77, '%'), '0.77%');
 assert.equal(formatChartValue(118, 'ms'), '118 ms');
 const axis = computeAxisScale(res.data.series.flatMap(s => s.values), {includeZero: true, yMin: 0, yMax: 100, tickCount: 5});
 assert.deepEqual(axis, {min: 0, max: 100, ticks: [0, 20, 40, 60, 80, 100]});

 const overflowAxis = computeAxisScale([12, 115], {includeZero: true, yMin: 0, yMax: 100, tickCount: 5});
 assert.equal(overflowAxis.max >= 115, true);

 const pie = normalizePieChart({
  slices: [{label: 'Hot', value: 142}, {label: 'Warm', value: 88}],
  unit: 'TB',
 });
 assert.ok(pie.data);
 assert.equal(pie.data.total, 230);
 assert.equal(formatChartPercent(pie.data.slices[0].share), '61.7%');
 assert.equal(formatChartPercent(0.0005), '<0.1%');

 const single = normalizePieChart({slices: [{label: 'Only', value: 10}]});
 assert.ok(single.data);
 assert.equal(single.data.slices[0].share, 1);
});

test('static channel projection converts LineChart, BarChart and PieChart to readable Markdown tables', () => {
 const resourceZh = projectChannelCard(fileSource('resource-utilization'), true);
 assert.match(resourceZh, /上升 4\.2 个百分点/);
 assert.match(resourceZh, /\*\*当前利用率 vs 30 天预测\*\*/);
 assert.match(resourceZh, /\| 项目 \| 当前利用率 \| 30天预测 \|/);
 assert.match(resourceZh, /\| 内存 \| 68\.8% \| 62\.6% \|/);
 assert.match(resourceZh, /\| OSS \| 0\.77% \| 0\.73% \|/);
 assert.match(resourceZh, /\| 内存 \| 68\.8% \| 62\.6% \| -6\.2 个百分点 \|/);
 assert.match(resourceZh, /\| Ceph \| 56\.2% \| 60\.4% \| \+4\.2 个百分点 \|/);
 assert.match(resourceZh, /\| OSS \| 0\.77% \| 0\.73% \| -0\.04 个百分点 \|/);
 for (const wrongUnit of ['+4.2%', '-6.2%', '-4.3%', '-2.9%', '-0.04%', '上升 4.2%']) {
  assert.equal(resourceZh.includes(wrongUnit), false, `unexpected percentage unit on delta: ${wrongUnit}`);
 }

 const multiEn = projectChannelCard(charts, false);
 assert.match(multiEn, /\*\*Utilization vs forecast\*\*/);
 assert.match(multiEn, /\| Category \| Current \| Forecast \|/);
 assert.match(multiEn, /\*\*API latency\*\*/);
 assert.match(multiEn, /\| Jan \| 42 ms \| 118 ms \|/);
 assert.match(multiEn, /\*\*Storage mix\*\*/);
 assert.match(multiEn, /\| Item \| Value \| Share \|/);
 assert.match(multiEn, /\| Hot \| 142 TB \| 45\.8% \|/);
 assert.doesNotMatch(multiEn, /BarChart\(|LineChart\(|PieChart\(/);
});

test('A2UI file attachments drop fixed 320px width and wire Web surface rendering safely', () => {
 const a2uiCss = readFileSync(new URL('../frontend/src/chat-a2ui.css', import.meta.url), 'utf8');
 assert.doesNotMatch(a2uiCss, /\.chat-a2ui-file\s*\{[^}]*width:\s*320px/);
 assert.match(a2uiCss, /\.chat-a2ui-card:has\(\.chat-a2ui-grid\[data-bounded\]\)/);

 const chatCss = readFileSync(new URL('../frontend/src/styles/chat.css', import.meta.url), 'utf8');
 assert.match(chatCss, /> :is\(\.markdown-body, \.artifacts\) :is\([^)]*\.chat-a2ui-chart/);

 const panel = readFileSync(new URL('../frontend/src/Panel.tsx', import.meta.url), 'utf8');
 assert.doesNotMatch(panel, /a2ui=\{!isWebSurface\(\)/);
 assert.doesNotMatch(panel, /file\.a2ui && !isWebSurface\(\)/);
 assert.match(panel, /ChatA2uiSubmission\.Provider value=\{isWebSurface\(\) \? null : a2uiSubmission\}/);
});

test('recovery reads only literal text and complete table rows on unconditional paths', () => {
 const source = [
  '$/value = "hidden"',
  'root = Card(Column([Text("Next pickup"), row, table, missing, action, secret, conditional, Text($/value)]))',
  'row = Row([Text("Tuesday"), Text("12:30")])',
  'table = Table(headers=["Route","Minutes"],rows=[["Bus",40],["Train"]])',
  'action = Button(Text("Send"),action=Event("submit",{value:$/value},userMessage="Send {value}"))',
  'secret = TextField("Code",$/value,variant="obscured")',
  'conditional = Show(false,Text("inactive"))',
  'unrelated = Text("orphan")',
 ].join('\n');
 assert.ok(inspectChatSurface(source).diagnostic);
 assert.equal(recoverChatText(source), 'Next pickup\nTuesday\n12:30\nRoute Bus · Minutes 40');
 assert.equal(recoverChatText('root = Column([Text("Ready"),root])'), 'Ready');
});

test('recovery never promotes source, action arguments, unsafe paths or damaged payloads', () => {
 for (const body of [
  'root = Text("broken"', 'root = Column([missing])', 'root = Text("a")\nsurface chat\nroot = Text("b")',
  'root = Button(Text("Click"),action=openUrl("https://example.test"))',
  'root = Image("data:image/png;base64,AAAA")', 'root = Text("file:///private/tmp/a")',
  'root = Text("root = Card(foo)")', 'root = Text("https://example.test")', 'root = Text("<a2ui>")',
  'root = Text("'+ 'x'.repeat(262144) +'")', 'root = Text("'+ 'x'.repeat(1025) +'")',
  '$/__proto__/unsafe = 1\nroot = Text("x")',
 ]) assert.equal(recoverChatText(body), '', body.slice(0, 60));
});

test('Notebook everyday examples work verbatim in chat and static delivery', () => {
 const rules = readFileSync(new URL('../internal/botworkspace/personal-agent.md', import.meta.url), 'utf8');
 const examples = [...rules.matchAll(/^<a2ui>\r?\n.*\r?\n<\/a2ui>\r?$/gm)];
 assert.deepEqual(examples.map(([example]) => {
  const [{body}] = render(example).blocks;
  for (const chinese of [true, false]) assert.ok(projectChannelCard(body, chinese));
  return compileChatSurface(body).createSurface.components[0].component;
 }), ['Table', 'Status', 'Metrics', 'Details']);
 const mixed = 'root = Column([Status([["done","测试"],["running","构建"]]),Metrics([["额度","32%"]]),Details("说明","公开文本 *x* /Users/private")])';
 assert.match(projectChannelCard(mixed, true), /已完成.*测试[\s\S]+进行中.*构建[\s\S]+额度.*32%[\s\S]+说明[\s\S]+公开文本 \\\*x\\\* …/);
 assert.match(projectChannelCard(mixed, false), /Done.*测试[\s\S]+In progress.*构建/);
 for (const invalid of ['Metrics([["x"]])','Metrics([["x",""]])','Status([["fake","x"]])','Status([["done","x","y"]])','Details("x","")']) {
  assert.equal(compileChatSurface('root = '+invalid), undefined);
 }
});

test('only complete literal rows preview at every split, matching the strict final message', () => {
 for (const [head, rows] of [
  ['Table(["A","B"],[', ['["a]",12]', '["😀",3]']],
  ['Table(headers=["A","B"],rows=[', ['["a",1]', '["b",2]']],
  ['Status([', ['["done","测\\\"试"]', '["running","构建"]']],
  ['Metrics([', ['["配额","32%"]', '["标签","</a2ui>"]']],
 ]) {
  const prefix = '<a2ui>\r\nroot = '+head;
  const first = prefix+rows[0], last = prefix+rows.join(',\r\n');
  const source = last+'])\r\n</a2ui>';
  const final = compileChatSurface(render(source).blocks[0].body);
  assert.ok(final);
  const interim = compileChatSurface(first.slice(8)+'])');
  assert.ok(interim);
  for (let i = 3; i < source.length; i++) {
   const part = source.slice(0,i);
   const [live] = render(part,true).blocks;
   assert.equal(live.closed, false);
   assert.deepEqual(streamChatRows(previewRows(live.source)), i < first.length ? undefined : i < last.length ? interim : final, part);
   assert.equal(render(part,false).blocks[0].body, '');
  }
 }
 for (const body of ['Details("a","b")','Button(Text("send"))','Table(["a"],[[$/value]]','Status([["bad","x"]]','Metrics([["x","a"]'.padEnd(17000)]) {
  assert.equal(streamChatRows(previewRows('<a2ui>\nroot = '+body)), undefined);
 }
});
