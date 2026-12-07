# PRD: cade software factory

Status: draft, decisions locked on 2026-12-06.

## Summary

cade gets a factory mode. It polls a task tracker, runs headless Claude sessions on the tickets assigned to Claude, and moves each ticket to its next state.
People approve plans, review PRs and test. The workflow itself is configuration, not code.

The team process that this mode automates is in `PLAYBOOK.md`.

## Goals

- Run the plan → approve → build → review → QA flow without manual work for Claude's steps.
- Support any workflow or SDLC through configuration.
- Support any task tracker through connectors (Jira first; Notion and Monday later).
- Give factory sessions the same harness as sessions started from cade.
- Let other tools react to factory events without changes to the core.
- Change nothing in the current cade views and behaviour.

## Non-goals (for now)

- Several Claude accounts or config directories for factory sessions.
- Notion and Monday connectors (later; the interface allows them).
- A Task workflow without QA.
- Running the factory on more than one machine against the same board (the ticket lock is local).
- Project MCP servers (`.mcp.json`) in factory sessions. None are configured today; revisit when one is added.
- Per-repo configuration.
- The factory view in the TUI (`-f, --factory`); `--progress` covers it for now.
- Inbound webhooks from trackers (cade polls).
- Deploy, release and rollback.
- Merging PRs. People merge.

## Decisions

