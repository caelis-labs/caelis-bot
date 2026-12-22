# Present results with A2UI

Lead with the takeaway. Add a card where it reveals a pattern or lets the user
try a frontend prototype in chat. Use plain text when one sentence suffices.
Check unfamiliar [components](#catalog-signatures) and [interactions](interactions.md).
Desktop and Web display cards as the user scrolls. On Telegram and Weixin,
stay within 12 cards including files and summarize the rest.

## Check and embed a file

For branching flows and complex interactions, save only the Express body
in a UTF-8 Notebook `.a2ui` file. Run with Node.js 24+ from Notebook:

`node "<skill-assets>/a2ui-check.mjs" "trip.a2ui"`

Fix diagnostics and recheck edits. Embed only after `ok: true`.
Review placement notes. If validation fails, give the result in prose.

After it passes, preview layout or local controls as needed with
`--preview "new-preview.html"` or the [offline preview](../assets/a2ui-preview.html).
Only claim visual verification after viewing it.

In Caelis and Codex, put the link in its own paragraph. Replace
`#sha256=…` with the returned `fragment` exactly.

`[Travel plan](trip.a2ui#sha256=…)`

The pin allows recovery of that version if the snapshot is missing. Desktop-only
absolute paths outside Notebook require a pin and the unchanged file.

## Everyday examples

For short inline cards, copy the tags at column one without the fence.
Leave a blank line between prose and the block. Use verified data.

### Scan a list

```text
Your last pickup is at 11:30.

<a2ui>
$/stops = [{place:"Library",time:"10:00"},{place:"Florist",time:"10:45"},{place:"Bakery",time:"11:30"}]
root = Card(List(_template($/stops,stop)))
stop = Row([Text($place),Text($time)],justify="spaceBetween")
</a2ui>
```

### Compare shared fields

```text
The train is fastest. The bus costs least.

<a2ui>
root = Table(headers=["Route","Time","Fare"],rows=[["Train","25 min","$8"],["Bus","45 min","$3"],["Taxi","35 min","$22"]])
</a2ui>
```

## Compose the card

- Group sections with Column and Card. Use `gap="tight"` within a group and `gap="roomy"` between sections. For peers, use Row with `narrow="stack"` or `narrow="wrap"`. Use Grid and Cell for equal columns and spans.
- Center groups with `width="compact"` or `"reading"`. Use `"fill"` for wide cards. Set `weight` on direct children for relative space. Use `fill=true` on a Button aligned with a field.
- Text supports basic Markdown, `"heading"`, `"title"` and `"caption"`. Label states in words. Icon accepts v1.0 names or `{svgPath:"…"}` in a 24 × 24 view box.
- Describe images. Use HTTP(S), same-origin relative URLs, inline image data or a retained image handle or matching name from this turn.
- Use grouped bars for related series and `donut=true` for a ring.

## Bind data and actions

Define one `root` per card. Use straight double quotes, one-line strings,
`name=value` for component arguments and `key:value` inside objects. Use only
listed names. Keep each card within 256 KiB, 40 components including inline
children and five nested calls per branch. Lists, bound arrays and pie slices
allow 12 entries. Only inline line and bar labels and point arrays allow more.

Initialize data with `$/path = value`. Bind inputs to initialized paths and
label each field. TextField yields text. Validate with `?required("…")` or
`?numberInRange(0,"…")`. In a List template, use relative paths such as `$place`.
Use `Show`, `enabled` and `selected` to reflect the same state. Give Button a
Text child or an Icon child with an accessible Button `label`. Use `openUrl(url)`
for an HTTP(S) link the user can open on click.

## Catalog signatures

<!-- Generated from the Bot catalog using @a2ui/agent SkillGenerator (Apache-2.0, ../assets/A2UI-LICENSE). -->

### Component signatures

• BarChart(title? (static), categories, series?, unit? (static), yMin? (static), yMax? (static), showValues? (static), weight? (static), values?)
• Button(child (static), variant? (static), action (static), weight? (static), label?, shape? (static), fill? (static), align? (static), tone? (static), selected?, enabled?, checks? (static))
• Card(child (static), weight? (static), width? (static), padding? (static))
• Cell(child (static), span (static))
• CheckBox(label, value, weight? (static), checks? (static))
• ChoicePicker(label?, variant? (static), options (static), value, displayStyle? (static), filterable? (static), weight? (static), checks? (static))
• CodeBlock(code (static))
• Column(children, justify? (static), align? (static), weight? (static), gap? (static), width? (static))
• Details(title (static), body (static))
• Disclosure(title (static), child (static), open? (static))
• Divider(axis? (static), weight? (static))
• Flashcard(front (static), back (static))
• FlowChart(nodes (static), edges? (static), title? (static))
• Grid(children, columns (static), gap? (static), maxWidth? (static), accent? (static))
• Icon(name, weight? (static), label?, variant? (static), tone? (static))
• Image(url, description?, fit? (static), variant? (static), weight? (static))
• LineChart(title? (static), categories, series?, unit? (static), yMin? (static), yMax? (static), showValues? (static), weight? (static), values?)
• List(children, direction? (static), align? (static), weight? (static), gap? (static))
• Metrics(rows (static))
• PieChart(title? (static), slices, unit? (static), donut? (static), showPercent? (static), weight? (static))
• Quiz(questions (static))
• Row(children, justify? (static), align? (static), weight? (static), gap? (static), width? (static), narrow? (static))
• Setting(label (static), child (static), description? (static))
• Show(when, child (static))
• Slider(label?, min? (static), max (static), value, steps? (static), weight? (static), checks? (static))
• Status(rows (static))
• Table(headers (static), rows)
• Tabs(tabs (static), weight? (static))
• Text(text, variant? (static), weight? (static), align? (static), tone? (static), digits? (static))
• TextField(label, value, placeholder?, variant? (static), weight? (static), checks? (static))
• Timeline(events (static), title? (static))
• Toolbar(title (static), child (static))

### Function signatures

• and(values)
• calculate(op?, left?, right?)
• choose(when?, yes?, no?)
• compare(op, left?, right?)
• count(values?)
• display(value?, fallback, decimals?)
• email(value)
• formatCurrency(value, currency, decimals?, grouping?)
• formatDate(value, format)
• formatNumber(value, decimals?, grouping?)
• formatString(value)
• length(value, min?, max?)
• not(value)
• numberInRange(value?, min, max?)
• numeric(value, min?, max?)
• openUrl(url)
• or(values)
• pluralize(value, zero?, one?, two?, few?, many?, other)
• present(value?)
• regex(value, pattern)
• required(value)
• round(value?, mode?)
• sameSet(left?, right?)
• sum(values?)
