# Present results with A2UI

Use a card without waiting to be asked when it helps the user scan several
records, compare trade-offs, see a trend or choose a next step. Use plain text
for a single fact, a short update or a simple answer. Respect the requested
format. Lead with the conclusion in prose and put the card where its details
belong. Prefer one or two cards. For longer reports, group related results
under short headings. Desktop and Web display cards as the user scrolls.
On Telegram and Weixin, keep the whole reply within 12 cards including files.
Summarize any extra results in text. The file checker validates one card at a time.

Use the [examples](#everyday-examples), [interaction rules](#interaction-and-fallback),
[layout](#compose-the-card), [bindings](#bind-data-and-actions), [file preview](#preview-and-deliver-a-file)
and [signatures](#catalog-signatures) as needed.

## Compact prototypes

Use Toolbar("Review",actions) with a Row of labelled buttons. Switch designs
with Tabs. Pair Setting("Alerts",toggle,"After 6 pm") with a bound CheckBox.
Nest Disclosure("Output",CodeBlock("42"),open=true) for literal details.
Show status with Text("Done","caption",tone="success"). Simulate actions
locally with set. Keep examples clearly separate from real execution.
For a plan use a Column of CheckBoxes, for comparisons use Table, and for
preferences use ChoicePicker plus an explicit submit only when requested.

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

### Explain a decision

Use `FlowChart` for a process. Give it up to 12 short node labels in order.
Omit `edges` for a simple sequence. For branches, list every link (up to 12).
Number nodes from 1, always point forward and connect every node after the
first. Give each outgoing branch a distinct label and destination.

```text
We can still meet at the market if it rains.

<a2ui>
root = FlowChart(nodes=["Check weather","Cycle","Take the train","Meet at market"],edges=[{from:1,to:2,label:"Dry"},{from:1,to:3,label:"Rain"},{from:2,to:4},{from:3,to:4}])
</a2ui>
```

### Show dated milestones

Use `Timeline` for up to 12 events in display order. Supply a date label and
short title for each event. Use literal text in both Timeline and FlowChart.

```text
Please confirm by May 1 so we can plan the route.

<a2ui>
root = Timeline(title="Market trip",events=[{date:"May 1",title:"Confirm riders"},{date:"May 8",title:"Check weather",detail:"Share the route by 8 pm."},{date:"May 9",title:"Meet at the market"}])
</a2ui>
```

### Plot numbers

Use LineChart for trends, BarChart for amounts and PieChart for shares.
Use `values` for a single line or bar series, or `series` for up to six named
series. Match each numeric array to `categories` in length and order. For
13–60 points, put the labels and numbers directly in the chart. Keep units
in `unit`, outside the numbers. Use non-negative pie slices with a positive total.

```text
Daily rides doubled from Monday to Wednesday.

<a2ui>
root = LineChart(title="Rides",categories=["Mon","Tue","Wed"],values=[4,6,8])
</a2ui>
```

```text
The morning route is shorter on both days.

<a2ui>
root = BarChart(categories=["Sat","Sun"],series=[{name:"Morning",values:[4,5]},{name:"Evening",values:[6,8]}],unit="km")
</a2ui>
```

```text
Three of the four riders prefer the lake.

<a2ui>
root = PieChart(slices=[{label:"Lake",value:3},{label:"Park",value:1}],donut=true)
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
- Use grouped bars for related series and `donut=true` for a ring. Grid and Cell support equal columns and spans.

## Bind data and actions

Define one `root` per card. Use straight double quotes, one-line strings,
`name=value` for component arguments and `key:value` inside objects. Use only
listed names. Keep each card within 256 KiB, 40 components including inline
children and five nested calls per branch. Lists, bound arrays and pie slices
allow 12 entries. Only inline line and bar labels and point arrays allow more.
If a card fails, check the indicated field, simplify and recheck. Give the
result in prose if it still fails. Claim visual verification only after viewing it.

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

• BarChart(title? (static), categories, series?, unit? (static), yMin? (static), yMax? (static), showValues? (static), weight? (static), values?)
• Button(child (static), variant? (static), action (static), weight? (static), label?, shape? (static), fill? (static), align? (static), tone? (static), selected?, enabled?, checks? (static))
• Card(child (static), weight? (static), width? (static), padding? (static))
• Cell(child (static), span (static))
• CheckBox(label, value, weight? (static), checks? (static))
• ChoicePicker(label?, variant? (static), options (static), value, displayStyle? (static), filterable? (static), weight? (static), checks? (static))
• CodeBlock(code (static))
• Column(children, justify? (static), align? (static), weight? (static), gap? (static), width? (static))
• Disclosure(title (static), child (static), open? (static))
• Divider(axis? (static), weight? (static))
• FlowChart(nodes (static), edges? (static), title? (static))
• Grid(children, columns (static), gap? (static), maxWidth? (static), accent? (static))
• Icon(name, weight? (static), label?, variant? (static), tone? (static))
• Image(url, description?, fit? (static), variant? (static), weight? (static))
• LineChart(title? (static), categories, series?, unit? (static), yMin? (static), yMax? (static), showValues? (static), weight? (static), values?)
• List(children, direction? (static), align? (static), weight? (static), gap? (static))
• PieChart(title? (static), slices, unit? (static), donut? (static), showPercent? (static), weight? (static))
• Row(children, justify? (static), align? (static), weight? (static), gap? (static), width? (static), narrow? (static))
• Setting(label (static), child (static), description? (static))
• Show(when, child (static))
• Slider(label?, min? (static), max (static), value, steps? (static), weight? (static), checks? (static))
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
