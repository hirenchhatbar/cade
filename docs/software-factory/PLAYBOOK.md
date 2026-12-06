# Software factory playbook

This playbook explains how Claude, the main developer and the PM work together on Jira tickets.
Read it before you assign a ticket to Claude or review Claude's work.

## Video

Watch `workflow-explainer.mp4` (24 s) for a quick tour of the build workflow.

## Summary

Claude does the planning and coding. People approve the plan, review the PR and test the result.
The Jira status tells each person what to do next. The assignee tells who must do it.

## Roles

| Role | Does |
|---|---|
| Claude | Writes plans, writes code, raises PRs, posts findings, asks questions. |
| Main developer | Approves or rejects plans, reviews and merges PRs, reviews findings. |
| PM | Assigns tickets, tests in `QAT`, decides what to do when QA fails. |

## Statuses

| Status | Board column | Assignee | Next action |
|---|---|---|---|
| `To Do` | TODO | Claude | Claude writes a plan. |
| `Plan Review` | TODO | Main developer | Developer approves or rejects the plan. |
| `Ready for Dev` | TODO | Claude | Claude builds the PR. |
| `In Progress` | In-progress | Claude | Claude writes code or fixes review comments. |
| `Developer Review` | Developer Review | Main developer | Developer reviews the PR or the findings. |
| `QAT` | QAT | PM | PM tests the change. |
| `Blocked` | Blocked | The person who must answer | Answer the question in the comments. |
| `Done` | Done | — | Nothing. |
| `Cancelled` | — | — | Nothing. |

`To Do`, `Plan Review` and `Ready for Dev` share the TODO column. Use the quick filter below to find plans that wait for you:

```
status = "Plan Review" AND assignee = currentUser()
```

## Ticket types

| Type | Workflow | Diagram |
|---|---|---|
| Story | Build workflow | `jira_factory_workflow.png` |
| Bug | Build workflow. The plan includes the steps to reproduce and the root cause. | `jira_factory_workflow.png` |
| Task | Build workflow. A Task with no user-facing change can skip `QAT`. | `jira_factory_workflow.png` |
| Spike | Investigation workflow | `jira_investigation_workflow.png` |
| Epic | Not for Claude. Claude works on the tickets in the epic. | — |

Until the project has a Spike type, use a Task with the label `investigation`.

## Build workflow (Story, Task, Bug)

![Build workflow](jira_factory_workflow.png)

1. The PM or the main developer assigns the ticket to Claude in `To Do`.
2. Claude writes a plan as a comment. The plan lists the approach and the files to change. It has no code.
3. Claude moves the ticket to `Plan Review` and assigns the main developer.
4. The main developer reviews the plan:
   - **Changes needed:** write the changes in a comment. Move the ticket to `To Do` and assign Claude. Claude starts again at step 2.
   - **Approved:** move the ticket to `Ready for Dev` and assign Claude. Only the main developer can do this.
5. Claude moves the ticket to `In Progress` and writes the code.
6. Claude raises a PR, links it in a comment, moves the ticket to `Developer Review` and assigns the main developer.
7. The main developer reviews the PR:
   - **Changes needed:** comment on the PR. Move the ticket to `In Progress` and assign Claude.
   - **Approved:** merge the PR. Move the ticket to `QAT` and assign the PM.
   - **Approved, Task with no user-facing change:** merge the PR and move the ticket to `Done`.
8. The PM tests the change. See [When QA fails](#when-qa-fails).

## Investigation workflow (Spike)

![Investigation workflow](jira_investigation_workflow.png)

1. The ticket is assigned to Claude in `To Do`.
2. Claude moves it to `In Progress` and investigates. There is no plan step, because the investigation is the work.
3. Claude posts its findings and a recommendation as a comment. It moves the ticket to `Developer Review` and assigns the main developer.
4. The main developer reviews the findings:
   - **Not enough:** write the questions in a comment. Move the ticket to `In Progress` and assign Claude.
   - **Accepted:** create the follow-up Story, Task or Bug tickets. Move the Spike to `Done`.

## When QA fails

The PM chooses the path. If the PM is not sure, they ask the main developer in a comment.

| Finding | Example | Action |
|---|---|---|
| Bug: the code does not match the plan | A button saves the wrong value | Write the steps, expected and actual result in a comment. Move to `In Progress`, assign Claude. Claude raises a new PR. |
| The plan was wrong | The approach cannot handle bulk import | Explain in a comment. Move to `To Do`, assign Claude. Claude writes a new plan. |
| New requirement | "Also add CSV export" | Create a new ticket. Move the current ticket to `Done`. |
| Passes | — | Move to `Done`. |

## When a ticket is blocked

1. Claude writes the question in a comment.
2. Claude moves the ticket to `Blocked` and assigns the person who must answer.
3. That person answers in a comment and moves the ticket back:
   - to `To Do` if there is no approved plan yet.
   - to `Ready for Dev` if the plan is approved.
   - to `In Progress` if the work had started (Spike only).

During `Plan Review`, `Developer Review` or `QAT`, write the question in a comment, move the ticket to `Blocked` and assign the main developer.

## Diagram legend

| Arrow | Meaning |
|---|---|
| Blue | Claude acts. |
| Green | Main developer acts. |
| Orange | PM acts. |
| Red dotted | Blocked path. |
| Dashed | Sent back for rework. |
| Bold | Task skips `QAT`. |

## Rules

- Always assign the person who must act next. Claude only sees tickets assigned to it.
- Write every decision and request in a ticket comment. Claude reads comments, not chat messages.
- Only the main developer approves a plan.
- Link every PR in a ticket comment.

## Open points

Some parts of the flow are not decided yet. See `TODO.md`.

To change the diagrams, edit `jira_factory_workflow.py`. Then run `diagrams jira_factory_workflow.py` in this directory.