| # | Decision | Reason |
|---|---|---|
| D1 | One global config file: `~/.config/cade/factory.yaml`, next to `config.yaml`. No per-repo config. | One place to look. Version it in a dotfiles repo for config-as-code. |
| D2 | Credentials only as environment variables (`$VAR` in the file). | No secrets in files. `expand()` in `config.go` already resolves `$VAR`. |
| D3 | The workflow is a config-driven state machine (`workflows` in `factory.yaml`). | A new stage or process needs no code change. The core is the same size as a fixed flow. |
| D4 | Connectors are a Go interface. The core uses abstract state names; each connector maps them to its tool's statuses. | Jira, Notion and Monday plug in without core changes. |
| D5 | cade moves tickets and assigns people. Claude only does the work of a step (plan, code, findings). | Transitions stay deterministic and testable. |
| D6 | cade enforces `approvers` itself, from the tracker's change history. | Notion and Monday have no workflow conditions. |
| D7 | Factory sessions run headless (`claude -p`) in the background. | Clean exit, result and cost per session. No human needed to start them. |
| D8 | Sessions start through `account.cmd()` (`config.go`) in the worktree, with the account from `config.yaml`. | Same harness as interactive sessions: CLAUDE.md, rules, skills, hooks, plugins. |
| D9 | One git worktree and one branch per ticket, so sessions run in parallel. | Isolation between tickets. Plan rework and PR fixes reuse the same branch. |
| D10 | Branch name: `<prefix>/<KEY>`, prefix per issue type (Story `feat/`, Bug `bug/`, Task `chore/`). Spikes get no branch. | Standard naming. Jira links branches by the uppercase key. |
| D11 | Worktrees live inside the repo, at `<repo>/.worktrees/<KEY>`, and `.worktrees/` is gitignored. | `claude-firejail.sh` picks the Claude config dir from `$PWD`; a path inside the repo keeps that routing correct with no wrapper change. |
| D12 | State persists in a JSON file, `~/.config/cade/factory-state.json`, written by one goroutine. SQLite only when history queries are needed. | Same pattern as `projects.json` and `state.json`. Keeps the static `CGO_ENABLED=0` build. |
| D13 | Post-session actions are hooks on factory events: `command` (event JSON on stdin) or `http` (event JSON as POST body). A failing hook is logged and never changes a ticket. | Decoupled: the core does not know the handlers. |
| D14 | The factory view (`-f, --factory`) comes later. Until then, `-p, --progress` (D40) shows progress. | The simplest useful view first. The current views stay as they are. |
| D15 | Factory code lives in its own files. It reuses `account.cmd()`, the `pane` interface and toasts, and does not copy them. | Single source of truth; small changes to existing files. |
| D16 | The state machine is plain Go: a lookup of `workflows[name][state]` on the parsed YAML. No state machine package (`looplab/fsm`, `qmuntal/stateless`). | The tracker holds the state and people make most transitions, so an in-memory FSM would only duplicate it. No new dependency for a few lines. |
| D17 | Sessions run through the account `command` (`claude-firejail.sh`: firejail plus `--dangerously-skip-permissions`). The factory adds no permission flags. | firejail is the safety boundary, the same as for interactive sessions. |
| D18 | The build session opens the PR with `gh` (`$GH_TOKEN`), or the MR with `glab` (`$GITLAB_TOKEN`) when `origin` is on GitLab. cade finds the link the same way. The sandbox gives the session the token and push access. | One standard tool per forge; the credential stays an environment variable. |
| D42 | Several projects may share one tracker project key when each sets a different `label`; cade only polls tickets with that label. | One Jira project can cover several repos (for example api and ui). |
| D19 | The factory runs inside `cade --serve`, outside the sandbox. | It is already the long-running process that hosts sessions. |
| D20 | cade removes the factory's credentials (connector tokens, hook URLs) from the session environment. `GH_TOKEN` stays. | The agent must not see tracker credentials. |
| D21 | Intake: a ticket qualifies when it is assigned to the dedicated AI agent account in the tracker. | One clear rule; whoever assigns decides. |
| D22 | After `limits.rejections` (configurable, default 3) a ticket is assigned to the main developer. | Stops endless plan loops. |
| D23 | Questions, in any state including reviews, go in a comment; the ticket moves to `Blocked`, assigned to the main developer. | One place to find every open question. |
| D24 | CI failures and merge conflicts are handled by the main developer, by hand. | No automatic re-runs of build sessions. |
| D25 | When QA finds a bug after the merge, the fix reuses the same branch name, created again from `origin/<baseBranch>`. | One branch name per ticket. |
| D26 | Worktrees are removed by hand. | No automatic cleanup to get wrong. |
| D27 | `factory.yaml` settings get their own tab in the `,` settings dialog. | Settings stay editable in cade, apart from `config.yaml` settings. |
| D28 | Release, deploy and `Cancelled` tickets need no action from cade. The main developer handles them. | Out of the factory's scope. |
| D29 | Step prompts are global: one prompt per step, for all projects. Repo-specific knowledge comes from the repo's `CLAUDE.md`, rules and skills. | No per-repo config; the repo already describes itself. |
| D30 | A failed session is retried once, only for temporary failures (API, proxy or network error, crash). The retry resumes the same session in the same worktree. A question, a timeout or a reported failure goes to `Blocked` at once. | Survives outages without paying twice for real failures. |
| D31 | One lock per ticket: at most one Claude session works on a ticket at a time. See "Ticket lock". | No two sessions edit the same branch. |
| D32 | `cade -c, --check [project]` validates `config.yaml` and `factory.yaml`, then the setup of one project or all projects, offline. `-o, --online` adds the checks that call the tracker, GitHub and the Claude proxy. See "Setup check". | One command answers "is everything set up correctly". It extends the existing `--check`, so no new switch. |
| D33 | Every Claude step runs in the ticket's worktree, never in the main checkout. The first Claude step creates the worktree; later steps reuse it. A Spike's worktree is a detached `origin/<baseBranch>` with no branch. | Sessions run with `--dangerously-skip-permissions`; the main checkout is the developer's own working copy. |
| D34 | Every step prompt ends with a fixed result block (see "Result contract"). cade reads it to choose the next state. | D23 and D30 need cade to tell done, question and failure apart. |
| D35 | The input of a step is the ticket's description plus all its comments. | A plan rework needs the developer's feedback; the build step needs the approved plan. |
| D36 | The factory has an on/off switch (`enabled` in `factory.yaml`), shown in the settings tab and by `--progress`. A systemd user unit for `cade --serve` is optional. | `cade --serve` only runs after cade starts; the switch lets the developer pause the factory. |
| D37 | The settings tab (D27) shows `enabled`, `poll.interval`, `poll.concurrency`, `limits.rejections` and `limits.sessionTimeout`. Connectors, workflows and projects are edited in the file. | Those sections are too complex for a dialog. |
| D38 | A QA fix after a merge reuses the ticket's worktree if it still exists; otherwise cade creates it again from `origin/<baseBranch>`. If the old remote branch still exists, the ticket goes to `Blocked`. | Manual worktree removal (D26) leaves both cases possible. |
| D39 | A rejection is a ticket that returns from a `human` state to the same Claude step. | Makes `limits.rejections` countable. |
| D40 | `cade -p, --progress [project]` prints the factory's state once and exits: one line per ticket, with its state, step, session status, age, attempt and last activity. It reads `factory-state.json` and the session logs, not the socket, so it also works when `cade --serve` is down. Exit code 0. For a live display: `watch -n 5 cade --progress`. | The simplest progress view; no server change. |
| D41 | Each session runs with `--output-format stream-json`, and cade writes the stream to `~/.cache/cade/factory/<KEY>.log`. | Gives `--progress` its last activity, and keeps a record of each run. |

