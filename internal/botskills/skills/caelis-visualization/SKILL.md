---
name: caelis-visualization
description: Help people understand how something works, compare alternatives, explore changing parameters or try a prototype in Caelis Bot. Use A2UI Express for in-chat visuals and hand off complex interactions as standalone HTML with a screenshot. Skip this guide for everyday Notebook examples.
---

# Choose a visual that helps

Use a visual proactively when it makes the answer easier to understand or try. Respect the requested format. Start with the key insight or what to try. Keep the prose short and avoid repeating the visual.

Use Markdown for a short answer. For everyday Bot cards, copy Table, Status, Metrics or Details from the Notebook rules. For richer in-chat A2UI, read only what fits the question.

- **How does it work?** Show the steps, branches or timeline in [flows](references/flows.md). Label the decision that changes the outcome.
- **What differs?** Align like units and time periods. Use [charts](references/charts.md) to reveal a trend, ranking or share.
- **What if I change this?** Start with a realistic default. Put the changing result beside its control. Use [interactions](references/interactions.md) for local experiments, practice, forms and small prototypes.
- **Can I try it?** For complex interactions, simulations or a full frontend, deliver a [standalone HTML prototype](references/browser.md) with a real screenshot. Codex `visualize` creates HTML for the browser. Bot renders only A2UI in chat.

Consult the [Express catalog](references/a2ui-chat.md) for signatures, layout and bindings. Follow its checker and pinned-link steps for branching flows and advanced A2UI interactions. Resolve `<skill-assets>` to this Skill's `assets` directory.

Use verified data and identify illustrative assumptions. A simulated action grants no approval and proves no outcome. Telegram and Weixin present static text and support up to 12 cards per reply including files.
