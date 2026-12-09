import {readFileSync, writeFileSync} from 'node:fs';
import {ExpressFormat, SkillGenerator} from '@a2ui/agent';
import {chatCatalog} from '../frontend/src/chat-a2ui-catalog.ts';
import {comparison, collection, draft, budget, calculator, weather, practice, charts} from './a2ui-chat-examples.mjs';

const target = new URL('../internal/botskills/skills/bot-core/references/a2ui-chat.md', import.meta.url);
// Keep the historical Form renderer out of the card authoring reference.
const authoringCatalog = chatCatalog.derive({
 catalogId: chatCatalog.id,
 components: [...chatCatalog.components.keys()].filter(name => name !== 'Form'),
});
const format = new ExpressFormat([authoringCatalog], {version: 'v1.0', allowedMessages: ['createSurface']});
const generated = new SkillGenerator(format).generateSkill().content;
// Replace the general event and surface rules with the desktop action contract.
const sections = generated.split(/\n(?=\d+\. |## )/);
const unsupported = /^(8\. Action events|12\. Required actions|13\. Surface targeting)/;
if (sections.filter(section => unsupported.test(section)).length !== 3) throw Error('Review upstream Express rules before regenerating');
const rules = sections.filter(section => !unsupported.test(section)).join('\n')
 .replace(/^You must output the user interface using A2UI Express\.\n\n/m, '')
 .replace(/^   root = ComponentB.*Event.*\n/m, '')
 .replace(/^   - Strings:[^\n]*\n     Raw Strings:[^\n]*\n/m, '   - Strings: Use double-quoted single-line strings.\n')
 .replace(/^   - Dates & Times:[^\n]*\n/m, '')
 .replace(/^7\. Logic and validation:[^\n]*/m, '7. Prefix supported client checks with ?. For example, ?email("Enter an email address").')
 .replace('itemTemplate = Image($url)', 'itemTemplate = Text($name)');

const examples = [['Compare details in tabs', comparison], ['Repeat supplied records', collection], ['Edit and validate a local draft', draft], ['Compare and send a budget', budget], ['Calculate locally with a keypad', calculator], ['Send a weather query', weather], ['Practice across tabs, score locally or ask Bot', practice], ['Visualize metrics with bar, line and pie charts', charts]];
const local = `# Present results with chat cards

Lead with the useful conclusion or recommendation in Markdown. Put the structured details in a card at the point where they belong in the answer. Use a Table for a compact comparison with shared columns, a BarChart, LineChart or PieChart for numeric comparisons, trends or shares, a List for repeated records, and a form when showing fields together helps the user understand or supply information. Use one compact inline block when it fits. Put its sentinels at column one on their own lines, with blank lines separating the block from prose. Give the card a short, descriptive title and make labels self-contained.

For a card with charts, tables or several interacting controls, edit a UTF-8 \`.a2ui\` file in Notebook. Write only the Express body, without the enclosing tags. Open the installed offline preview at \`../assets/a2ui-preview.html\` relative to this reference and choose the draft. Exercise the controls and check both wide and narrow layouts. For an invalid card, expand the diagnostic, edit the same file and select it again. This works without Node.js or Python. Preview actions stay local.

For automated checking when Node.js 24 or later is available, run \`node "<skill-assets>/a2ui-check.mjs" "card.a2ui"\`. It returns JSON diagnostics or the checked file's SHA-256 fragment. Add \`--preview "new-preview.html"\` for a standalone preview with the source embedded.

When delivering a checked file from Codex, put a Markdown link to the Notebook file in its own paragraph and append the exact \`#sha256=…\` fragment for the exact bytes you previewed. Use the checker result or obtain the digest with \`shasum -a 256\` on macOS, \`sha256sum\` on Linux, or \`Get-FileHash -Algorithm SHA256\` on Windows (lowercase the hex). For example, link \`[Calculator](Calculator.a2ui#sha256=…)\`. Send the actual fragment, without elision. The attachment is rendered at that paragraph in both desktop and Web chat. In Caelis, use the existing \`PublishArtifact\` tool to publish the checked file with its \`.a2ui\` name. The card appears with the published attachment. If the file changes before delivery, check and preview it again.

Use \`BarChart\` for single or grouped category comparisons (pass 1 to 6 \`series\` objects \`{name, values, tone?}\` matching 1 to 12 \`categories\`), \`LineChart\` for trends over ordered \`categories\`, and \`PieChart\` for part-to-whole shares (1 to 12 \`slices\` objects \`{label, value, tone?}\` with non-negative numeric values and a positive total; set \`donut=true\` for a ring chart with a centered total). Supply \`unit\` (such as \`"%"\`, \`"ms"\`, or \`"TB"\`) and optional \`yMin\`/\`yMax\` bounds when a fixed scale improves readability. Charts and tables expand across the available message content width in wide windows and adapt cleanly to narrow windows, while compact grids with \`maxWidth\` stay compact.

Use Grid for equal-width columns and Cell for a child that spans columns. Use the grid's maxWidth and gap to keep groups compact, and its accent for optional orange accents. Leave most colors at their theme defaults. For occasional emphasis, use tone="success" for a positive result, tone="warning" for a caution, or tone="danger" for an error or destructive action on Text or Button. Give the status or action a clear label. On buttons set the tone on Button itself. Use Button tone and shape for control roles and selected for a bound toggle state. Use text align and digits when values should stay right-aligned and tabular. Press through the actual workflow before delivering.

Use the controls for a task the user can do in the card. Give every input a meaningful label and bind it to an initialized local path. TextField produces text, including its number variant. Use \`?required("…")\` for required answers and \`?numberInRange(0,"…")\` for numeric text. Use vertical ChoicePicker rows for long labels, chips for short choices, and Slider steps for bounded numeric choices. Use Table for a small set of records with column headers.

Use \`Button(Text("…"), action=Event("set", {"/path": value}))\` for local actions. Give each button a single Text label that names its effect. You can bind the label text to local data, including the current item in a repeated template. A set event updates one or more existing absolute paths on the same card. Each value is evaluated against the pre-click data, then all changes publish together. Declare initial values before binding the inputs. Use \`Show(condition, child)\` and a button's \`enabled\` to follow the same data. Tab changes preserve bindings. For calculated output, use \`display(value,"…")\` with a recovery message for invalid input such as division by zero.

To hand something to Bot, use a button with a specific call to action and \`Event("submit", {city: $/city, period: $/period}, userMessage="Check the weather in {city} for {period}.")\`. Each named placeholder must match a declared field. Field values can come from any tab and can be derived with a catalog function. Use \`enabled=and([present($/city),present($/period)])\` or relevant checks so all required answers are valid before sending. Declare only the values needed for this request, including when multiple tabs have other inputs or private notes. The user can keep editing while the card is open. Card inputs reset when the user reopens chat. The submitted text returns to the Session that produced the card and appears in history as a user message in desktop chat. If the Session is unavailable, the card reports that the message was not sent. Do not add a sending disclaimer or a copy of the outgoing text to the card.

Weixin and Telegram show the card at the same point in the reply as static text, including chart data (projected as readable Markdown tables with units and pie shares), table data, tab contents, visible field labels and options, and button labels. Keep the information self-contained. Give any necessary reply instruction in ordinary chat and use the existing approval or question workflow for explicit Runtime decisions. Omit duplicate copies of the card, screenshots of it, and instructions to switch clients. Never request secrets or hidden values.

Use the signatures below. Assign initial data with \`$/path = value\`. Use double-quoted, single-line strings, and up to 12 items per list or group. The host accepts one \`root\` tree of up to 40 components per block. A nested expression can contain up to five function calls on any branch. Simplify longer expressions or derive intermediate values. Keep repeated templates shallow. Use only the set and submit button events. Omit surface directives, explicit updates, media and standalone calls.

## Desktop chat examples

${examples.map(([title, body]) => '### '+title+'\n\n```text\n<a2ui>\n'+body+'\n</a2ui>\n```').join('\n\n')}

## Protocol and catalog reference

<!-- Generated by @a2ui/agent SkillGenerator from the desktop catalog derived from @a2ui/web_core Basic v1.0. Apache-2.0. Bot narrows the output contract and examples to the supported subset. As installed, the license is in ../assets/A2UI-LICENSE. -->

`;
const result = local + rules.trimEnd() + '\n';
if (process.argv.includes('--check')) {
 // Git can check text files out with CRLF on Windows.
 if (readFileSync(target, 'utf8').replaceAll('\r\n', '\n') !== result) throw Error('Stale desktop chat A2UI reference. Run node script/generate-chat-a2ui-reference.mjs');
} else {
 writeFileSync(target, result);
}
