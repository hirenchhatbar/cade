package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Session statuses in factory-state.json. The first three are the result
// block's status values (see resultContract).
const (
	stDone     = "done"
	stQuestion = "question"
	stFailed   = "failed"
	stRunning  = "running"
	stTimeout  = "timeout"
)

// resultContract ends every step prompt, so cade can tell done, question and failure apart (D34).
const resultContract = `

# Result

End your final answer with this JSON block on its own line, and nothing after it:

{"status": "done", "summary": "<one line>"}

status is one of:
- done: the step's output is complete.
- question: you need an answer from a person before you can go on; summary holds the question.
- failed: you could not complete the step; summary says why.
`

// ticketRec is what cade keeps about one ticket: only what the tracker cannot give back.
type ticketRec struct {
	Project    string            `json:"project"`
	Key        string            `json:"key"`
	State      string            `json:"state"`  // workflow state when the step started
	Step       string            `json:"step"`   // last step run
	Status     string            `json:"status"` // last step's session status
	Summary    string            `json:"summary,omitempty"`
	Attempt    int               `json:"attempt"`
	Sessions   map[string]string `json:"sessions"` // step -> session id
	Rejections int               `json:"rejections"`
	Worktree   string            `json:"worktree,omitempty"`
	Branch     string            `json:"branch,omitempty"`
	PR         string            `json:"pr,omitempty"`
	MovedTo    string            `json:"movedTo,omitempty"` // state cade last moved the ticket to
	Pending    *pendingMove      `json:"pending,omitempty"` // a move that failed, retried before any new session
	PID        int               `json:"pid,omitempty"`     // the lock: the running session's process (D31)
	Started    time.Time         `json:"started"`
	Updated    time.Time         `json:"updated"`
}

// pendingMove is the last ticket change cade still has to make.
type pendingMove struct {
	State, Assign, Comment string
}

// factoryState is factory-state.json (D12).
type factoryState struct {
	PID      int                   `json:"pid"`      // cade --serve running the factory; 0 = stopped
	Enabled  bool                  `json:"enabled"`  // factory.yaml's switch at the last poll
	Running  int                   `json:"running"`  // sessions running now
	Limit    int                   `json:"limit"`    // poll.concurrency
	NextPoll time.Time             `json:"nextPoll"` // zero = no poll scheduled
	Tickets  map[string]*ticketRec `json:"tickets"`  // by lock key <connector>/<ticket key>
}

func factoryStatePath() string {
	return filepath.Join(filepath.Dir(projectsPath()), "factory-state.json")
}

// factoryLogDir holds one stream-json log per ticket (D41) and factory.log.
func factoryLogDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".cache")
	}
	return filepath.Join(dir, "cade", "factory")
}

func loadFactoryState(path string) factoryState {
	var st factoryState
	if b, err := os.ReadFile(path); err == nil {
		json.Unmarshal(b, &st) // a broken file only loses history
	}
	if st.Tickets == nil {
		st.Tickets = map[string]*ticketRec{}
	}
	return st
}

// factory is the running software factory inside cade --serve (D19).
type factory struct {
	home, cfgPath, path, statePath string
	logs                           string
	log                            *log.Logger

	mu      sync.Mutex // guards st and running; held while writing the state file
	st      factoryState
	running map[string]bool // in-memory ticket locks (D31)
	slots   chan struct{}   // poll.concurrency; only poll's goroutine replaces it
}

// runFactory polls until the process ends. A broken factory.yaml is logged and
// read again at the next poll, so a fix needs no restart.
func runFactory(home string) {
	f := newFactory(home, configPath(), factoryPath(), factoryStatePath(), factoryLogDir())
	for {
		wait := f.poll(context.Background())
		time.Sleep(wait)
	}
}