## Architecture

```mermaid
flowchart LR
    T[(Tracker<br/>Jira / Notion / Monday)] <-->|connector interface| C[Factory core<br/>state machine]
    C -->|create| W[Worktree + branch]
    C -->|account.cmd, claude -p| S[Headless Claude session]
    S -->|result| C
    C -->|read/write| ST[(factory-state.json)]
    C -->|events| H[Hooks: command / http]
    S -->|stream-json| L[(Session logs<br/>~/.cache/cade/factory)]
    P[cade --progress] -->|reads| ST
    P -->|last line| L
```

### Main loop

1. If `enabled` is false, do nothing. Otherwise poll each project: tickets assigned to the `claude` role in a state where the workflow says `claude: <step>`.
2. Skip a ticket that holds a lock (see "Ticket lock").
3. If the ticket returned to this step from a `human` state, count a rejection (D39). Past `limits.rejections`, assign the main developer (the `developer` role) with a comment, and stop.
4. At the first Claude step, create the ticket's worktree and branch, then run the project's `setup` commands. Later steps reuse the worktree.
5. Run the step's session headless in the worktree. Its input is the step's prompt, the ticket's description and all its comments.
6. Read the result block (see "Result contract"):
   - `done`: post the output (comment or PR link), move the ticket to `then`, and assign `assign`.
   - `question`: post the question as a comment, move the ticket to `blocked`, and assign the main developer.
   - `failed`, a timeout, or no result block: post the summary, move the ticket to `blocked`, and assign the main developer.
   - A temporary failure (API, proxy or network error, crash): retry once by resuming the session, then treat it as `failed`.
7. Record the result in the state file. Send the event to the hooks.

States marked `human: <role>` are only watched. cade acts again when a person moves the ticket into a Claude state. When `approvers` is set, cade first checks who made the move.

### Result contract

Every step prompt tells Claude to end its final answer with this block:

```json
{"status": "done", "summary": "Plan posted: 3 files to change."}
```

| `status` | Meaning |
|---|---|
| `done` | The step's output is complete. |
| `question` | Claude needs an answer; `summary` holds the question. |
| `failed` | Claude could not complete the step; `summary` says why. |

### Connector interface (sketch)

```go
type tracker interface {
	Poll(ctx context.Context, states []string, assignee string) ([]ticket, error)
	Move(ctx context.Context, t ticket, state string) error
	Assign(ctx context.Context, t ticket, role string) error
	Comment(ctx context.Context, t ticket, body string) error
	MovedBy(ctx context.Context, t ticket, state string) (user string, err error)
}
```

### Persisted state

Only what the tools cannot give back:

