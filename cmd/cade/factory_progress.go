package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

// progress prints the factory's state once (D40). It reads factory-state.json
// and the session logs, not the socket, so it works while cade --serve is down.
func progress(out io.Writer, project string) {
	st := loadFactoryState(factoryStatePath())
	now := time.Now()
	switch {
	case st.PID == 0 || !alive(st.PID):
		fmt.Fprintln(out, "factory: stopped")
	case !st.Enabled:
		fmt.Fprintln(out, "factory: off")
	default:
		next := "now"
		if d := st.NextPoll.Sub(now); d > 0 {
			next = "in " + d.Round(time.Second).String()
		}
		fmt.Fprintf(out, "factory: on · %d/%d sessions running · next poll %s\n", st.Running, st.Limit, next)
	}
	keys := slices.SortedFunc(maps.Keys(st.Tickets), func(a, b string) int {
		return st.Tickets[b].Updated.Compare(st.Tickets[a].Updated) // latest first
	})
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "\nPROJECT\tTICKET\tSTATE\tSTEP\tSESSION\tAGE\tATTEMPT\tLAST ACTIVITY")
	for _, k := range keys {
		r := st.Tickets[k]
		if project != "" && r.Project != project {
			continue
		}
		activity := r.Summary
		if r.Status == stRunning {
			activity = lastActivity(filepath.Join(factoryLogDir(), r.Key+".log"))
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\n", r.Project, r.Key, cmp.Or(r.MovedTo, r.State),
			cmp.Or(r.Step, "—"), cmp.Or(r.Status, "—"), age(now.Sub(r.Started)), r.Attempt, truncate(oneLine(activity), 60))
	}
	tw.Flush()
}

// age is d in its largest unit: 12m, 3h, 2d.
func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// lastActivity describes the newest assistant message in a stream-json log:
// the tool it calls, or the start of its text.
func lastActivity(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	const tail = 256 << 10
	if st, err := f.Stat(); err == nil && st.Size() > tail {
		f.Seek(-tail, io.SeekEnd)
	}
	b, _ := io.ReadAll(f)
	lines := strings.Split(string(b), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		var m struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct {
					Type  string         `json:"type"`
					Text  string         `json:"text"`
					Name  string         `json:"name"`
					Input map[string]any `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(lines[i]), &m) != nil || m.Type != "assistant" {
			continue
		}
		for _, c := range slices.Backward(m.Message.Content) {
			switch {
			case c.Type == "tool_use":
				for _, k := range []string{"command", "file_path", "pattern", "description", "url"} {
					if v, ok := c.Input[k].(string); ok {
						return c.Name + " " + v
					}
				}
				return c.Name
			case c.Type == "text" && strings.TrimSpace(c.Text) != "":
				return c.Text
			}
		}
	}
	return ""
}

// checkAll is cade --check (D32): config.yaml, then factory.yaml and its
// projects; online adds the checks that call the tracker, GitHub and Claude's
// proxy. It prints one line per file or problem and reports whether all passed.
func checkAll(out io.Writer, project string, online bool) bool {
	home, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	cfg, issues, _ := checkConfig(configPath(), home, cwd)
	report(out, configPath(), issues)
	ok := len(issues) == 0
	path := factoryPath()
	if !isFile(path) {
		fmt.Fprintf(out, "%s: not found, factory off\n", path)
		return ok
	}
	fc, issues, err := parseFactory(path)
	if err != nil {
		issues = append(issues, err.Error())
	} else {
		issues = append(issues, checkFactory(fc, path, home, cfg, project)...)
		if online {
			issues = append(issues, checkOnline(fc, home, cfg, project)...)
		}
	}
	report(out, path, issues)
	return ok && len(issues) == 0
}

func report(out io.Writer, path string, issues []string) {
	if len(issues) == 0 {
		fmt.Fprintf(out, "%s: ok\n", path)
		return
	}
	fmt.Fprintf(out, "%s:\n%s\n", path, indent(strings.Join(issues, "\n")))
}

// pushAccess reads from the API whether the token may push to repo's origin; "" = it may.
func pushAccess(ctx context.Context, repo string) string {
	fg := forge(repo)
	if !fg.gitlab {
		cmd := exec.CommandContext(ctx, "gh", "repo", "view", "--json", "viewerPermission", "-q", ".viewerPermission")
		cmd.Dir = repo
		perm, err := cmd.Output()
		switch got := strings.TrimSpace(string(perm)); {
		case err != nil:
			return "GitHub: gh repo view failed (GH_TOKEN valid?)"
		case !slices.Contains([]string{"ADMIN", "MAINTAIN", "WRITE"}, got):
			return "GitHub: no push permission (" + got + ")"
		}
		return ""
	}
	cmd := exec.CommandContext(ctx, "glab", "api", "projects/"+url.PathEscape(fg.path))
	cmd.Dir = repo
	out, err := cmd.Output()
	type access struct {
		Level int `json:"access_level"`
	}
	var p struct {
		Permissions struct {
			Project *access `json:"project_access"`
			Group   *access `json:"group_access"`
		} `json:"permissions"`
	}
	if err != nil || json.Unmarshal(out, &p) != nil {
		return "GitLab: glab api failed for " + fg.path + " (GITLAB_TOKEN valid?)"
	}
	level := 0
	for _, a := range []*access{p.Permissions.Project, p.Permissions.Group} {
		if a != nil {
			level = max(level, a.Level)
		}
	}
	if level < 30 { // 30 = Developer, the lowest role that may push
		return fmt.Sprintf("GitLab: no push permission (access level %d)", level)
	}
	return ""
}

// checkOnline checks each project's connector, GitHub push access and the Claude proxy.
func checkOnline(fc factoryConfig, home string, cfg config, project string) (issues []string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, name := range slices.Sorted(maps.Keys(fc.Projects)) {
		if project != "" && name != project {
			continue
		}
		p := fc.Projects[name]
		at := "projects." + name + ": "
		if tr, err := newTracker(fc.Connectors[p.Connector], home); err != nil {
			issues = append(issues, at+err.Error())
		} else {
			for _, is := range tr.Check(ctx, p.Key) {
				issues = append(issues, at+is)
			}
		}
		// the permission comes from the API; nothing is pushed
		repo := expand(p.Repo, home, "")
		if is := pushAccess(ctx, repo); is != "" {
			issues = append(issues, at+is)
		}
		acc := cfg.account(repo, home)
		base := cmp.Or(expand(acc.Env["ANTHROPIC_BASE_URL"], home, repo), os.Getenv("ANTHROPIC_BASE_URL"))
		if base == "" {
			continue
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base, nil)
		if resp, err := http.DefaultClient.Do(req); err != nil {
			issues = append(issues, at+"ANTHROPIC_BASE_URL does not answer")
		} else {
			resp.Body.Close()
		}
	}
	return issues
}