func newFactory(home, cfgPath, path, statePath, logs string) *factory {
	os.MkdirAll(logs, 0o700)
	out, err := os.OpenFile(filepath.Join(logs, "factory.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		out = os.Stderr
	}
	f := &factory{home: home, cfgPath: cfgPath, path: path, statePath: statePath, logs: logs,
		log: log.New(out, "", log.LstdFlags), running: map[string]bool{}}
	f.st = loadFactoryState(statePath)
	f.st.PID = os.Getpid()
	return f
}

// update changes the state and writes it, under the lock.
func (f *factory) update(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
	if err := writeJSON(f.statePath, f.st); err != nil {
		f.log.Print("state: ", err)
	}
}

// poll runs one round over all projects and returns the wait until the next.
func (f *factory) poll(ctx context.Context) time.Duration {
	fc, issues, err := parseFactory(f.path)
	if err == nil && len(issues) > 0 {
		err = errors.New(strings.Join(issues, "; "))
	}
	if err != nil {
		f.log.Print("factory.yaml: ", err)
		f.update(func() { f.st.Enabled, f.st.NextPoll = false, time.Now().Add(time.Minute) })
		return time.Minute
	}
	cfg, _, _ := parseConfig(f.cfgPath)
	if f.slots == nil || cap(f.slots) != fc.Poll.Concurrency {
		f.slots = make(chan struct{}, fc.Poll.Concurrency) // shortcut: a new size forgets running sessions' slots until they end
	}
	f.update(func() {
		f.st.Enabled, f.st.Limit, f.st.NextPoll = fc.Enabled, fc.Poll.Concurrency, time.Now().Add(fc.Poll.Interval)
	})
	if !fc.Enabled {
		return fc.Poll.Interval
	}
	for _, name := range slices.Sorted(maps.Keys(fc.Projects)) {
		f.pollProject(ctx, fc, cfg, name)
	}
	return fc.Poll.Interval
}

// job is one step to run on one ticket.
type job struct {
	fc      factoryConfig
	cfg     config
	tr      tracker
	project string
	p       factoryProject
	t       ticket
	lock    string
	wf      map[string]stateRule
	rule    stateRule
}

func (f *factory) pollProject(ctx context.Context, fc factoryConfig, cfg config, name string) {
	p := fc.Projects[name]
	tr, err := newTracker(fc.Connectors[p.Connector], f.home)
	if err != nil {
		f.log.Printf("%s: %v", name, err)
		return
	}
	var states []string // every state any of the project's workflows gives Claude
	for _, it := range p.Types {
		for st, r := range fc.Workflows[it.Workflow] {
			if r.Claude != "" && !slices.Contains(states, st) {
				states = append(states, st)
			}
		}
	}
	slices.Sort(states)
	if len(states) == 0 {
		return
	}
	ts, err := tr.Poll(ctx, p.Key, p.Label, states, claudeRole)
	if err != nil {
		f.log.Printf("%s: poll: %v", name, err)
		return
	}
	for _, t := range ts {
		it, ok := p.Types[t.Type]
		if !ok {
			continue // an issue type the factory does not handle, e.g. Epic
		}
		wf := fc.Workflows[it.Workflow]
		rule, ok := wf[t.State]
		if !ok || rule.Claude == "" {
			continue
		}
		j := &job{fc: fc, cfg: cfg, tr: tr, project: name, p: p, t: t, lock: p.Connector + "/" + t.Key, wf: wf, rule: rule}
		if !f.lock(j.lock) {
			continue // skipped, not queued
		}
		slots := f.slots
		select {
		case slots <- struct{}{}:
		default:
			f.unlock(j.lock)
			return // all slots busy: the next poll picks the rest up
		}
		go func() {
			defer func() { <-slots }()
			f.handle(ctx, j)
		}()
	}
}

// lock takes the ticket lock; false when a session already works on it,
// here or in a server that ran before and left its session behind.
func (f *factory) lock(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running[key] {
		return false
	}
	if r := f.st.Tickets[key]; r != nil && r.PID != 0 && alive(r.PID) && r.PID != os.Getpid() {
		return false
	}
	f.running[key] = true
	return true
}

func (f *factory) unlock(key string) {
	f.update(func() {
		delete(f.running, key)
		if r := f.st.Tickets[key]; r != nil {
			r.PID = 0
		}
	})
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// rec is the ticket's record, created on first sight. Call under f.mu.
func (f *factory) rec(j *job) *ticketRec {
	r := f.st.Tickets[j.lock]
	if r == nil {
		r = &ticketRec{Project: j.project, Key: j.t.Key, Sessions: map[string]string{}}
		f.st.Tickets[j.lock] = r
	}
	if r.Sessions == nil {
		r.Sessions = map[string]string{}
	}
	return r
}

// handle runs one step on a locked ticket and moves it on (main loop steps 3-7).
func (f *factory) handle(ctx context.Context, j *job) {
	defer f.unlock(j.lock)
	var r ticketRec
	f.update(func() { r = *f.rec(j) })

	if r.Pending != nil { // the last change failed: finish it, run nothing new
		f.apply(ctx, j, *r.Pending)
		return
	}
	if r.MovedTo != "" && j.wf[r.MovedTo].Human != "" {
		if ok := f.approved(ctx, j, j.wf[r.MovedTo]); !ok {
			return
		}
		if r.Step == j.rule.Claude { // back from a human state to the same step (D39)
			r.Rejections++
			if r.Rejections > j.fc.Limits.Rejections {
				f.update(func() { rec := f.rec(j); rec.Rejections, rec.MovedTo = 0, "" })
				f.apply(ctx, j, pendingMove{State: blockedState, Assign: devRole,
					Comment: fmt.Sprintf("Sent back %d times; the main developer takes over.", r.Rejections-1)})
				return
			}
		}
	}

	f.update(func() {
		rec := f.rec(j)
		rec.Rejections, rec.State, rec.Step, rec.Status, rec.Summary = r.Rejections, j.t.State, j.rule.Claude, stRunning, ""
		rec.Attempt, rec.Started, rec.Updated, rec.MovedTo = 1, time.Now(), time.Now(), ""
		f.st.Running++
	})
	defer f.update(func() { f.st.Running-- })

	status, summary, text := f.work(ctx, j)
	f.update(func() { rec := f.rec(j); rec.Status, rec.Summary, rec.Updated = status, summary, time.Now() })
	ev := factoryEvent{Event: "session.finished", Project: j.project, Ticket: j.t.Key, Step: j.rule.Claude, State: j.t.State, Status: status, Summary: summary}
	if status != stDone {
		ev.Event = "session.failed"
	}
	f.hooks(j.fc, ev)

	var m pendingMove
	switch status {
	case stDone:
		m = pendingMove{State: j.rule.Then, Assign: j.rule.Assign, Comment: text}
		if j.fc.Steps[j.rule.Claude].Output == "pr" {
			m.Comment = f.prComment(j, summary)
		}
	case stQuestion:
		m = pendingMove{State: blockedState, Assign: devRole, Comment: "Question from Claude: " + summary}
	default:
		m = pendingMove{State: blockedState, Assign: devRole, Comment: fmt.Sprintf("Claude's %s step %s: %s", j.rule.Claude, status, summary)}
	}
	f.apply(ctx, j, m)
}

// approved checks that whoever moved the ticket out of human state h may do so (D6).
// A move by anyone else sends the ticket to blocked.
func (f *factory) approved(ctx context.Context, j *job, h stateRule) bool {
	if len(h.Approvers) == 0 {
		return true
	}
	role, err := j.tr.MovedBy(ctx, j.t, j.t.State)
	if err != nil {
		f.log.Printf("%s: moved by: %v", j.t.Key, err)
		return false // try again next poll
	}
	if slices.Contains(h.Approvers, role) {
		return true
	}
	f.apply(ctx, j, pendingMove{State: blockedState, Assign: devRole,
		Comment: fmt.Sprintf("Only %s may move this ticket to %s.", strings.Join(h.Approvers, ", "), j.t.State)})
	return false
}

// apply comments, moves and assigns. A failure keeps the change pending, so
// the next poll retries it instead of running the step again.
func (f *factory) apply(ctx context.Context, j *job, m pendingMove) {
	f.update(func() { f.rec(j).Pending = &m })
	if m.Comment != "" {
		if err := j.tr.Comment(ctx, j.t, m.Comment); err != nil {
			f.log.Printf("%s: comment: %v", j.t.Key, err)
			return
		}
		f.update(func() { f.rec(j).Pending.Comment = "" })
	}
	if m.State != "" { // "" = moved already, only the assign failed
		if err := j.tr.Move(ctx, j.t, m.State); err != nil {
			f.log.Printf("%s: move to %s: %v", j.t.Key, m.State, err)
			return
		}
	}
	if m.Assign != "" {
		if err := j.tr.Assign(ctx, j.t, m.Assign); err != nil {
			f.log.Printf("%s: assign %s: %v", j.t.Key, m.Assign, err)
			f.update(func() { f.rec(j).Pending.State = "" })
			return
		}
	}
	f.update(func() {
		rec := f.rec(j)
		rec.Pending = nil
		if m.State != "" {
			rec.MovedTo = m.State
		}
	})
	if m.State != "" {
		f.hooks(j.fc, factoryEvent{Event: "ticket.moved", Project: j.project, Ticket: j.t.Key, State: m.State})
	}
}

// prComment is the build step's output: the PR or MR link, found with gh or glab.
func (f *factory) prComment(j *job, summary string) string {
	var r ticketRec
	f.mu.Lock()
	r = *f.rec(j)
	f.mu.Unlock()
	fg := forge(r.Worktree)
	cmd := exec.Command("gh", "pr", "view", r.Branch, "--json", "url", "-q", ".url")
	if fg.gitlab {
		// -R: an ssh host alias in origin would hide the GitLab host from glab
		cmd = exec.Command("glab", "mr", "view", r.Branch, "-R", fg.path, "-F", "json")
	}
	cmd.Dir = r.Worktree
	out, err := cmd.Output()
	url := strings.TrimSpace(string(out))
	if fg.gitlab {
		var mr struct {
			WebURL string `json:"web_url"`
		}
		json.Unmarshal(out, &mr)
		url = mr.WebURL
	}
	if err != nil || url == "" {
		return summary
	}
	if url != r.PR {
		f.update(func() { f.rec(j).PR = url })
		f.hooks(j.fc, factoryEvent{Event: "pr.opened", Project: j.project, Ticket: j.t.Key, PR: url})
	}
	return "PR: " + url + "\n\n" + summary
}

// work prepares the worktree and runs the step's session, retrying once on a
// temporary failure. It returns the status, the summary and the answer
// without the result block.
func (f *factory) work(ctx context.Context, j *job) (status, summary, text string) {
	wt, err := f.worktree(j)
	if err != nil {
		return stFailed, err.Error(), ""
	}
	prompt, err := f.prompt(j)
	if err != nil {
		return stFailed, err.Error(), ""
	}
	sid := newSessionID()
	f.update(func() { f.rec(j).Sessions[j.rule.Claude] = sid })
	resume := false
	for attempt := 1; ; attempt++ {
		f.update(func() { f.rec(j).Attempt = attempt })
		res := f.session(ctx, j, wt, sid, prompt, resume)
		if res.temporary && attempt == 1 {
			f.log.Printf("%s: temporary failure, retrying: %s", j.t.Key, res.summary)
			resume = true
			prompt = "Go on with the task where you stopped." + resultContract
			continue
		}
		return res.status, res.summary, res.text
	}
}

// worktree returns the ticket's worktree, creating it at its first Claude step (D33, D38).
func (f *factory) worktree(j *job) (string, error) {
	repo := expand(j.p.Repo, f.home, "")
	wt, branch := filepath.Join(repo, j.fc.Worktrees.Dir, j.t.Key), j.branch()
	f.update(func() { rec := f.rec(j); rec.Worktree, rec.Branch = wt, branch })
	if isDir(wt) {
		return wt, nil
	}
	if err := git(repo, "fetch", "origin", j.p.BaseBranch); err != nil {
		return "", err
	}
	base := "origin/" + j.p.BaseBranch
	args := []string{"worktree", "add", "--detach", wt, base}
	if branch != "" {
		if git(repo, "ls-remote", "--exit-code", "--heads", "origin", branch) == nil {
			return "", fmt.Errorf("branch %s still exists on origin; delete it or recreate the worktree by hand", branch)
		}
		// a leftover local branch is reset only when nothing on it would be lost (D25)
		if git(repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch) == nil &&
			git(repo, "merge-base", "--is-ancestor", branch, base) != nil {
			return "", fmt.Errorf("local branch %s has commits not in %s", branch, base)
		}
		args = []string{"worktree", "add", "-B", branch, wt, base}
	}
	if err := git(repo, args...); err != nil {
		return "", err
	}
	for _, s := range j.p.Setup {
		s = strings.NewReplacer("{key}", j.t.Key, "{repo}", repo, "{worktree}", wt).Replace(s)
		cmd := exec.Command("sh", "-c", s)
		cmd.Dir = wt
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("setup %q: %v: %s", s, err, lastLine(string(out)))
		}
	}
	return wt, nil
}

// branch is the ticket's branch name (D10); "" for a type without one (Spike).
func (j *job) branch() string {
	return strings.ReplaceAll(j.p.Types[j.t.Type].Branch, "{key}", j.t.Key)
}

// prompt is the step's prompt, then the ticket, then the result contract (D29, D34, D35).
func (f *factory) prompt(j *job) (string, error) {
	b, err := os.ReadFile(expand(j.fc.Steps[j.rule.Claude].Prompt, f.home, ""))
	if err != nil {
		return "", err
	}
	var s strings.Builder
	s.Write(b)
	fmt.Fprintf(&s, "\n\n# Ticket %s: %s\n\n%s\n", j.t.Key, j.t.Summary, j.t.Description)
	if len(j.t.Comments) > 0 {
		s.WriteString("\n# Comments\n")
		for _, c := range j.t.Comments {
			s.WriteString("\n" + c + "\n")
		}
	}
	if b := j.branch(); b != "" {
		fmt.Fprintf(&s, "\n# Branch\n\nWork on branch %s, already checked out. Its base branch is %s: target pull or merge requests at it.\n", b, j.p.BaseBranch)
	}
	s.WriteString(resultContract)
	return s.String(), nil
}

// sessionResult is how one headless run ended.
type sessionResult struct {
	status, summary, text string
	temporary             bool // API, proxy or network error, or a crash: worth one retry (D30)
}

// session runs claude -p in the worktree through the account's command (D7, D8, D17),
// streaming its output to the ticket's log (D41).
func (f *factory) session(ctx context.Context, j *job, wt, sid, prompt string, resume bool) sessionResult {
	args := []string{"-p", "--output-format", "stream-json", "--verbose"}
	if resume {
		args = append(args, "--resume", sid)
	} else {
		args = append(args, "--session-id", sid)
	}
	cmd := j.cfg.account(wt, f.home).cmd(f.home, wt, args...)
	cmd.Env = sessionEnv(cmd.Env, factoryVars(f.path))
	cmd.Stdin = strings.NewReader(prompt)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // a timeout kills the sandbox and everything in it
	logf, err := os.OpenFile(filepath.Join(f.logs, j.t.Key+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return sessionResult{status: stFailed, summary: err.Error()}
	}
	defer logf.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return sessionResult{status: stFailed, summary: err.Error()}
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return sessionResult{status: stFailed, summary: err.Error()}
	}
	f.update(func() { f.rec(j).PID = cmd.Process.Pid })
	var timedOut atomic.Bool
	timer := time.AfterFunc(j.fc.Limits.SessionTimeout, func() {
		timedOut.Store(true)
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	})
	var final *streamResult
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		logf.Write(append(line, '\n'))
		var r streamResult
		if json.Unmarshal(line, &r) == nil && r.Type == "result" {
			final = &r
		}
	}
	err = cmd.Wait()
	timer.Stop()
	return judge(final, err, timedOut.Load(), j.fc.Limits.SessionTimeout, lastLine(stderr.String()))
}