- ticket → session ids per step
- rejection count
- worktree path, branch, PR URL
- last ticket change already handled

### Hook events

| Event | When |
|---|---|
| `session.finished` | A step's session ended with success |
| `session.failed` | A step's session failed or timed out |
| `ticket.moved` | cade moved a ticket |
| `pr.opened` | A build step opened a PR |

### Session harness

A headless session in the worktree loads:

- **From `CLAUDE_CONFIG_DIR`:** the user `CLAUDE.md`, skills, plugins and hooks.
- **From the repo:** `CLAUDE.md` and its `@` imports (rules), `.claude/skills/`, `.claude/agents/` and `.claude/settings.json`.

It does not get gitignored local files: `.env`, `CLAUDE.local.md`, `.claude/settings.local.json`, or generated output such as `graphify-out/`. The project's `setup` commands must provide what the sessions need.

Claude's auto-memory is keyed by path, so each worktree starts with empty memory.

### Worktrees

- cade creates each worktree from `origin/<baseBranch>` after `git fetch`. The main checkout stays on `baseBranch`.
- cade removes a worktree with `git worktree remove` and `git worktree prune`, never with `rm -rf`.
- Git writes commits to the main repo's `.git/` (`git rev-parse --git-common-dir`). A sandbox that only allows writes to `$PWD` must also allow that directory.
- Each worktree needs its own `setup`: gitignored files (`.env`, dependencies, generated files) are not copied.
- Parallel tickets must not share runtime resources: use a unique `COMPOSE_PROJECT_NAME` per ticket and no fixed host ports.
- Tools that ignore `.gitignore` (some test runners, linters, Docker build contexts) must skip `.worktrees/`.

### Ticket lock

- The lock key is `<connector>/<ticket key>`, for example `jira-mmp/MMP-101`.
- cade takes the lock before a session starts and holds it through a retry. It releases the lock when the step ends, with success or failure.
- In memory, the lock is a map under a mutex in `cade --serve`. Only one server runs per user: the socket check in `serve()` refuses a second one.
- The lock is also written to `factory-state.json` with the session id and process id. On start, cade drops a lock whose process no longer runs, and the ticket is picked up again.
- A ticket that is locked is skipped by the poll, not queued.
- `git worktree add` refuses a branch that is already checked out, which is a second guard for build steps.

### Progress

```
$ cade --progress
factory: on · 2/2 sessions running · next poll in 42s

PROJECT  TICKET   STATE        STEP   SESSION    AGE  ATTEMPT  LAST ACTIVITY
mmp      MMP-101  ready        build  running    12m  1        Running make test
mmp      MMP-104  todo         plan   running     3m  1        Reading src/auth/login.go
mmp      MMP-099  plan_review  —      done        1h  1        Plan posted: 3 files to change.
mmp      MMP-097  blocked      build  failed      2h  2        Tests fail in pkg/export
```

When `cade --serve` is down, the first line says `factory: stopped` and the table shows the last known state.

### Setup check

`cade -c, --check [-o, --online] [project]` checks everything, or one project. Without `--online` it makes no network calls, so it stays fast and works offline. It prints one line per check with ok or the problem, and exits 1 if any check fails. It never prints a secret value, only "set" or "missing".

| Level | Checks |
|---|---|
| Files | `config.yaml` and `factory.yaml` parse strictly; no unknown keys. |
| Environment | Every `$VAR` in `factory.yaml` is set and not empty, plus `GH_TOKEN`. |
| Workflow | Every workflow state maps to a connector state; every `then`, `assign`, `human` and `approvers` names a known state or role; every `claude:` step exists; every prompt file exists. |
| Project | `repo` exists and is a git repo; `baseBranch` exists on `origin`; `.worktrees/` is gitignored; the account command is on `PATH`. |
| Connector (`--online`) | The credentials log in; the project key exists; every mapped status exists on the board; every role user exists, including the AI agent account. |
| GitHub (`--online`) | `GH_TOKEN` is valid and has push permission on the repo's remote. It reads the permission from the API and never pushes. |
| Claude (`--online`) | `ANTHROPIC_BASE_URL`, when set, answers. |

