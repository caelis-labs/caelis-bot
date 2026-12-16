# Present results with A2UI

Lead with the takeaway. Keep simple comparisons and short updates in plain text.
Use a card where it saves reading or makes a pattern clear. Prefer `FlowChart`
over Markdown arrows for processes. A frontend prototype can use local controls
to demonstrate a state change. Check [signatures](#catalog-signatures) and
[interactions](#interaction-and-fallback) before guessing.
Desktop and Web display cards as the user scrolls. On Telegram and Weixin,
stay within 12 cards including files and summarize the rest.

## Check and embed a file

For complex cards, prefer a UTF-8 Notebook `.a2ui` file containing only the
Express body. From Notebook, run `node "<skill-assets>/a2ui-check.mjs" "trip.a2ui"`
with Node.js 24+. Fix diagnostics and recheck after every edit. If the check
fails, give the useful result in prose.

After it passes, preview when layout or interaction needs checking. Add
`--preview "new-preview.html"` or open the file in the [offline preview](../assets/a2ui-preview.html).
Try narrow and wide layouts and exercise local controls. Choose companion images
for relative files. Only claim visual verification after viewing the result.

In Caelis and Codex, append the exact returned `fragment` (including `#sha256=`)
to the file path. Put the link in its own paragraph where the card belongs.
Replace the example pin with the checked digest.

```markdown
The market opens at ten.

[Travel plan](trip.a2ui#sha256=…)

Bring a raincoat.
```

The pin allows recovery of that version if the snapshot is missing. Desktop-only
absolute paths outside Notebook require a pin and the unchanged file.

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
The train is fastest. The bus costs least.

<a2ui>
root = Table(headers=["Route","Time","Fare"],rows=[["Train","25 min","$8"],["Bus","45 min","$3"],["Taxi","35 min","$22"],["Ferry","50 min","$6"]])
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
  data, fields and button labels. Keep essential results in prose so the reply
  still makes sense if chat shows only static text or omits a broken card.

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
• Column(children, justify? (static), align? (static), weight? (static), gap? (static), width? (static))
• Divider(axis? (static), weight? (static))
• FlowChart(nodes (static), edges? (static), title? (static))
• Grid(children, columns (static), gap? (static), maxWidth? (static), accent? (static))
• Icon(name, weight? (static), label?, variant? (static), tone? (static))
• Image(url, description?, fit? (static), variant? (static), weight? (static))
• LineChart(title? (static), categories, series?, unit? (static), yMin? (static), yMax? (static), showValues? (static), weight? (static), values?)
• List(children, direction? (static), align? (static), weight? (static), gap? (static))
• PieChart(title? (static), slices, unit? (static), donut? (static), showPercent? (static), weight? (static))
• Row(children, justify? (static), align? (static), weight? (static), gap? (static), width? (static), narrow? (static))
• Show(when, child (static))
• Slider(label?, min? (static), max (static), value, steps? (static), weight? (static), checks? (static))
• Table(headers (static), rows)
• Tabs(tabs (static), weight? (static))
• Text(text, variant? (static), weight? (static), align? (static), tone? (static), digits? (static))
• TextField(label, value, placeholder?, variant? (static), weight? (static), checks? (static))
• Timeline(events (static), title? (static))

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
