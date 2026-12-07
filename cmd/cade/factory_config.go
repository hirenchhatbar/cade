package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// factoryConfig is factory.yaml: the software factory (docs/software-factory/PRD.md).
// Values may use ~ and $VAR; {key}, {repo} and {worktree} are filled in per ticket.
type factoryConfig struct {
	Enabled bool `yaml:"enabled"` // on/off switch for the whole factory
	Poll    struct {
		Interval    time.Duration `yaml:"interval"`    // Default: 60s
		Concurrency int           `yaml:"concurrency"` // sessions at once, all projects. Default: 2
	} `yaml:"poll"`
	Limits struct {
		Rejections     int           `yaml:"rejections"`     // returns to the same Claude step before the developer takes over. Default: 3
		SessionTimeout time.Duration `yaml:"sessionTimeout"` // Default: 45m
	} `yaml:"limits"`
	Worktrees struct {
		Dir string `yaml:"dir"` // inside each repo, gitignored. Default: .worktrees
	} `yaml:"worktrees"`
	Connectors map[string]connectorConfig      `yaml:"connectors"`
	Workflows  map[string]map[string]stateRule `yaml:"workflows"`
	Steps      map[string]stepConfig           `yaml:"steps"`
	Projects   map[string]factoryProject       `yaml:"projects"`
	Hooks      map[string][]hookConfig         `yaml:"hooks"`
}

// connectorConfig is one tracker login. States maps workflow state -> tool
// status, Users maps role -> tool user (the claude role is the AI agent account).
type connectorConfig struct {
	Type    string            `yaml:"type"` // see connectorTypes
	BaseURL string            `yaml:"baseUrl"`
	Email   string            `yaml:"email"`
	Token   string            `yaml:"token"`
	Users   map[string]string `yaml:"users"`
	States  map[string]string `yaml:"states"`
}

// stateRule is what happens to a ticket in one workflow state: Claude runs
// Step and moves it to Then, assigned to Assign; or Human waits, and Approvers
// limits who may move the ticket on.
type stateRule struct {
	Claude    string   `yaml:"claude"`
	Then      string   `yaml:"then"`
	Assign    string   `yaml:"assign"`
	Human     string   `yaml:"human"`
	Approvers []string `yaml:"approvers"`
}

type stepConfig struct {
	Prompt string `yaml:"prompt"` // file
	Output string `yaml:"output"` // comment or pr
}

type factoryProject struct {
	Connector  string               `yaml:"connector"`
	Key        string               `yaml:"key"`   // tracker project key
	Label      string               `yaml:"label"` // only tickets with this label; needed when projects share a key
	Repo       string               `yaml:"repo"`
	BaseBranch string               `yaml:"baseBranch"`
	Types      map[string]issueType `yaml:"types"` // issue type -> workflow, branch
	Setup      []string             `yaml:"setup"` // sh commands, run in a new worktree
}

type issueType struct {
	Workflow string `yaml:"workflow"`
	Branch   string `yaml:"branch"` // "" = no branch: a detached worktree (Spike)
}

// hookConfig runs on a factory event: Command gets the event JSON on stdin, HTTP gets it as POST body.
type hookConfig struct {
	Command string `yaml:"command"`
	HTTP    string `yaml:"http"`
}

const (
	blockedState = "blocked"   // where questions and failures go; every connector maps it
	claudeRole   = "claude"    // the AI agent account: tickets assigned to it qualify (D21)
	devRole      = "developer" // the main developer: takes over blocked tickets
)

var (
	connectorTypes = []string{"jira"}
	stepOutputs    = []string{"comment", "pr"}
	factoryEvents  = []string{"session.finished", "session.failed", "ticket.moved", "pr.opened"}
)

// ticket is one tracker issue, its status mapped back to a workflow state.
type ticket struct {
	Key         string
	Type        string // issue type, a key of factoryProject.Types
	State       string // workflow state; "" when the status is not mapped
	Summary     string
	Description string
	Comments    []string // oldest first, each with its author and time
}

// tracker is a connector: one task tracker. The core only uses workflow
// state and role names; the connector maps them to its tool (D4).
type tracker interface {
	// Poll lists the project's tickets in states, assigned to role, with label when it is set.
	Poll(ctx context.Context, project, label string, states []string, role string) ([]ticket, error)
	Move(ctx context.Context, t ticket, state string) error
	Assign(ctx context.Context, t ticket, role string) error
	Comment(ctx context.Context, t ticket, body string) error
	// MovedBy is the role of who last moved t into state; "" when no role matches.
	MovedBy(ctx context.Context, t ticket, state string) (role string, err error)
	// Check lists what is wrong with the connector's setup for project (--check --online).
	Check(ctx context.Context, project string) []string
}

