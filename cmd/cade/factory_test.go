package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestResultBlock(t *testing.T) {
	r, text, ok := resultBlock("Plan:\n- a {x}\n\n```json\n{\"status\": \"question\", \"summary\": \"Which DB?\"}\n```")
	if !ok || r.Status != stQuestion || r.Summary != "Which DB?" || text != "Plan:\n- a {x}" {
		t.Fatalf("%+v %q %v", r, text, ok)
	}
	if _, _, ok := resultBlock(`done, {"status": "maybe"}`); ok {
		t.Fatal("unknown status accepted")
	}
}

func TestJudge(t *testing.T) {
	ok := &streamResult{Type: "result", Result: `x {"status":"done","summary":"s"}`}
	for name, c := range map[string]struct {
		final     *streamResult
		timedOut  bool
		status    string
		temporary bool
	}{
		"done":     {ok, false, stDone, false},
		"timeout":  {nil, true, stTimeout, false},
		"crash":    {nil, false, stFailed, true},
		"apiError": {&streamResult{IsError: true, Result: "API Error: 529"}, false, stFailed, true},
		"noBlock":  {&streamResult{Result: "all good"}, false, stFailed, false},
	} {
		if r := judge(c.final, nil, c.timedOut, time.Minute, ""); r.status != c.status || r.temporary != c.temporary {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

func TestForge(t *testing.T) {
	repo := t.TempDir()
	run(t, repo, "git", "init", "-q")
	for u, want := range map[string]forgeInfo{
		"git@gitlab.com-personal:weignyte/care-preference-v2/api.git": {gitlab: true, cli: "glab", token: "GITLAB_TOKEN", path: "weignyte/care-preference-v2/api"},
		"https://github.com/o/r.git":                                  {cli: "gh", token: "GH_TOKEN", path: "o/r"},
	} {
		exec.Command("git", "-C", repo, "remote", "remove", "origin").Run()
		run(t, repo, "git", "remote", "add", "origin", u)
		if got := forge(repo); got != want {
			t.Errorf("%s: %+v", u, got)
		}
	}
}

func TestFactoryVarsAndEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "factory.yaml")
	os.WriteFile(path, []byte("token: $JIRA_TOKEN # not $IN_COMMENT\nurl: ${HOOK}/x\nrepo: $PWD\n"), 0o600)
	vars := factoryVars(path)
	if !slices.Equal(vars, []string{"HOOK", "JIRA_TOKEN"}) {
		t.Fatalf("vars %v", vars)
	}
	env := sessionEnv([]string{"JIRA_TOKEN=x", "GH_TOKEN=g", "HOME=/h", "HOOK=u"}, append(vars, "GH_TOKEN"))
	if !slices.Equal(env, []string{"GH_TOKEN=g", "HOME=/h"}) {
		t.Fatalf("env %v", env)
	}
}

// fakeTracker records the factory's calls.
type fakeTracker struct {
	tickets []ticket
	movedBy string
	calls   []string
}

func (f *fakeTracker) Poll(_ context.Context, _, _ string, states []string, role string) ([]ticket, error) {
	f.calls = append(f.calls, "poll "+strings.Join(states, ",")+" "+role)
	return f.tickets, nil
}
func (f *fakeTracker) Move(_ context.Context, t ticket, s string) error {
	f.calls = append(f.calls, "move "+t.Key+" "+s)
	return nil
}
func (f *fakeTracker) Assign(_ context.Context, t ticket, r string) error {
	f.calls = append(f.calls, "assign "+t.Key+" "+r)
	return nil
}
func (f *fakeTracker) Comment(_ context.Context, t ticket, b string) error {
	f.calls = append(f.calls, "comment "+t.Key+" "+b)
	return nil
}
func (f *fakeTracker) MovedBy(context.Context, ticket, string) (string, error) { return f.movedBy, nil }
func (f *fakeTracker) Check(context.Context, string) []string                  { return nil }

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
}

