# Directory structure

```
.
├── cmd/cade/            # the app: one `main` package, tests beside each file
│   ├── main.go          # startup, event loop, layout, Claude pane
│   ├── config.go        # config.yaml (read, check, saveConfig) and Claude accounts
│   ├── serve.go         # session server (`cade --serve`): Claude sessions outlive cade; socket protocol; starts the factory
│   ├── factory_config.go   # factory.yaml (read, offline check), tracker interface, ticket
│   ├── factory.go          # software factory main loop: poll, ticket lock, worktree, headless session, hooks, factory-state.json
│   ├── factory_progress.go # `--progress` and `--check` (offline and `--online`)
│   ├── jira.go             # Jira connector (tracker interface)
│   ├── remote.go        # pane interface and remoteTerm: a session the server runs, drawn from its frames
│   ├── keys.go          # key bindings: single source for handling, hints and help dialog
│   ├── tree.go          # sidebar model: projects, sessions, cursor, scroll
│   ├── projects.go      # project list, titles, starred sessions
│   ├── sessions.go      # Claude session files: read, list, delete
│   ├── diff.go          # F3 overlay: git diff of a project
│   ├── fuzzy.go         # fuzzy filter for search
│   ├── theme.go         # themes and palettes
│   ├── toast.go         # toast messages
│   └── draw.go          # drawing helpers
├── third_party/vaxis/   # vendored fork of go.rockorager.dev/vaxis (TUI library), wired in by `replace` in go.mod
├── docs/                # project documentation
│   └── software-factory/ # Jira workflow for Claude-built tickets: PRD.md factory-mode design, PLAYBOOK.md onboarding guide, TODO.md open points, flowchart PNGs and their `diagrams` script, workflow-explainer.mp4 video, video/ its Hyperframes source
├── .claude/rules/       # rules imported by CLAUDE.md
├── Makefile             # every command runs through a target; `make help` lists them
├── Dockerfile           # dev and production images
├── compose.yaml         # dockerised dev environment
├── go.mod, go.sum       # Go module `cade`
└── bin/                 # build output (git-ignored)
```