// newTracker makes the connector named by c.Type.
func newTracker(c connectorConfig, home string) (tracker, error) {
	switch c.Type {
	case "jira":
		return newJira(c, home), nil
	}
	return nil, fmt.Errorf("unknown connector type %q", c.Type)
}

func factoryPath() string { return filepath.Join(filepath.Dir(projectsPath()), "factory.yaml") }

// factoryDefaults fills in what factory.yaml leaves out.
func (f *factoryConfig) defaults() {
	if f.Poll.Interval <= 0 {
		f.Poll.Interval = time.Minute
	}
	if f.Poll.Concurrency <= 0 {
		f.Poll.Concurrency = 2
	}
	if f.Limits.Rejections <= 0 {
		f.Limits.Rejections = 3
	}
	if f.Limits.SessionTimeout <= 0 {
		f.Limits.SessionTimeout = 45 * time.Minute
	}
	if f.Worktrees.Dir == "" {
		f.Worktrees.Dir = ".worktrees"
	}
}

// parseFactory reads factory.yaml strictly; a missing file means a factory
// that is off. issues are unknown keys; err a file cade cannot read at all.
func parseFactory(path string) (f factoryConfig, issues []string, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		f.defaults()
		return f, nil, nil
	}
	if err != nil {
		return f, nil, err
	}
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	var te *yaml.TypeError
	if err := dec.Decode(&f); errors.As(err, &te) {
		issues = append(issues, te.Errors...)
	} else if err != nil && err != io.EOF {
		return f, nil, err
	}
	f.defaults()
	return f, issues, nil
}