// TestHandle runs a plan step end to end: worktree, fake claude, ticket moved on;
// then a rejection past the limit hands the ticket to the developer.
func TestHandle(t *testing.T) {
	tmp := t.TempDir()
	origin, repo := filepath.Join(tmp, "origin.git"), filepath.Join(tmp, "repo")
	run(t, tmp, "git", "init", "-q", "--bare", "-b", "main", origin)
	run(t, tmp, "git", "clone", "-q", origin, repo)
	os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".worktrees/\n"), 0o644)
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-q", "-m", "init")
	run(t, repo, "git", "push", "-q", "origin", "HEAD:main")

	prompt := filepath.Join(tmp, "plan.md")
	os.WriteFile(prompt, []byte("Write a plan."), 0o644)
	claude := filepath.Join(tmp, "claude")
	// echoes its stdin into the log so the test sees the prompt, then answers
	os.WriteFile(claude, []byte(`#!/bin/sh
cat > "$PWD/prompt.txt"
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"a.go"}}]}}'
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"The plan.\n{\"status\":\"done\",\"summary\":\"Plan posted\"}"}'
`), 0o755)

	var cfg config
	cfg.Claude.Default = "me"
	cfg.Claude.Accounts = map[string]account{"me": {Command: []string{claude}}}
	fc := factoryConfig{Enabled: true}
	fc.defaults()
	fc.Limits.Rejections = 1
	fc.Steps = map[string]stepConfig{"plan": {Prompt: prompt, Output: "comment"}}
	fc.Workflows = map[string]map[string]stateRule{"build": {
		"todo":        {Claude: "plan", Then: "plan_review", Assign: devRole},
		"plan_review": {Human: devRole, Approvers: []string{devRole}},
	}}
	p := factoryProject{Connector: "c", Key: "MMP", Repo: repo, BaseBranch: "main", Types: map[string]issueType{"Story": {Workflow: "build", Branch: "feat/{key}"}}}
	tr := &fakeTracker{movedBy: devRole}
	tk := ticket{Key: "MMP-1", Type: "Story", State: "todo", Summary: "Login", Description: "Add login.", Comments: []string{"pm: soon"}}

	f := newFactory("/h", "", filepath.Join(tmp, "factory.yaml"), filepath.Join(tmp, "state.json"), filepath.Join(tmp, "logs"))
	j := &job{fc: fc, cfg: cfg, tr: tr, project: "mmp", p: p, t: tk, lock: "c/MMP-1", wf: fc.Workflows["build"], rule: fc.Workflows["build"]["todo"]}
	f.handle(context.Background(), j)

	wt := filepath.Join(repo, ".worktrees", "MMP-1")
	if b, _ := gitOut(wt, "branch", "--show-current"); b != "feat/MMP-1" {
		t.Fatalf("branch %q", b)
	}
	in, _ := os.ReadFile(filepath.Join(wt, "prompt.txt"))
	for _, want := range []string{"Write a plan.", "# Ticket MMP-1: Login", "Add login.", "pm: soon", "feat/MMP-1", "base branch is main", `"status": "done"`} {
		if !strings.Contains(string(in), want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if want := []string{"comment MMP-1 The plan.", "move MMP-1 plan_review", "assign MMP-1 developer"}; !slices.Equal(tr.calls, want) {
		t.Fatalf("calls %q", tr.calls)
	}
	st := loadFactoryState(f.statePath)
	r := st.Tickets["c/MMP-1"]
	if r.Status != stDone || r.MovedTo != "plan_review" || r.PID != 0 || r.Sessions["plan"] == "" {
		t.Fatalf("rec %+v", r)
	}
	if got := lastActivity(filepath.Join(tmp, "logs", "MMP-1.log")); got != "Read a.go" {
		t.Fatalf("activity %q", got)
	}

	// sent back twice: the first rejection reruns the plan, the second passes the limit of 1
	tr.calls = nil
	f.handle(context.Background(), j)
	if tr.calls[1] != "move MMP-1 plan_review" {
		t.Fatalf("rerun calls %q", tr.calls)
	}
	tr.calls = nil
	f.handle(context.Background(), j)
	if !strings.HasPrefix(tr.calls[0], "comment MMP-1 Sent back") || tr.calls[1] != "move MMP-1 blocked" || tr.calls[2] != "assign MMP-1 developer" {
		t.Fatalf("limit calls %q", tr.calls)
	}

	// a move by someone who is no approver blocks the ticket, and runs nothing
	f.update(func() { f.st.Tickets["c/MMP-1"].MovedTo = "plan_review" })
	tr.calls, tr.movedBy = nil, "pm"
	f.handle(context.Background(), j)
	if len(tr.calls) != 3 || tr.calls[1] != "move MMP-1 blocked" {
		t.Fatalf("approver calls %q", tr.calls)
	}
}
