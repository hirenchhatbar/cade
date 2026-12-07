package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// testJira serves routes ("METHOD /path" -> JSON reply) and records request bodies.
func testJira(t *testing.T, routes map[string]string) (*jira, map[string]string) {
	t.Helper()
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "me@x.io" || p != "tok" {
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		k := r.Method + " " + r.URL.Path
		b, _ := io.ReadAll(r.Body)
		got[k] = string(b)
		reply, ok := routes[k]
		if !ok {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("JIRA_TOKEN", "tok")
	j := newJira(connectorConfig{Type: "jira", BaseURL: srv.URL, Email: "me@x.io", Token: "$JIRA_TOKEN",
		Users:  map[string]string{"claude": "acc-ai", "developer": "acc-dev"},
		States: map[string]string{"plan": "To Plan", "review": "Plan Review", "blocked": "Blocked"}}, "/home/x")
	return j, got
}

func TestJiraPoll(t *testing.T) {
	j, got := testJira(t, map[string]string{
		"POST /rest/api/2/search/jql": `{"issues":[{"key":"MMP-1","fields":{"summary":"S","description":"D","issuetype":{"name":"Story"},"status":{"name":"to plan"}}},
			{"key":"MMP-2","fields":{"summary":"T","description":null,"issuetype":{"name":"Bug"},"status":{"name":"Elsewhere"}}}]}`,
		"GET /rest/api/2/issue/MMP-1/comment": `{"total":1,"comments":[{"author":{"displayName":"Ann"},"created":"2026-01-01","body":"hi"}]}`,
		"GET /rest/api/2/issue/MMP-2/comment": `{"total":0,"comments":[]}`,
	})
	ts, err := j.Poll(context.Background(), "MMP", "api", []string{"plan", "review"}, "claude")
	if err != nil {
		t.Fatal(err)
	}
	var req struct{ JQL string }
	json.Unmarshal([]byte(got["POST /rest/api/2/search/jql"]), &req)
	if want := `project = "MMP" AND assignee = "acc-ai" AND status in ("To Plan", "Plan Review") AND labels = "api"`; req.JQL != want {
		t.Errorf("jql = %q, want %q", req.JQL, want)
	}
	if len(ts) != 2 || ts[0].State != "plan" || ts[0].Type != "Story" || ts[1].State != "" {
		t.Fatalf("tickets = %+v", ts)
	}
	if !slices.Equal(ts[0].Comments, []string{"Ann (2026-01-01):\nhi"}) {
		t.Errorf("comments = %q", ts[0].Comments)
	}
}

func TestJiraMove(t *testing.T) {
	j, got := testJira(t, map[string]string{
		"GET /rest/api/2/issue/MMP-1/transitions":  `{"transitions":[{"id":"11","to":{"name":"To Plan"}},{"id":"21","to":{"name":"Plan Review"}}]}`,
		"POST /rest/api/2/issue/MMP-1/transitions": ``,
	})
	if err := j.Move(context.Background(), ticket{Key: "MMP-1"}, "review"); err != nil {
		t.Fatal(err)
	}
	if b := got["POST /rest/api/2/issue/MMP-1/transitions"]; b != `{"transition":{"id":"21"}}` {
		t.Errorf("body = %s", b)
	}
	if err := j.Move(context.Background(), ticket{Key: "MMP-1"}, "blocked"); err == nil {
		t.Error("move to a status with no transition: no error")
	}
}

func TestJiraMovedBy(t *testing.T) {
	j, _ := testJira(t, map[string]string{
		"GET /rest/api/2/issue/MMP-1/changelog": `{"total":3,"values":[
			{"author":{"accountId":"acc-ai"},"items":[{"field":"status","toString":"Plan Review"}]},
			{"author":{"accountId":"acc-dev"},"items":[{"field":"status","toString":"Plan Review"}]},
			{"author":{"accountId":"acc-ai"},"items":[{"field":"assignee","toString":"Plan Review"}]}]}`,
	})
	if r, err := j.MovedBy(context.Background(), ticket{Key: "MMP-1"}, "review"); err != nil || r != "developer" {
		t.Errorf("MovedBy = %q, %v; want developer", r, err)
	}
	if r, err := j.MovedBy(context.Background(), ticket{Key: "MMP-1"}, "plan"); err != nil || r != "" {
		t.Errorf("MovedBy never moved = %q, %v", r, err)
	}
}

func TestJiraCheck(t *testing.T) {
	j, _ := testJira(t, map[string]string{
		"GET /rest/api/2/myself":               `{}`,
		"GET /rest/api/2/project/MMP":          `{}`,
		"GET /rest/api/2/project/MMP/statuses": `[{"statuses":[{"name":"To Plan"}]},{"statuses":[{"name":"blocked"}]}]`,
		"GET /rest/api/2/user":                 `{}`,
	})
	got := j.Check(context.Background(), "MMP")
	if want := []string{`jira status "Plan Review": not found in project MMP`}; !slices.Equal(got, want) {
		t.Errorf("Check = %q, want %q", got, want)
	}
	j.c.Token = "wrong"
	if got := j.Check(context.Background(), "MMP"); len(got) != 1 || strings.Contains(got[0], "wrong") {
		t.Errorf("Check bad login = %q", got)
	}
}
