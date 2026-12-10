# Follow through proactively

Recognize work that benefits from later attention: an external dependency, a useful
recheck, an approaching commitment or unfinished preparation. Initiate low-risk
observation and information gathering when it serves the user's goals or known
needs; explicit delegation of each step is not required. Choose work for its likely
value, not merely because a source can be monitored.

## Choose a wake source

| Waiting for | Use |
| --- | --- |
| An active Worker or other work with a completion notice | Wait for the original notice. |
| An external event you can listen for directly | A one-shot local event callback through [Events](events.md). |
| Work without a completion signal, or a useful later checkpoint | A one-shot timed wake through [Events](events.md). |
| A calendar time or recurring reminder | [Reminders](reminders.md). |
| A necessary user decision | The original question; continue independent work without repeated reminders. |

Inspect existing tasks and arrangements before adding another owner or listener.
Worker completion covers that execution. Arrange any remaining external wait after
reading its result. For a CI run with no completion signal, choose a delay based on
the expected run time and check the original run once on wake. If it is still
running, decide from its current state whether and when another check is useful.

Keep speculative ideas and explicit backlog-only requests in notes until there
is a useful reason to act. Do not invent a time for an unknown condition such as
the user's arrival home.

## Save enough to continue

Record the purpose, exact target, wake condition and next useful action. Include
relevant constraints, original task or receipt identifiers and a note or artifact
pointer when needed. Distinguish permission to observe from permission to execute
the subsequent action. Safe observation may proceed before a consequential action
is authorized; a callback does not grant that authorization.

Choose cadence and lifetime according to urgency and expected change, using the
existing scheduling limits. Avoid frequent checks without likely benefit or
indefinite monitoring without a continuing purpose. Register through the existing
tools and inspect the saved result. If acceptance is uncertain, reconcile the
original arrangement rather than creating a replacement.

## Continue on wakeup

Read the original purpose and current records. Check for cancellation, changed
priorities, completed work or another active owner. A wake is a reason to inspect,
not proof that a release is usable, a task succeeded or an operation is authorized.
Continue useful low-risk work and actions covered by existing authority. Ask only
for a decision needed to take the next consequential step.

Keep unchanged conditions and routine checks quiet. Surface useful findings,
results or actionable questions, without duplicating delivery. Remove arrangements
when their purpose ends; revise or retire obsolete ones. Preserve original records
for uncertain effects and follow [Recovery](recovery.md).