var envRef = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?`)

// factoryVars lists the $VAR names factory.yaml uses, sorted: its credentials,
// kept out of session environments (D20) and checked by --check.
func factoryVars(path string) []string {
	b, _ := os.ReadFile(path)
	set := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i] // a comment is no credential
		}
		for _, m := range envRef.FindAllStringSubmatch(line, -1) {
			set[m[1]] = true
		}
	}
	delete(set, "PWD")
	return slices.Sorted(maps.Keys(set))
}

// checkFactory lists every problem of factory.yaml that needs no network,
// for project only when it is set. Each line is "<what>: <problem>".
func checkFactory(f factoryConfig, path, home string, cfg config, project string) (issues []string) {
	add := func(format string, a ...any) { issues = append(issues, fmt.Sprintf(format, a...)) }
	for _, v := range factoryVars(path) {
		if os.Getenv(v) == "" {
			add("env %s: missing", v)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Connectors)) {
		c := f.Connectors[name]
		if !slices.Contains(connectorTypes, c.Type) {
			add("connectors.%s.type: %q is not one of %s", name, c.Type, strings.Join(connectorTypes, ", "))
		}
		for _, r := range []string{claudeRole, devRole} {
			if _, ok := c.Users[r]; !ok {
				add("connectors.%s.users: no %s role", name, r)
			}
		}
		if _, ok := c.States[blockedState]; !ok {
			add("connectors.%s.states: no %s state", name, blockedState)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Steps)) {
		s := f.Steps[name]
		if !slices.Contains(stepOutputs, s.Output) {
			add("steps.%s.output: %q is not one of %s", name, s.Output, strings.Join(stepOutputs, ", "))
		}
		if p := expand(s.Prompt, home, ""); !isFile(p) {
			add("steps.%s.prompt: %s not found", name, p)
		}
	}
	for _, ev := range slices.Sorted(maps.Keys(f.Hooks)) {
		if !slices.Contains(factoryEvents, ev) {
			add("hooks.%s: unknown event, not one of %s", ev, strings.Join(factoryEvents, ", "))
		}
		for i, h := range f.Hooks[ev] {
			if (h.Command == "") == (h.HTTP == "") {
				add("hooks.%s[%d]: set one of command or http", ev, i)
			}
		}
	}
	shared := map[string][]string{} // connector/key -> projects; they must split tickets by label
	for _, name := range slices.Sorted(maps.Keys(f.Projects)) {
		p := f.Projects[name]
		shared[p.Connector+"/"+p.Key] = append(shared[p.Connector+"/"+p.Key], name)
		if project != "" && name != project {
			continue
		}
		issues = append(issues, f.checkProject(name, home, cfg)...)
	}
	for _, names := range shared {
		labels := map[string]bool{}
		for _, n := range names {
			labels[f.Projects[n].Label] = true
		}
		if len(names) > 1 && (labels[""] || len(labels) < len(names)) {
			add("projects %s share key %s: give each a different label", strings.Join(names, ", "), f.Projects[names[0]].Key)
		}
	}
	if project != "" {
		if _, ok := f.Projects[project]; !ok {
			add("projects.%s: no such project", project)
		}
	}
	return issues
}

// checkProject checks one project's workflows against its connector, and its repo.
func (f factoryConfig) checkProject(name, home string, cfg config) (issues []string) {
	add := func(format string, a ...any) {
		issues = append(issues, fmt.Sprintf("projects.%s: ", name)+fmt.Sprintf(format, a...))
	}
	p := f.Projects[name]
	c, ok := f.Connectors[p.Connector]
	if !ok {
		add("connector %q not found", p.Connector)
	}
	if p.Key == "" {
		add("key not set")
	}
	for _, tn := range slices.Sorted(maps.Keys(p.Types)) {
		wn := p.Types[tn].Workflow
		wf, ok := f.Workflows[wn]
		if !ok {
			add("types.%s: workflow %q not found", tn, wn)
			continue
		}
		for _, sn := range slices.Sorted(maps.Keys(wf)) {
			r := wf[sn]
			at := fmt.Sprintf("workflow %s.%s", wn, sn)
			for _, st := range []string{sn, r.Then, blockedState} {
				if _, ok := c.States[st]; st != "" && !ok {
					add("%s: state %q has no status in connector %s", at, st, p.Connector)
				}
			}
			roles := append([]string{r.Assign, r.Human}, r.Approvers...)
			for _, role := range roles {
				if _, ok := c.Users[role]; role != "" && !ok {
					add("%s: role %q has no user in connector %s", at, role, p.Connector)
				}
			}
			switch {
			case (r.Claude == "") == (r.Human == ""):
				add("%s: set one of claude or human", at)
			case r.Claude != "":
				if _, ok := f.Steps[r.Claude]; !ok {
					add("%s: step %q not found", at, r.Claude)
				}
				if r.Then == "" {
					add("%s: then not set", at)
				}
			}
		}
	}
	repo := expand(p.Repo, home, "")
	if !isDir(filepath.Join(repo, ".git")) {
		add("repo %s is not a git repo", repo)
		return issues
	}
	if p.BaseBranch == "" {
		add("baseBranch not set")
	} else if git(repo, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+p.BaseBranch) != nil {
		add("baseBranch: origin/%s not found (git fetch?)", p.BaseBranch)
	}
	if git(repo, "check-ignore", "-q", f.Worktrees.Dir+"/x") != nil {
		add("%s/ is not gitignored", f.Worktrees.Dir)
	}
	if bin := cfg.account(repo, home).argv(home, repo)[0]; !onPath(bin) {
		add("account command %s not found in PATH", bin)
	}
	fg := forge(repo)
	if !onPath(fg.cli) {
		add("%s not found in PATH", fg.cli)
	}
	if os.Getenv(fg.token) == "" {
		add("env %s: missing", fg.token)
	}
	return issues
}

// forgeInfo is where a repo's origin lives, and the CLI and token sessions use to open a PR or MR (D18).
type forgeInfo struct {
	gitlab     bool
	cli, token string
	path       string // group/project, from the origin URL
}

// forge reads repo's origin: GitLab when its host says so, else GitHub.
func forge(repo string) forgeInfo {
	u, _ := gitOut(repo, "remote", "get-url", "origin")
	host, path := "", strings.TrimSuffix(u, ".git")
	if _, rest, ok := strings.Cut(path, "://"); ok { // https://host/path, ssh://git@host/path
		host, path, _ = strings.Cut(rest, "/")
	} else if h, p, ok := strings.Cut(path, ":"); ok { // git@host:path; host may be an ssh alias
		host, path = h, p
	}
	if strings.Contains(host, "gitlab") {
		return forgeInfo{gitlab: true, cli: "glab", token: "GITLAB_TOKEN", path: path}
	}
	return forgeInfo{cli: "gh", token: "GH_TOKEN", path: path}
}

func isFile(path string) bool { st, err := os.Stat(path); return err == nil && !st.IsDir() }

// git runs git in dir; the error holds its output.
func git(dir string, args ...string) error {
	_, err := gitOut(dir, args...)
	return err
}

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}
