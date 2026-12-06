# Software factory: open points

Deal with these points after the first tickets go through the workflow.

## Add to the diagrams

- [ ] **Cancelled:** show that any status can go to `Cancelled`. The status already exists in Jira.
- [ ] **Human takeover:** add a path that gives the ticket to a developer when Claude fails, or after 3 plan rejections. Agree on the limit with the team now, even before the diagram shows it.
- [ ] **Legend:** explain the arrow colours: blue = Claude, green = developer, orange = PM, red dotted = blocked, dashed = sent back.

## Write as team rules (no status change)

- [ ] **Intake:** decide who assigns a ticket to Claude (PM or main developer), and which tickets qualify.
- [ ] **CI failure or merge conflict:** Claude fixes it in `In Progress`, before developer review.
- [ ] **Questions during review:** in `Plan Review`, `Developer Review` or `QAT`, the developer or the PM asks in a comment and does not move the ticket to `Blocked`.
- [ ] **Task skips QAT:** decide who chooses that a Task has no user-facing change (suggestion: the developer, at PR approval).
- [ ] **After Done:** decide whether release, deploy and rollback are part of the factory.

## Jira setup (needs the PM or a Jira admin)

- [ ] Add the statuses `Plan Review` and `Ready for Dev` (category **To Do**), and put them in the TODO column.
- [ ] Add `Developer Review` and `QAT` (category **In Progress**) if they do not exist.
- [ ] Add the transitions in `jira_factory_workflow.png`. Let only the main developer use **Approve plan**.
- [ ] Add the issue type **Spike** and map it to the investigation workflow (`jira_investigation_workflow.png`). Until then, use a Task with the label `investigation`.
