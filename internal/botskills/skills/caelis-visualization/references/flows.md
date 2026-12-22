# Flows and timelines

## Explain a decision

For this chat catalog, number up to 12 nodes from 1. Omit `edges` for a
sequence. For branches, supply all links (up to 12) with `from < to`.
Connect every node after the first. Give each branch from the same node
a distinct label and destination. End retries at “Correct and resubmit”.

File body for a branching flow:

```a2ui
root = FlowChart(nodes=["Check weather","Cycle","Take the train"],edges=[{from:1,to:2,label:"Dry"},{from:1,to:3,label:"Rain"}])
```

## Show dated milestones

Use up to 12 events in display order. Use literal text in Timeline and FlowChart.

```text
Please confirm by May 1 so we can plan the route.

<a2ui>
root = Timeline(title="Market trip",events=[{date:"May 1",title:"Confirm riders"},{date:"May 8",title:"Check weather",detail:"Share the route by 8 pm."},{date:"May 9",title:"Meet at the market"}])
</a2ui>
```
