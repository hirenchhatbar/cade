# Brag Plan: Software Factory Workflow

## What is this?
A Jira workflow where Claude plans and builds tickets, and people approve, review and test. Source: `docs/software-factory/PLAYBOOK.md` and the two diagrams.

## The angle
Onboarding explainer: follow one ticket across the board, from plan to Done. The status tells you what happens next; the assignee tells you who does it.

## Hook (0-3s)
"Claude does the work. People make the calls." Big type, the two role colours.

## Key moments
- One ticket card moves inside the TODO column: `To Do` → `Plan Review` → `Ready for Dev`. A plan comment appears.
- "Approve plan" — only the main developer (green lock badge).
- Card travels `In Progress` → `Developer Review` (PR linked) → `QAT` → `Done`.
- QA fails: bug → `In Progress`; plan wrong → `To Do`.

## Outro
"One rule: always assign the next person." + `docs/software-factory/PLAYBOOK.md`.

## User flow worth showing
Ticket assigned to Claude → plan approved by developer → PR reviewed and tested → Done.

## Tone
- Preset: polished
- Creative direction: calm onboarding explainer, a Jira board that explains itself
- Interpretation: few scenes, steady holds, clean slides; the board is the hero.

## Format: landscape — 1920x1080
## Duration: ~24s (scene lengths flex to the voice-over)

## Visual identity (from the diagrams)
- Background: #F4F5F7 (board grey), cards #FFFFFF
- Text: #172B4D
- Claude: #2F5BD3 (royal blue, darkened for contrast)
- Developer: #1F7A3A (dark green)
- PM: #B35900 (dark orange)
- Blocked: #B22222
- Display font: Outfit 700; status/IDs: IBM Plex Mono
- Strongest visual element: the Jira board with one moving ticket card

## Share copy (draft)
How our software factory works: Claude plans and builds, the developer approves and reviews, the PM tests.

## Audio direction
- Role: voice-over only (user choice). No music, no SFX.

## Voiceover script
1. Hook: "This is our software factory."
2. Plan: "Claude takes a ticket, writes a plan, and sends it to the developer."
3. Approve: "Only the developer can approve it."
4. Build: "Claude builds it and raises a PR. The developer reviews. The PM tests."
5. QA fails: "A bug goes back to In Progress. A wrong plan goes back to To Do."
6. Outro: "One rule: always assign the next person."

## Storyboard

### Scene 1 — Hook — ~3s
"Claude does the work." (blue) / "People make the calls." (green). Title per word blur-in.
Transition: soft slide → board.

### Scene 2 — Plan — ~5s
Board with columns TODO | In-progress | Developer Review | QAT | Done. Ticket card "MMP-101 Add CSV import" (fictional) with status chip `To Do`, avatar "Claude". A plan comment slides out: "Plan: parse CSV, validate rows, 3 files". Chip flips to `Plan Review`, avatar → "Dev".
Sequential/interaction: yes — chip changes, comment appears.

### Scene 3 — Approve — ~3s
"Approve plan" button pressed (cursor). Badge "Only the main developer". Chip → `Ready for Dev`, avatar → Claude.

### Scene 4 — Build — ~6s
Card slides column to column: `In Progress` → `Developer Review` (chip "PR #87") → `QAT` (avatar PM) → `Done` (check).
Sequential/interaction: yes — card moves 4 times, each hold ≥ 0.8s.

### Scene 5 — QA fails — ~5s
Two return arrows from QAT: "bug → In Progress", "plan wrong → To Do".

### Scene 6 — Outro — ~3s
"Always assign the next person." + path `docs/software-factory/PLAYBOOK.md`. Hold 2s.