## Sample configuration

```yaml
# ~/.config/cade/factory.yaml — software factory (cade --check, cade --progress)

enabled: true            # on/off switch for the whole factory

poll:
  interval: 60s
  concurrency: 2

limits:
  rejections: 3          # same ticket sent back this often -> assign developer
  sessionTimeout: 45m

worktrees:
  dir: .worktrees        # inside each repo: <repo>/.worktrees/<KEY>; must be gitignored

connectors:
  jira-mmp:
    type: jira
    baseUrl: $JIRA_BASE_URL
    email: $JIRA_EMAIL
    token: $JIRA_API_TOKEN
    users:                       # role -> tool user
      claude: $JIRA_CLAUDE_ACCOUNT_ID
      developer: $JIRA_DEV_ACCOUNT_ID
      pm: $JIRA_PM_ACCOUNT_ID
    states:                      # workflow state -> tool status
      todo: To Do
      plan_review: Plan Review
      ready: Ready for Dev
      in_progress: In Progress
      review: Developer Review
      qa: QAT
      blocked: Blocked
      done: Done

# Workflows: one entry per state Claude or a person owns.
#   claude: <step>  cade runs the step's session, then moves to `then` and assigns `assign`
#   human: <role>   cade waits; `approvers` limits who may move the ticket on
workflows:
  build:
    todo:        { claude: plan,  then: plan_review, assign: developer }
    plan_review: { human: developer, approvers: [developer] }
    ready:       { claude: build, then: review, assign: developer }
    review:      { human: developer }
    qa:          { human: pm }
  investigation:
    todo:        { claude: investigate, then: review, assign: developer }
    review:      { human: developer }

# Steps: what each Claude session does.
steps:
  plan:        { prompt: ~/.config/cade/prompts/plan.md, output: comment }
  build:       { prompt: ~/.config/cade/prompts/build.md, output: pr }
  investigate: { prompt: ~/.config/cade/prompts/investigate.md, output: comment }

projects:
  mmp:
    connector: jira-mmp
    key: MMP
    repo: ~/code/mmp
    baseBranch: main
    types:                       # issue type -> workflow, branch name
      Story: { workflow: build, branch: "feat/{key}" }
      Bug:   { workflow: build, branch: "bug/{key}" }
      Task:  { workflow: build, branch: "chore/{key}" }
      Spike: { workflow: investigation }
    setup:
      - cp {repo}/.env {worktree}/.env
      - make install

hooks:
  session.finished: [{ command: ~/.config/cade/hooks/notify.sh }]
  session.failed:   [{ http: $SLACK_WEBHOOK_URL }]
  ticket.moved: []
  pr.opened: []
```

Environment variables:

```sh
export JIRA_BASE_URL=https://<site>.atlassian.net
export JIRA_EMAIL=claude-bot@example.com
export JIRA_API_TOKEN=...
export JIRA_CLAUDE_ACCOUNT_ID=...
export JIRA_DEV_ACCOUNT_ID=...
export JIRA_PM_ACCOUNT_ID=...
export SLACK_WEBHOOK_URL=...
export GH_TOKEN=...            # used by the build session to push and open PRs
```

Config rules:

- `$VAR` is an environment variable. `{key}`, `{repo}` and `{worktree}` are filled in per ticket by cade.
- Parse strictly, like `config.yaml` (`KnownFields(true)`), and check the file with `cade --check`.
- A failed session or an open question always goes to `blocked`; workflows do not list it per state.
- The worktree and branch are created at a ticket's first Claude step (D33); workflows do not mark it.
- `label` (optional) limits a project to tickets with that label. Projects that share a `key` must each set a different one (D42).

## Open questions

1. Jira setup by the PM: statuses, Spike issue type, AI agent account (agreed, not done yet).
