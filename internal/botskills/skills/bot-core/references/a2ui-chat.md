# Present results with A2UI

Use a card without waiting to be asked when it helps the user scan several
records, compare trade-offs, see a trend or choose a next step. Use plain text
for a single fact, a short update or a simple answer. Respect the requested
format. Lead with the conclusion in prose and put the card where its details
belong. Avoid repeating the whole card in text.

## Everyday examples

Send the inline block as shown, without the surrounding code fence. Keep the
tags at column one on separate lines, with blank lines between prose and the
block. Replace the sample data with verified facts.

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
The train saves 20 minutes for an extra $5.

<a2ui>
root = Table(headers=["Route","Time","Fare"],rows=[["Train","25 min","$8"],["Bus","45 min","$3"]])
</a2ui>
```

### Ask for a preference

```text
How would you like to get to the park? Choose below or reply with “walking” or “cycling”.

<a2ui>
$/mode = []
root = Card(Column([mode,clear,send]))
mode = ChoicePicker(label="Travel mode",variant="mutuallyExclusive",options=[{label:"Walking",value:"walking"},{label:"Cycling",value:"cycling"}],value=$/mode)
clear = Button(Text("Clear"),action=Event("set",{"/mode":[]}))
send = Button(Text("Suggest a route"),enabled=present($/mode),action=Event("submit",{mode:$/mode},userMessage="Suggest a {mode} route to the park."))
</a2ui>
```

## Interaction and fallback

- Keep essential facts and options visible initially. Desktop and Web support
  local controls. `set` changes existing absolute paths together using pre-click
  values. Reopening history restores initial values and sends nothing.
- Only an explicit desktop `submit` click sends the filled template as ordinary
  user text to the original Session. Label the action clearly and include only
  the necessary fields. Keep secrets out. Web cannot submit. Offer a text reply
  for preferences when controls are unavailable.
- Keep approvals and pending questions on their original requests with their
  exact choices. A card cannot grant permission, run tools or prove success.
  If an outcome is unknown, check the original receipt without repeating the action.
- Telegram and Weixin show the initial card as static Markdown, including
  data, fields and button labels. If a card cannot be validated or displayed,
  give the useful result in text. For an unavailable channel card, point to the
  original in Caelis Bot chat and retain the original delivery receipt.

## Compose the card

- Group related elements with Column, place peers with Row, and frame the result with Card. Use `gap="tight"` for a label and its detail, `gap="roomy"` between sections, and Card's `padding="roomy"` for more breathing room. The default is `normal`.
- Use Row or Column's `justify` on its main axis and `align` on its cross axis. Use `weight` on direct children for relative space. For two panes, set `narrow="stack"` on Row. For a short icon-and-label group, use `narrow="wrap"`.
- Use `width="compact"` or `width="reading"` on the group to center it at a readable width. Use `width="fill"` on a card or group that needs the full chat measure. Use `fill=true` on Button to align it with a field, plus `variant="primary"` for the main action or `"borderless"` for a quiet action. Use bound `selected` and `align="start"` for a list of choices.
- Use Text variants `"heading"`, `"title"` and `"caption"` for sections, labels and detail. Use the default theme and label each state in text. Text and Icon support the success, warning and danger tones. Icon's optional `variant="badge"` and `tone="accent"` emphasize a decorative glyph. Icon accepts the v1.0 names or `{svgPath:"…"}` in a 24 × 24 view box. Bind the name or path when the icon changes with state. Text supports basic Markdown formatting.
- Image takes a URL or data binding. Use HTTP(S), a same-origin relative URL, or an inline `data:image/…` URL. Describe informative images. In chat, a retained image link or an image attached or generated in the same turn can also be referenced by its authorized handle or matching name. `asset:caelis-avatar` continues to work in saved cards.
- Compare amounts with BarChart, trends with LineChart and shares with PieChart. Use grouped BarChart or LineChart series as `{name, values, tone?}` with values matching the category labels. Use PieChart slices as `{label, value, tone?}` with non-negative values and a positive total, or `donut=true` for a ring. Include the unit when relevant. Grid and Cell remain available for equal columns and spans.

## Bind data and actions

Define one `root`. Use double-quoted, single-line strings and literal values
for static arguments. Stay within 40 components, 12 collection entries and
five nested function calls per branch.

Initialize data with `$/path = value`. Bind inputs to initialized paths and
label each field. TextField yields text. Validate with `?required("…")` or
`?numberInRange(0,"…")`. In a List template, use relative paths such as `$place`.
Use `Show`, `enabled` and `selected` to reflect the same state. Give Button a
Text child or an Icon child with an accessible Button `label`. Use `openUrl(url)`
for an HTTP(S) link the user can open on click.

## Preview and deliver a file

For a complex card, save just the Express body without tags as a UTF-8 `.a2ui`
file in Notebook. Choose it in the [offline preview](../assets/a2ui-preview.html).
Try wide and narrow layouts, test controls and fix diagnostics. Preview actions
stay local. Inline image data works offline. Use **Choose companion images** for
relative filenames when opening the HTML locally. Remote images need connectivity
unless cached.

With Node.js 24+, `node "<skill-assets>/a2ui-check.mjs" "card.a2ui"` returns
diagnostics or the exact SHA-256 fragment. Add `--preview "new-preview.html"`
to embed the draft in an offline preview. In Caelis and Codex, put a Markdown
link to the Notebook file in its own paragraph where the card belongs, such as
`[Summary](card.a2ui)`. Append the checker's exact `#sha256=…` fragment to
pin the checked version. Recheck after edits. The pin lets Bot recover a
card if its original snapshot is missing. For a desktop-only card outside
Notebook, include the pin on the absolute local path and keep the checked file
available. An unpinned path outside Notebook opens as an ordinary file.

## Catalog signatures

<!-- Generated from the Bot catalog using @a2ui/agent SkillGenerator (Apache-2.0, ../assets/A2UI-LICENSE). -->

### Component signatures

• BarChart(title? (static), categories, series, unit? (static), yMin? (static), yMax? (static), showValues? (static), weight? (static))
• Button(child (static), variant? (static), action (static), weight? (static), label?, shape? (static), fill? (static), align? (static), tone? (static), selected?, enabled?, checks? (static))
• Card(child (static), weight? (static), width? (static), padding? (static))
• Cell(child (static), span (static))
• CheckBox(label, value, weight? (static), checks? (static))
• ChoicePicker(label?, variant? (static), options (static), value, displayStyle? (static), filterable? (static), weight? (static), checks? (static))
• Column(children, justify? (static), align? (static), weight? (static), gap? (static), width? (static))
• Divider(axis? (static), weight? (static))
• Grid(children, columns (static), gap? (static), maxWidth? (static), accent? (static))
• Icon(name, weight? (static), label?, variant? (static), tone? (static))
• Image(url, description?, fit? (static), variant? (static), weight? (static))
• LineChart(title? (static), categories, series, unit? (static), yMin? (static), yMax? (static), showValues? (static), weight? (static))
• List(children, direction? (static), align? (static), weight? (static), gap? (static))
• PieChart(title? (static), slices, unit? (static), donut? (static), showPercent? (static), weight? (static))
• Row(children, justify? (static), align? (static), weight? (static), gap? (static), width? (static), narrow? (static))
• Show(when, child (static))
• Slider(label?, min? (static), max (static), value, steps? (static), weight? (static), checks? (static))
• Table(headers (static), rows)
• Tabs(tabs (static), weight? (static))
• Text(text, variant? (static), weight? (static), align? (static), tone? (static), digits? (static))
• TextField(label, value, placeholder?, variant? (static), weight? (static), checks? (static))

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