// streamResult is the last line of claude's stream-json output.
type streamResult struct {
	Type    string  `json:"type"`
	Subtype string  `json:"subtype"`
	IsError bool    `json:"is_error"`
	Result  string  `json:"result"`
	Cost    float64 `json:"total_cost_usd"`
}

// judge turns how a session ended into a status (D30, D34).
func judge(final *streamResult, err error, timedOut bool, timeout time.Duration, stderr string) sessionResult {
	switch {
	case timedOut:
		return sessionResult{status: stTimeout, summary: "no result after " + timeout.String()}
	case final == nil || final.IsError:
		why := stderr
		if final != nil {
			why = cmp.Or(final.Result, final.Subtype)
		}
		if why == "" && err != nil {
			why = err.Error()
		}
		return sessionResult{status: stFailed, summary: cmp.Or(why, "session ended without a result"), temporary: true}
	}
	block, text, ok := resultBlock(final.Result)
	if !ok {
		return sessionResult{status: stFailed, summary: "no result block in Claude's answer", text: final.Result}
	}
	return sessionResult{status: block.Status, summary: block.Summary, text: text}
}

type resultJSON struct {
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

// resultBlock finds the last result block in answer; text is the answer before it.
func resultBlock(answer string) (resultJSON, string, bool) {
	for i := strings.LastIndex(answer, "{"); i >= 0; i = strings.LastIndex(answer[:i], "{") {
		var r resultJSON
		if json.NewDecoder(strings.NewReader(answer[i:])).Decode(&r) == nil &&
			slices.Contains([]string{stDone, stQuestion, stFailed}, r.Status) {
			text := strings.TrimSpace(answer[:i])
			text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(text, "json"), "```"))
			return r, text, true
		}
	}
	return resultJSON{}, answer, false
}

