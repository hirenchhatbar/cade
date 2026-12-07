package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// jira is the Jira Cloud connector: REST API v2, plain-text bodies, basic auth.
type jira struct {
	c    connectorConfig // every value expanded
	http *http.Client
}

func newJira(c connectorConfig, home string) *jira {
	x := func(s string) string { return expand(s, home, "") }
	xmap := func(m map[string]string) map[string]string {
		out := make(map[string]string, len(m))
		for k, v := range m {
			out[k] = x(v)
		}
		return out
	}
	c.Type, c.BaseURL, c.Email, c.Token = x(c.Type), strings.TrimRight(x(c.BaseURL), "/"), x(c.Email), x(c.Token)
	c.Users, c.States = xmap(c.Users), xmap(c.States)
	return &jira{c: c, http: &http.Client{Timeout: 30 * time.Second}}
}

// do sends body as JSON and decodes the reply into out; either may be nil.
func (j *jira) do(ctx context.Context, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, j.c.BaseURL+path, r)
	if err != nil {
		return err
	}
	req.SetBasicAuth(j.c.Email, j.c.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := j.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("jira %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(b)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (j *jira) status(state string) (string, error) {
	s, ok := j.c.States[state]
	if !ok {
		return "", fmt.Errorf("jira: state %q has no status", state)
	}
	return s, nil
}

func (j *jira) user(role string) (string, error) {
	u, ok := j.c.Users[role]
	if !ok {
		return "", fmt.Errorf("jira: role %q has no user", role)
	}
	return u, nil
}

// state maps a Jira status back to its workflow state; "" when unmapped.
func (j *jira) state(status string) string {
	for _, k := range slices.Sorted(maps.Keys(j.c.States)) {
		if strings.EqualFold(j.c.States[k], status) {
			return k
		}
	}
	return ""
}

func issuePath(t ticket, rest string) string {
	return "/rest/api/2/issue/" + url.PathEscape(t.Key) + rest
}

var jqlEscape = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

func jqlQuote(s string) string { return `"` + jqlEscape.Replace(s) + `"` }

func (j *jira) Poll(ctx context.Context, project, label string, states []string, role string) ([]ticket, error) {
	if len(states) == 0 {
		return nil, nil
	}
	user, err := j.user(role)
	if err != nil {
		return nil, err
	}
	quoted := make([]string, len(states))
	for i, s := range states {
		st, err := j.status(s)
		if err != nil {
			return nil, err
		}
		quoted[i] = jqlQuote(st)
	}
	jql := fmt.Sprintf("project = %s AND assignee = %s AND status in (%s)", jqlQuote(project), jqlQuote(user), strings.Join(quoted, ", "))
	if label != "" {
		jql += " AND labels = " + jqlQuote(label)
	}
	var ts []ticket
	for token := ""; ; {
		req := map[string]any{"jql": jql, "fields": []string{"summary", "description", "issuetype", "status"}, "maxResults": 100}
		if token != "" {
			req["nextPageToken"] = token
		}
		var res struct {
			Issues []struct {
				Key    string
				Fields struct {
					Summary, Description string
					IssueType            struct{ Name string } `json:"issuetype"`
					Status               struct{ Name string }
				}
			}
			NextPageToken string
		}
		if err := j.do(ctx, "POST", "/rest/api/2/search/jql", req, &res); err != nil {
			return nil, err
		}
		for _, is := range res.Issues {
			t := ticket{Key: is.Key, Type: is.Fields.IssueType.Name, State: j.state(is.Fields.Status.Name),
				Summary: is.Fields.Summary, Description: is.Fields.Description}
			if t.Comments, err = j.comments(ctx, t); err != nil {
				return nil, err
			}
			ts = append(ts, t)
		}
		if token = res.NextPageToken; token == "" {
			return ts, nil
		}
	}
}

func (j *jira) comments(ctx context.Context, t ticket) ([]string, error) {
	var out []string
	for {
		var res struct {
			Comments []struct {
				Author        struct{ DisplayName string }
				Body, Created string
			}
			Total int
		}
		if err := j.do(ctx, "GET", issuePath(t, fmt.Sprintf("/comment?startAt=%d&maxResults=100", len(out))), nil, &res); err != nil {
			return nil, err
		}
		for _, c := range res.Comments {
			out = append(out, fmt.Sprintf("%s (%s):\n%s", c.Author.DisplayName, c.Created, c.Body))
		}
		if len(res.Comments) == 0 || len(out) >= res.Total {
			return out, nil
		}
	}
}

func (j *jira) Move(ctx context.Context, t ticket, state string) error {
	st, err := j.status(state)
	if err != nil {
		return err
	}
	var res struct {
		Transitions []struct {
			ID string
			To struct{ Name string }
		}
	}
	if err := j.do(ctx, "GET", issuePath(t, "/transitions"), nil, &res); err != nil {
		return err
	}
	for _, tr := range res.Transitions {
		if strings.EqualFold(tr.To.Name, st) {
			return j.do(ctx, "POST", issuePath(t, "/transitions"), map[string]any{"transition": map[string]string{"id": tr.ID}}, nil)
		}
	}
	return fmt.Errorf("jira %s: no transition to status %q", t.Key, st)
}

func (j *jira) Assign(ctx context.Context, t ticket, role string) error {
	user, err := j.user(role)
	if err != nil {
		return err
	}
	return j.do(ctx, "PUT", issuePath(t, "/assignee"), map[string]string{"accountId": user}, nil)
}

func (j *jira) Comment(ctx context.Context, t ticket, body string) error {
	return j.do(ctx, "POST", issuePath(t, "/comment"), map[string]string{"body": body}, nil)
}

func (j *jira) MovedBy(ctx context.Context, t ticket, state string) (string, error) {
	st, err := j.status(state)
	if err != nil {
		return "", err
	}
	author := ""
	for n := 0; ; {
		var res struct {
			Values []struct {
				Author struct{ AccountID string }
				Items  []struct{ Field, ToString string }
			}
			Total int
		}
		if err := j.do(ctx, "GET", issuePath(t, fmt.Sprintf("/changelog?startAt=%d&maxResults=100", n)), nil, &res); err != nil {
			return "", err
		}
		for _, h := range res.Values { // oldest first, so the last match wins
			for _, it := range h.Items {
				if it.Field == "status" && strings.EqualFold(it.ToString, st) {
					author = h.Author.AccountID
				}
			}
		}
		if n += len(res.Values); len(res.Values) == 0 || n >= res.Total {
			break
		}
	}
	for _, r := range slices.Sorted(maps.Keys(j.c.Users)) {
		if author != "" && j.c.Users[r] == author {
			return r, nil
		}
	}
	return "", nil
}

func (j *jira) Check(ctx context.Context, project string) (issues []string) {
	if err := j.do(ctx, "GET", "/rest/api/2/myself", nil, nil); err != nil {
		return []string{fmt.Sprintf("jira login %s: %v", j.c.Email, err)}
	}
	key := url.PathEscape(project)
	if err := j.do(ctx, "GET", "/rest/api/2/project/"+key, nil, nil); err != nil {
		return []string{fmt.Sprintf("jira project %s: not found (%v)", project, err)}
	}
	var types []struct{ Statuses []struct{ Name string } }
	if err := j.do(ctx, "GET", "/rest/api/2/project/"+key+"/statuses", nil, &types); err != nil {
		issues = append(issues, fmt.Sprintf("jira project %s statuses: %v", project, err))
	} else {
		have := map[string]bool{}
		for _, ty := range types {
			for _, s := range ty.Statuses {
				have[strings.ToLower(s.Name)] = true
			}
		}
		for _, k := range slices.Sorted(maps.Keys(j.c.States)) {
			if st := j.c.States[k]; !have[strings.ToLower(st)] {
				issues = append(issues, fmt.Sprintf("jira status %q: not found in project %s", st, project))
			}
		}
	}
	for _, r := range slices.Sorted(maps.Keys(j.c.Users)) {
		if err := j.do(ctx, "GET", "/rest/api/2/user?accountId="+url.QueryEscape(j.c.Users[r]), nil, nil); err != nil {
			issues = append(issues, fmt.Sprintf("jira user %s (%s): not found", r, j.c.Users[r]))
		}
	}
	return issues
}
