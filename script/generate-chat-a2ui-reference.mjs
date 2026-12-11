import {readFileSync, writeFileSync} from 'node:fs';
import {ExpressFormat, SkillGenerator} from '@a2ui/agent';
import {chatCatalog} from '../frontend/src/chat-a2ui-catalog.ts';

const target = new URL('../internal/botskills/skills/bot-core/references/a2ui-chat.md', import.meta.url);
// Keep the historical Form renderer out of new authoring guidance.
const authoringCatalog = chatCatalog.derive({
 catalogId: chatCatalog.id,
 components: [...chatCatalog.components.keys()].filter(name => name !== 'Form'),
});
const format = new ExpressFormat([authoringCatalog], {version: 'v1.0', allowedMessages: ['createSurface']});
const generated = new SkillGenerator(format).generateSkill().content;
const signatures = [...generated.matchAll(/^## Positional (Component|Function) Signatures\n([\s\S]*?)(?=^## |$(?![\s\S]))/gm)]
 .map(([, kind, text]) => '### '+kind+' signatures\n\n'+text.split('\n').filter(line => line.startsWith('• ')).join('\n'));
if (signatures.length !== 2 || signatures.some(section => !section.includes('• '))) {
 throw Error('Review upstream Express signatures before regenerating');
}

const local = `# Present results with chat cards

Put the useful conclusion in Markdown and the structured details at the point where they belong. Use Text headings for hierarchy, List for repeated records, Table for comparisons with shared columns, and charts for numeric comparisons, trends or shares.

## Compose the card

- Group related elements with Column, place peers with Row, and frame the result with Card. Use \`gap="tight"\` for a label and its detail, \`gap="roomy"\` between sections, and Card's \`padding="roomy"\` for more breathing room. The default is \`normal\`.
- Use Row or Column's \`justify\` on its main axis and \`align\` on its cross axis. Use \`weight\` on direct children for relative space. For two panes, set \`narrow="stack"\` on Row. For a short icon-and-label group, use \`narrow="wrap"\`.
- Use \`width="compact"\` or \`width="reading"\` on the group to center it at a readable width. Use \`width="fill"\` on a card or group that needs the full chat measure. Use \`fill=true\` on Button to align it with a field, plus \`variant="primary"\` for the main action or \`"borderless"\` for a quiet action. Use bound \`selected\` and \`align="start"\` for a list of choices.
- Use Text variants \`"heading"\`, \`"title"\` and \`"caption"\` for sections, labels and detail. Use the default theme and label each state in text. Text and Icon support the success, warning and danger tones. Icon's optional \`variant="badge"\` and \`tone="accent"\` emphasize a decorative glyph. Icon accepts the v1.0 names or \`{svgPath:"…"}\` in a 24 × 24 view box. Bind the name or path when the icon changes with state. Text supports basic Markdown formatting.
- Image takes a URL or data binding. Use HTTP(S), a same-origin relative URL, or an inline \`data:image/…\` URL. Describe informative images. In chat, a retained image link or an image attached or generated in the same turn can also be referenced by its authorized handle or matching name. \`asset:caelis-avatar\` continues to work in saved cards.
- Use grouped BarChart or LineChart series as \`{name, values, tone?}\` with values matching the category labels. Use PieChart slices as \`{label, value, tone?}\` with non-negative values and a positive total, or \`donut=true\` for a ring. Include the unit when relevant. Grid and Cell remain available for equal columns and spans.

## Bind and test interactions

Initialize data with \`$/path = value\`. Bind inputs to initialized paths, label each field and use \`?required("…")\` or \`?numberInRange(0,"…")\` for validation. TextField yields text. Use \`List(_template($/items,item))\` and read each item with relative paths such as \`$name\`. Define one \`root\`, keep strings on one line with double quotes, and pass literal values for arguments marked static. The limit is 40 components, 12 collection entries and five nested function calls per branch.

\`\`\`text
$/ready = false
root = Card(Column([Text("Sample draft","heading"),preview,open],gap="roomy",width="compact"),width="fill")
preview = Show($/ready,Text("Your preview is ready."))
open = Button(Text("Show preview"),variant="primary",fill=true,action=Event("set",{"/ready":true}))
\`\`\`

A set event updates existing absolute paths in one local operation using the pre-click values. Use a Text child, or an Icon child with the Button’s accessible \`label\`. Use \`openUrl(url)\` as a Button action to open HTTP(S) on click. Use \`Show\`, \`enabled\` and \`selected\` to reflect the same data. A submit button sends ordinary user text back to the Session that supplied the card. For example, use \`Event("submit",{city:$/city},userMessage="Check the weather in {city}.")\`. Include only the fields needed for that request. Use sample data in demonstrations and keep secrets out of cards. Inputs reset when chat is reopened. Telegram and Weixin read the initial card as Markdown, including the chart data, fields and action labels.

If a channel shows an unavailable card, point the user to the original card in
Caelis Bot chat. Keep the original result and its delivery receipt when checking
what happened.

## Preview and deliver

For an inline card, put \`<a2ui>\` and \`</a2ui>\` on their own lines at column one, with blank lines separating the block from prose. For a complex card, save the Express body alone as a UTF-8 \`.a2ui\` file in Notebook. Choose the file in the installed [offline preview](../assets/a2ui-preview.html), try the controls at wide and narrow widths and fix diagnostics. Preview actions stay local. Inline image data works offline. Use Choose companion images for a relative filename when opening the HTML locally. A remote image needs connectivity unless the browser already cached it. Use the catalog below with the existing Express syntax and set and submit events.

With Node.js 24+, \`node "<skill-assets>/a2ui-check.mjs" "card.a2ui"\` returns diagnostics or the exact SHA-256 fragment. Add \`--preview "new-preview.html"\` to embed the draft in an offline HTML preview. In Codex, put a standalone Markdown link with that exact fragment in the reply. In Caelis, publish the checked file with its \`.a2ui\` name using \`PublishArtifact\`. Recheck after edits.

## Catalog signatures

<!-- Generated from the Bot catalog using @a2ui/agent SkillGenerator (Apache-2.0, ../assets/A2UI-LICENSE). -->

`;
const result = local + signatures.join('\n\n') + '\n';
if (process.argv.includes('--check')) {
 // Git can check text files out with CRLF on Windows.
 if (readFileSync(target, 'utf8').replaceAll('\r\n', '\n') !== result) throw Error('Stale desktop chat A2UI reference. Run node script/generate-chat-a2ui-reference.mjs');
} else {
 writeFileSync(target, result);
}
