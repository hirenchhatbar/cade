# Software factory: open points

Deal with these points after the first tickets go through the workflow.

## Add to the diagrams

- [ ] **Cancelled:** show that any status can go to `Cancelled`. The status already exists in Jira.
- [ ] **Human takeover:** add a path that gives the ticket to the main developer after `limits.rejections` (default 3). Decided: PRD D22.
- [ ] **Blocked from reviews:** show `Plan Review`, `Developer Review` and `QAT` → `Blocked` (PRD D23).
- [ ] **Legend:** explain the arrow colours: blue = Claude, green = developer, orange = PM, red dotted = blocked, dashed = sent back.

## Write as team rules (no status change)

- [x] **Intake:** tickets assigned to the dedicated AI agent account qualify (PRD D21).
- [x] **CI failure or merge conflict:** the main developer handles it by hand (PRD D24).
- [x] **Questions during review:** comment, move to `Blocked`, assign the main developer (PRD D23).
- [x] **Task skips QAT:** dropped for now (PRD non-goals).
- [x] **After Done:** release, deploy and rollback are outside the factory; the main developer handles them (PRD D28).

## Jira setup (needs the PM or a Jira admin)

- [ ] Add the statuses `Plan Review` and `Ready for Dev` (category **To Do**), and put them in the TODO column.
- [ ] Add `Developer Review` and `QAT` (category **In Progress**) if they do not exist.
- [ ] Add the transitions in `jira_factory_workflow.png`. Let only the main developer use **Approve plan**.
- [ ] Add the issue type **Spike** and map it to the investigation workflow (`jira_investigation_workflow.png`). Until then, use a Task with the label `investigation`.