// sessionEnv drops factory credentials from env; GH_TOKEN and GITLAB_TOKEN stay for gh and glab (D18, D20).
func sessionEnv(env, vars []string) []string {
	return slices.DeleteFunc(env, func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return k != "GH_TOKEN" && k != "GITLAB_TOKEN" && slices.Contains(vars, k)
	})
}

func newSessionID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return s[strings.LastIndex(s, "\n")+1:]
}

// factoryEvent is the JSON hooks get (D13).
type factoryEvent struct {
	Event   string    `json:"event"`
	Time    time.Time `json:"time"`
	Project string    `json:"project"`
	Ticket  string    `json:"ticket"`
	Step    string    `json:"step,omitempty"`
	State   string    `json:"state,omitempty"`
	Status  string    `json:"status,omitempty"`
	Summary string    `json:"summary,omitempty"`
	PR      string    `json:"pr,omitempty"`
}

// hooks runs the event's hooks; a failure is logged and changes no ticket.
func (f *factory) hooks(fc factoryConfig, ev factoryEvent) {
	ev.Time = time.Now()
	body, _ := json.Marshal(ev)
	for _, h := range fc.Hooks[ev.Event] {
		var err error
		if h.Command != "" {
			cmd := exec.Command("sh", "-c", expand(h.Command, f.home, ""))
			cmd.Stdin = bytes.NewReader(body)
			if out, cerr := cmd.CombinedOutput(); cerr != nil {
				err = fmt.Errorf("%v: %s", cerr, lastLine(string(out)))
			}
		} else {
			client := http.Client{Timeout: 10 * time.Second}
			var resp *http.Response
			if resp, err = client.Post(expand(h.HTTP, f.home, ""), "application/json", bytes.NewReader(body)); err == nil {
				resp.Body.Close()
				if resp.StatusCode >= 300 {
					err = errors.New(resp.Status)
				}
			}
		}
		if ue, ok := err.(*url.Error); ok {
			err = ue.Err // its message holds the URL, which may be a secret
		}
		if err != nil {
			f.log.Printf("hook %s: %v", ev.Event, err)
		}
	}
}
