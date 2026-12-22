# Interactive cards

## Local practice

Use Quiz([{prompt:"Prime numbers?",options:["2","3","4"],multiple:true,answer:["2","3"],explanation:"4 is divisible by 2."}]).
Give 1–12 questions. Omit multiple for single choice, including true/false.
Use exact option labels. Omit options for a typed answer, listing accepted
spellings in answer (trimmed, case sensitive). Keys are visible in source.
Use Flashcard("Front","Back") for recall. For free responses pair a separate
TextField with an explicit submit Button asking for feedback on that question.
Never submit local scores or imply grading has happened. In text channels
include the question in prose when asking for a reply.

## Compact prototypes

Use Toolbar("Review",actions) with a Row of labelled buttons. Switch designs
with Tabs. Pair Setting("Alerts",toggle,"After 6 pm") with a bound CheckBox.
Nest Disclosure("Output",CodeBlock("42"),open=true) for literal details.
Show status with Text("Done","caption",tone="success"). Simulate actions
locally with set. Keep examples clearly separate from real execution.
For a plan use a Column of CheckBoxes, for comparisons use Table, and for
preferences use ChoicePicker plus an explicit submit only when requested.

## Prototype a local control

Chat `compare` takes `op` first or by name (`eq`, `ne`, `lt`, `le`, `gt`, `ge`).
A Button already displays its Text child. List that child separately only
to show it again. File body:

```a2ui
$/selected = "train"
root = Column([pick,Show(compare("eq",$/selected,"bike"),Text("Bring a helmet"))])
pick = Button(Text("Cycle"),action=Event("set",{"/selected":"bike"}))
```

## Ask for a preference

```text
Choose below or reply with “walking” or “cycling”.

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
