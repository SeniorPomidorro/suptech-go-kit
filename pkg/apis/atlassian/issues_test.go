package atlassian

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

func TestDownloadAttachment(t *testing.T) {
	t.Parallel()

	file := strings.Repeat("\x00\xffab", 256*1024) // Exactly 1 MiB.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RawQuery != "redirect=false" ||
			r.Header.Get("Authorization") != "Basic test-token" || r.Header.Get("Accept") != "*/*" {
			t.Errorf("unexpected attachment request: %s %s", r.Method, r.URL)
		}
		switch r.URL.Path {
		case "/rest/api/3/attachment/content/100":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = fmt.Fprint(w, file)
		case "/rest/api/3/attachment/content/101", "/rest/api/3/attachment/content/105":
			if r.URL.Path == "/rest/api/3/attachment/content/101" {
				w.Header().Set("Content-Length", "1048577")
			} else {
				w.(http.Flusher).Flush() // No Content-Length.
			}
			_, _ = fmt.Fprint(w, file, "x")
		case "/rest/api/3/attachment/content/106":
			w.Header().Set("Content-Length", "26214401") // 25 MiB + 1 byte.
		case "/rest/api/3/attachment/content/102":
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		case "/rest/api/3/attachment/content/103":
			http.Error(w, "private content", http.StatusPartialContent)
		case "/rest/api/3/attachment/content/104":
			http.Error(w, "private content", http.StatusForbidden)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithAuth(Auth{Mode: AuthBasicToken, Token: "test-token"}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	issues := client.Issues()
	if data, err := issues.DownloadAttachment(ctx, "101"); err != nil || len(data) != len(file)+1 {
		t.Fatalf("default limit: got %d bytes, err %v", len(data), err)
	}
	if data, err := issues.DownloadAttachment(ctx, "106"); data != nil || !errors.Is(err, ErrAttachmentTooLarge) {
		t.Fatalf("over default limit: got %d bytes, err %v", len(data), err)
	}

	got, err := issues.DownloadAttachment(ctx, "100", 1)
	if err != nil || string(got) != file {
		t.Fatalf("download at limit: got %d bytes, err %v", len(got), err)
	}

	for _, id := range []string{"101", "105"} {
		got, err := issues.DownloadAttachment(ctx, id, 1)
		if got != nil || !errors.Is(err, ErrAttachmentTooLarge) {
			t.Errorf("oversized attachment %s: got %d bytes, err %v", id, len(got), err)
		}
	}
	for id, status := range map[string]int{"102": 303, "103": 206, "104": 403} {
		got, err := issues.DownloadAttachment(ctx, id)
		var apiErr *transport.APIError
		if got != nil || !errors.As(err, &apiErr) || apiErr.StatusCode != status || strings.Contains(err.Error(), "private content") {
			t.Errorf("attachment %s: expected HTTP %d without content, got %x, err %v", id, status, got, err)
		}
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := issues.DownloadAttachment(cancelled, "100"); !errors.Is(err, context.Canceled) {
		t.Errorf("expected cancellation, got %v", err)
	}
}

func TestDownloadAttachmentValidation(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("invalid download reached Jira")
	}))
	defer srv.Close()
	client, err := NewClient(WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Issues().DownloadAttachment(context.Background(), "100", 1, 2); err == nil {
		t.Error("accepted multiple size limits")
	}
	for _, tc := range []struct {
		id    string
		limit int64
	}{
		{"", 1}, {"../100", 1}, {"https://example.org", 1}, {"0", 1},
		{"100", 0}, {"100", -1}, {"100", math.MaxInt64},
	} {
		if _, err := client.Issues().DownloadAttachment(context.Background(), tc.id, tc.limit); err == nil {
			t.Errorf("accepted id %q, limit %d", tc.id, tc.limit)
		}
	}
}

func TestFindIssuesFetchAll(t *testing.T) {
	t.Parallel()

	var requestCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		if r.URL.Path != "/rest/api/3/search/jql" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.Error(w, "bad path", http.StatusBadRequest)
			return
		}

		var payload struct {
			NextPageToken string   `json:"nextPageToken"`
			MaxResults    int      `json:"maxResults"`
			Fields        []string `json:"fields"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if payload.MaxResults != 2 {
			t.Errorf("unexpected maxResults: %d", payload.MaxResults)
			http.Error(w, "bad maxResults", http.StatusBadRequest)
			return
		}
		if len(payload.Fields) != 1 || payload.Fields[0] != "*all" {
			t.Errorf("unexpected fields: %v", payload.Fields)
			http.Error(w, "bad fields", http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if payload.NextPageToken == "" {
			_, _ = w.Write([]byte(`{"nextPageToken":"page2token","issues":[{"id":"1","key":"ABC-1"},{"id":"2","key":"ABC-2"}]}`))
			return
		}
		if payload.NextPageToken != "page2token" {
			t.Errorf("unexpected nextPageToken: %q", payload.NextPageToken)
			http.Error(w, "bad token", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"isLast":true,"issues":[{"id":"3","key":"ABC-3"}]}`))
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	result, err := client.Issues().FindIssues(context.Background(), "project = ABC", &FindIssuesOptions{
		PageSize: 2,
		FetchAll: true,
	})
	if err != nil {
		t.Fatalf("FindIssues: %v", err)
	}

	if len(result.Issues) != 3 {
		t.Fatalf("expected 3 issues, got %d", len(result.Issues))
	}
	if !result.IsLast {
		t.Fatal("expected result.IsLast to be true")
	}
	if got := requestCount.Load(); got != 2 {
		t.Fatalf("expected 2 paginated requests, got %d", got)
	}
}

func TestManageTagsReplace(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode payload: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		fields, ok := payload["fields"].(map[string]any)
		if !ok {
			t.Error("fields block is required")
			http.Error(w, "missing fields", http.StatusBadRequest)
			return
		}
		labels, ok := fields["labels"].([]any)
		if !ok {
			t.Error("labels block is required")
			http.Error(w, "missing labels", http.StatusBadRequest)
			return
		}
		if len(labels) != 2 {
			t.Errorf("unexpected labels len: %d", len(labels))
			http.Error(w, "bad labels", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	err = client.Issues().ManageTags(context.Background(), "ABC-1", nil, nil, []string{"backend", "urgent"})
	if err != nil {
		t.Fatalf("ManageTags: %v", err)
	}
}

func TestCreateIssue(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/api/3/issue" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.Error(w, "bad path", http.StatusBadRequest)
			return
		}
		if r.Method != http.MethodPost {
			t.Errorf("unexpected method: %s", r.Method)
			http.Error(w, "bad method", http.StatusBadRequest)
			return
		}

		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode payload: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		fields, ok := payload["fields"].(map[string]any)
		if !ok {
			t.Error("fields block missing")
			http.Error(w, "missing fields", http.StatusBadRequest)
			return
		}
		if fields["summary"] != "New task" {
			t.Errorf("unexpected summary: %v", fields["summary"])
			http.Error(w, "bad summary", http.StatusBadRequest)
			return
		}
		project, ok := fields["project"].(map[string]any)
		if !ok {
			t.Error("project block missing")
			http.Error(w, "missing project", http.StatusBadRequest)
			return
		}
		if project["key"] != "PROJ" {
			t.Errorf("unexpected project key: %v", project["key"])
			http.Error(w, "bad project", http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"10001","key":"PROJ-1","self":"https://example.atlassian.net/rest/api/3/issue/10001"}`))
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	created, err := client.Issues().CreateIssue(context.Background(), &CreateIssueRequest{
		Fields: map[string]any{
			"summary":   "New task",
			"project":   map[string]any{"key": "PROJ"},
			"issuetype": map[string]any{"name": "Task"},
		},
	})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	if created.Key != "PROJ-1" {
		t.Fatalf("unexpected key: %q", created.Key)
	}
	if created.ID != "10001" {
		t.Fatalf("unexpected id: %q", created.ID)
	}
}

func TestCreateIssueWithADF(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Fields struct {
				Description json.RawMessage `json:"description"`
			} `json:"fields"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode payload: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}

		var doc struct {
			Type    string `json:"type"`
			Version int    `json:"version"`
		}
		if err := json.Unmarshal(payload.Fields.Description, &doc); err != nil {
			t.Errorf("unmarshal ADF: %v", err)
			http.Error(w, "bad adf", http.StatusBadRequest)
			return
		}
		if doc.Type != "doc" || doc.Version != 1 {
			t.Errorf("expected ADF doc, got type=%q version=%d", doc.Type, doc.Version)
			http.Error(w, "bad adf header", http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"10002","key":"PROJ-2"}`))
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	created, err := client.Issues().CreateIssue(context.Background(), &CreateIssueRequest{
		Fields: map[string]any{
			"summary":     "Task with description",
			"project":     map[string]any{"key": "PROJ"},
			"issuetype":   map[string]any{"name": "Task"},
			"description": TextToADF("Task description\nSecond line"),
		},
	})
	if err != nil {
		t.Fatalf("CreateIssue with ADF: %v", err)
	}
	if created.Key != "PROJ-2" {
		t.Fatalf("unexpected key: %q", created.Key)
	}
}

func TestCreateIssueValidation(t *testing.T) {
	t.Parallel()

	client, err := NewClient(WithBaseURL("https://example.com"), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	if _, err := client.Issues().CreateIssue(context.Background(), nil); err == nil {
		t.Fatalf("expected error for nil body")
	}
}

func TestUpdateIssueFields(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/api/3/issue/PROJ-1" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.Error(w, "bad path", http.StatusBadRequest)
			return
		}
		if r.Method != http.MethodPut {
			t.Errorf("unexpected method: %s", r.Method)
			http.Error(w, "bad method", http.StatusBadRequest)
			return
		}

		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode payload: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		fields, ok := payload["fields"].(map[string]any)
		if !ok {
			t.Error("fields block missing")
			http.Error(w, "missing fields", http.StatusBadRequest)
			return
		}
		if fields["summary"] != "Updated title" {
			t.Errorf("unexpected summary: %v", fields["summary"])
			http.Error(w, "bad summary", http.StatusBadRequest)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Issues().UpdateIssue(context.Background(), "PROJ-1", &UpdateIssueRequest{
		Fields: map[string]any{
			"summary": "Updated title",
		},
	}, nil)
	if err != nil {
		t.Fatalf("UpdateIssue: %v", err)
	}
}

func TestUpdateIssueWithReturnIssue(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("returnIssue") != "true" {
			t.Errorf("expected returnIssue=true, got %q", r.URL.Query().Get("returnIssue"))
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		if r.URL.Query().Get("notifyUsers") != "false" {
			t.Errorf("expected notifyUsers=false, got %q", r.URL.Query().Get("notifyUsers"))
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"10001","key":"PROJ-1","fields":{"summary":"Updated"}}`))
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	notify := false
	issue, err := client.Issues().UpdateIssue(context.Background(), "PROJ-1", &UpdateIssueRequest{
		Fields: map[string]any{"summary": "Updated"},
	}, &UpdateIssueOptions{
		NotifyUsers: &notify,
		ReturnIssue: true,
	})
	if err != nil {
		t.Fatalf("UpdateIssue: %v", err)
	}
	if issue == nil {
		t.Fatalf("expected issue to be returned")
	}
	if issue.Key != "PROJ-1" {
		t.Fatalf("unexpected key: %q", issue.Key)
	}
}

func TestUpdateIssueWithADF(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Fields struct {
				Description json.RawMessage `json:"description"`
			} `json:"fields"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode payload: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}

		var doc struct {
			Type    string `json:"type"`
			Version int    `json:"version"`
			Content []struct {
				Type    string `json:"type"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"content"`
		}
		if err := json.Unmarshal(payload.Fields.Description, &doc); err != nil {
			t.Errorf("unmarshal ADF: %v", err)
			http.Error(w, "bad adf", http.StatusBadRequest)
			return
		}
		if doc.Type != "doc" || doc.Version != 1 {
			t.Errorf("unexpected ADF doc: type=%q version=%d", doc.Type, doc.Version)
			http.Error(w, "bad adf header", http.StatusBadRequest)
			return
		}
		if len(doc.Content) != 2 {
			t.Errorf("expected 2 paragraphs, got %d", len(doc.Content))
			http.Error(w, "bad paragraphs", http.StatusBadRequest)
			return
		}
		if doc.Content[0].Content[0].Text != "First paragraph" {
			t.Errorf("unexpected first paragraph: %q", doc.Content[0].Content[0].Text)
			http.Error(w, "bad p0", http.StatusBadRequest)
			return
		}
		if doc.Content[1].Content[0].Text != "Second paragraph" {
			t.Errorf("unexpected second paragraph: %q", doc.Content[1].Content[0].Text)
			http.Error(w, "bad p1", http.StatusBadRequest)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Issues().UpdateIssue(context.Background(), "PROJ-1", &UpdateIssueRequest{
		Fields: map[string]any{
			"description": TextToADF("First paragraph\nSecond paragraph"),
		},
	}, nil)
	if err != nil {
		t.Fatalf("UpdateIssue with ADF: %v", err)
	}
}

func TestUpdateIssueUpdateOperations(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode payload: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		update, ok := payload["update"].(map[string]any)
		if !ok {
			t.Error("update block missing")
			http.Error(w, "missing update", http.StatusBadRequest)
			return
		}
		labels, ok := update["labels"].([]any)
		if !ok {
			t.Error("labels ops missing")
			http.Error(w, "missing labels", http.StatusBadRequest)
			return
		}
		if len(labels) != 1 {
			t.Errorf("expected 1 label op, got %d", len(labels))
			http.Error(w, "bad labels", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Issues().UpdateIssue(context.Background(), "PROJ-1", &UpdateIssueRequest{
		Update: map[string][]any{
			"labels": {map[string]string{"add": "critical"}},
		},
	}, nil)
	if err != nil {
		t.Fatalf("UpdateIssue with operations: %v", err)
	}
}

func TestUpdateIssueValidation(t *testing.T) {
	t.Parallel()

	client, err := NewClient(WithBaseURL("https://example.com"), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	if _, err := client.Issues().UpdateIssue(context.Background(), "", nil, nil); err == nil {
		t.Fatalf("expected error for empty ticket key")
	}
	if _, err := client.Issues().UpdateIssue(context.Background(), "PROJ-1", nil, nil); err == nil {
		t.Fatalf("expected error for nil body")
	}
}

func TestGetTransitions(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected method: %s", r.Method)
			http.Error(w, "bad method", http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/rest/api/3/issue/ABC-1/transitions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.Error(w, "bad path", http.StatusBadRequest)
			return
		}
		if got := r.URL.Query().Get("includeUnavailableTransitions"); got != "true" {
			t.Errorf("unexpected includeUnavailableTransitions: %q", got)
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"transitions":[{"id":"11","name":"Reopen","to":{"id":"5","name":"Reopened"},"isAvailable":true}]}`))
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	list, err := client.Issues().GetTransitions(context.Background(), "ABC-1", &GetTransitionsOptions{
		IncludeUnavailableTransitions: true,
	})
	if err != nil {
		t.Fatalf("GetTransitions: %v", err)
	}
	if len(list.Transitions) != 1 || list.Transitions[0].ID != "11" || list.Transitions[0].To.Name != "Reopened" {
		t.Fatalf("unexpected transitions: %+v", list.Transitions)
	}
	// Without Expand="transitions.fields" the upstream omits per-field
	// metadata; the parser must keep Fields nil so callers can rely on
	// `len(Fields)==0` to gate UI rendering of transition screens.
	if got := list.Transitions[0].Fields; got != nil {
		t.Fatalf("expected Fields to be nil without expand, got: %+v", got)
	}
}

func TestGetTransitionsExpandsFields(t *testing.T) {
	t.Parallel()

	const respBody = `{
		"expand": "transitions",
		"transitions": [
			{
				"id": "91",
				"name": "Identified as an Incident",
				"to": {"id": "10482", "name": "Active"},
				"hasScreen": true,
				"isAvailable": true,
				"fields": {
					"summary": {
						"required": true,
						"name": "Summary",
						"key": "summary",
						"operations": ["set"],
						"schema": {"type": "string", "system": "summary"},
						"hasDefaultValue": false
					},
					"priority": {
						"required": true,
						"name": "Priority",
						"key": "priority",
						"operations": ["set"],
						"schema": {"type": "priority", "system": "priority"},
						"allowedValues": [
							{"id": "1", "name": "Highest"},
							{"id": "3", "name": "Medium"}
						]
					},
					"assignee": {
						"required": false,
						"name": "Assignee",
						"key": "assignee",
						"operations": ["set"],
						"schema": {"type": "user", "system": "assignee"},
						"autoCompleteUrl": "https://x.atlassian.net/rest/api/2/user/assignable/search?issueKey=ABC-1&username="
					},
					"customfield_10090": {
						"required": true,
						"name": "Affected services",
						"key": "customfield_10090",
						"operations": ["add", "set", "remove"],
						"schema": {
							"type": "array",
							"items": "option",
							"custom": "com.atlassian.jira.plugin.system.customfieldtypes:multiselect",
							"customId": 10090
						},
						"allowedValues": [
							{"id": "10100", "value": "billing"},
							{"id": "10101", "value": "checkout"}
						]
					}
				}
			}
		]
	}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("expand"); got != "transitions.fields" {
			t.Errorf("unexpected expand: %q", got)
			http.Error(w, "bad expand", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(respBody))
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	list, err := client.Issues().GetTransitions(context.Background(), "ABC-1", &GetTransitionsOptions{
		Expand: "transitions.fields",
	})
	if err != nil {
		t.Fatalf("GetTransitions: %v", err)
	}
	if len(list.Transitions) != 1 {
		t.Fatalf("expected 1 transition, got %d", len(list.Transitions))
	}
	tr := list.Transitions[0]
	if !tr.HasScreen {
		t.Fatalf("expected HasScreen=true")
	}
	if len(tr.Fields) != 4 {
		t.Fatalf("expected 4 fields, got %d: %+v", len(tr.Fields), tr.Fields)
	}

	summary, ok := tr.Fields["summary"]
	if !ok {
		t.Fatalf("missing summary field")
	}
	if !summary.Required || summary.Schema.Type != "string" || summary.Schema.System != "summary" {
		t.Fatalf("unexpected summary field: %+v", summary)
	}

	priority := tr.Fields["priority"]
	if priority.Schema.Type != "priority" || len(priority.AllowedValues) != 2 {
		t.Fatalf("unexpected priority field: %+v", priority)
	}
	if priority.AllowedValues[0].ID != "1" || priority.AllowedValues[0].Name != "Highest" {
		t.Fatalf("unexpected priority allowedValues: %+v", priority.AllowedValues)
	}

	assignee := tr.Fields["assignee"]
	if assignee.Schema.Type != "user" || assignee.Required {
		t.Fatalf("unexpected assignee field: %+v", assignee)
	}
	if assignee.AutoCompleteURL == "" {
		t.Fatalf("expected autoCompleteUrl to be parsed for assignee")
	}

	multi := tr.Fields["customfield_10090"]
	if multi.Schema.Type != "array" || multi.Schema.Items != "option" {
		t.Fatalf("unexpected multiselect schema: %+v", multi.Schema)
	}
	if multi.Schema.CustomID != 10090 {
		t.Fatalf("expected customId=10090, got %d", multi.Schema.CustomID)
	}
	if len(multi.AllowedValues) != 2 || multi.AllowedValues[0].Value != "billing" {
		t.Fatalf("unexpected option allowedValues: %+v", multi.AllowedValues)
	}
}

func TestDoTransition(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("unexpected method: %s", r.Method)
			http.Error(w, "bad method", http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/rest/api/3/issue/ABC-1/transitions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.Error(w, "bad path", http.StatusBadRequest)
			return
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode payload: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		transition, ok := payload["transition"].(map[string]any)
		if !ok {
			t.Error("transition block is required")
			http.Error(w, "missing transition", http.StatusBadRequest)
			return
		}
		if id, _ := transition["id"].(string); id != "31" {
			t.Errorf("unexpected transition id: %q", id)
			http.Error(w, "bad transition id", http.StatusBadRequest)
			return
		}
		if _, ok := payload["fields"].(map[string]any); !ok {
			t.Error("fields block is required")
			http.Error(w, "missing fields", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	err = client.Issues().DoTransition(context.Background(), "ABC-1", &DoTransitionRequest{
		TransitionID: "31",
		Fields:       map[string]any{"resolution": map[string]string{"name": "Done"}},
	})
	if err != nil {
		t.Fatalf("DoTransition: %v", err)
	}
}

func TestTransitionsValidation(t *testing.T) {
	t.Parallel()

	client, err := NewClient(WithBaseURL("https://example.com"), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	if _, err := client.Issues().GetTransitions(context.Background(), "", nil); err == nil {
		t.Fatalf("expected error for empty ticket key")
	}
	if err := client.Issues().DoTransition(context.Background(), "", &DoTransitionRequest{TransitionID: "1"}); err == nil {
		t.Fatalf("expected error for empty ticket key")
	}
	if err := client.Issues().DoTransition(context.Background(), "PROJ-1", nil); err == nil {
		t.Fatalf("expected error for nil body")
	}
	if err := client.Issues().DoTransition(context.Background(), "PROJ-1", &DoTransitionRequest{}); err == nil {
		t.Fatalf("expected error for empty transition id")
	}
}


func TestGetChangelogFetchesAllPages(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/rest/api/3/issue/INC-1/changelog" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("startAt") {
		case "0":
			_, _ = w.Write([]byte(`{"values":[{"id":"1","created":"2026-10-15T14:16:41.000+0400","items":[{"field":"status","fromString":"Investigating","toString":"Active"}]}],"isLast":false}`))
		case "1":
			_, _ = w.Write([]byte(`{"values":[{"id":"2","created":"2026-10-15T14:25:00.000+0400","items":[{"field":"status","fromString":"Active","toString":"Stable"}]}],"isLast":true}`))
		default:
			t.Errorf("unexpected startAt: %q", r.URL.Query().Get("startAt"))
			http.Error(w, "bad startAt", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	entries, err := client.Issues().GetChangelog(context.Background(), "INC-1")
	if err != nil {
		t.Fatalf("GetChangelog: %v", err)
	}
	if len(entries) != 2 || entries[1].Items[0].ToString != "Stable" || entries[0].Created != "2026-10-15T14:16:41.000+0400" {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

func TestGetChangelogMaxPagesExceeded(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"values":[{"id":"1","created":"2026-10-15T14:16:41.000+0400"}],"isLast":false}`))
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Issues().GetChangelog(context.Background(), "INC-1")
	if err == nil || !strings.Contains(err.Error(), "max pages") {
		t.Fatalf("expected max pages error, got: %v", err)
	}
	if got := requests.Load(); got != defaultMaxPages {
		t.Fatalf("expected %d requests, got %d", defaultMaxPages, got)
	}
}

func TestCreateCommentADF(t *testing.T) {
	t.Parallel()

	var (
		mu          sync.Mutex
		gotPayloads []map[string]any
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/rest/api/3/issue/PROJ-1/comment" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode payload: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		mu.Lock()
		gotPayloads = append(gotPayloads, payload)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"100"}`))
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	if _, err := client.Issues().CreateCommentADF(context.Background(), "", PlainTextToADF("hi"), false); err == nil {
		t.Fatal("expected error for empty ticket key")
	}
	for _, badBody := range []json.RawMessage{
		nil,
		json.RawMessage("   "),
		json.RawMessage("null"),
		json.RawMessage(`"str"`),
		json.RawMessage("[]"),
		json.RawMessage("{}{}"),
		json.RawMessage("{bad"),
	} {
		if _, err := client.Issues().CreateCommentADF(context.Background(), "PROJ-1", badBody, false); err == nil {
			t.Fatalf("expected error for invalid body %q", string(badBody))
		}
	}

	c1, err := client.Issues().CreateCommentADF(context.Background(), "PROJ-1", MentionParagraphADF("acc-1", "Alice", " please check"), false, nil, WithCommentVisibility("role", "Administrators"))
	if err != nil {
		t.Fatalf("CreateCommentADF mention: %v", err)
	}
	if c1.ID != "100" {
		t.Fatalf("expected comment ID 100, got %q", c1.ID)
	}

	c2, err := client.Issues().CreateCommentADF(context.Background(), " PROJ-1 ", PlainTextToADF("slack_channel dry_run"), true)
	if err != nil {
		t.Fatalf("CreateCommentADF plain internal: %v", err)
	}
	if c2.ID != "100" {
		t.Fatalf("expected comment ID 100, got %q", c2.ID)
	}

	// Leading Unicode space trimmed before JSON validation must also marshal cleanly.
	if _, err := client.Issues().CreateCommentADF(context.Background(), "PROJ-1", json.RawMessage("\u00a0{\"type\":\"doc\",\"version\":1,\"content\":[]}"), false); err != nil {
		t.Fatalf("CreateCommentADF unicode whitespace: %v", err)
	}

	mu.Lock()
	payloads := append([]map[string]any(nil), gotPayloads...)
	mu.Unlock()

	if len(payloads) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(payloads))
	}
	rawBody0, _ := json.Marshal(payloads[0]["body"])
	if got := ADFToText(rawBody0); got != "@Alice please check" {
		t.Fatalf("unexpected mention comment text: %q", got)
	}
	if _, hasProps := payloads[0]["properties"]; hasProps {
		t.Fatalf("expected no properties on public comment, got %+v", payloads[0]["properties"])
	}
	vis, _ := payloads[0]["visibility"].(map[string]any)
	if vis["type"] != "role" || vis["value"] != "Administrators" {
		t.Fatalf("expected visibility option applied, got %+v", payloads[0]["visibility"])
	}

	rawBody1, _ := json.Marshal(payloads[1]["body"])
	if got := ADFToText(rawBody1); got != "slack_channel dry_run" {
		t.Fatalf("unexpected plain comment text: %q", got)
	}
	props1, ok := payloads[1]["properties"].([]any)
	if !ok || len(props1) != 1 {
		t.Fatalf("expected 1 internal property, got %+v", payloads[1]["properties"])
	}
	propMap, ok := props1[0].(map[string]any)
	if !ok || propMap["key"] != "sd.public.comment" {
		t.Fatalf("expected sd.public.comment property, got %+v", props1[0])
	}
	propVal, ok := propMap["value"].(map[string]any)
	if !ok || propVal["internal"] != true {
		t.Fatalf("expected internal=true property value, got %+v", propMap["value"])
	}
}

func TestCreateComment(t *testing.T) {
	t.Parallel()

	var (
		mu         sync.Mutex
		gotPayload map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/rest/api/3/issue/PROJ-2/comment" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		var p map[string]any
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Errorf("decode payload: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		mu.Lock()
		gotPayload = p
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"200"}`))
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	if _, err := client.Issues().CreateComment(context.Background(), "", "", false); err == nil || !strings.Contains(err.Error(), "ticket key") {
		t.Fatalf("expected ticket key error first, got: %v", err)
	}
	if _, err := client.Issues().CreateComment(context.Background(), "PROJ-2", "   ", false); err == nil || !strings.Contains(err.Error(), "comment text") {
		t.Fatalf("expected comment text error, got: %v", err)
	}

	c, err := client.Issues().CreateComment(context.Background(), " PROJ-2 ", "*bold* dry_run", true, WithCommentProperty("k", "v"))
	if err != nil {
		t.Fatalf("CreateComment: %v", err)
	}
	if c.ID != "200" {
		t.Fatalf("expected comment ID 200, got %q", c.ID)
	}

	mu.Lock()
	payload := gotPayload
	mu.Unlock()

	rawBody, _ := json.Marshal(payload["body"])
	if got := ADFToText(rawBody); got != "*bold* dry_run" {
		t.Fatalf("expected markup preserved through TextToADF, got %q", got)
	}
	props, ok := payload["properties"].([]any)
	if !ok || len(props) != 2 {
		t.Fatalf("expected internal + custom property, got %+v", payload["properties"])
	}
	p0, _ := props[0].(map[string]any)
	p1, _ := props[1].(map[string]any)
	if p0["key"] != "sd.public.comment" || p1["key"] != "k" || p1["value"] != "v" {
		t.Fatalf("unexpected comment properties: %+v", props)
	}
}

func TestFindIssuesMaxPagesAndTokenCycle(t *testing.T) {
	t.Parallel()

	t.Run("max_pages_exceeded", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"nextPageToken":"tok-%d","issues":[{"id":"%d","key":"ABC-%d"}]}`, n, n, n)
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		_, err = client.Issues().FindIssues(context.Background(), "project = ABC", &FindIssuesOptions{
			FetchAll: true,
			MaxPages: 2,
		})
		if err == nil || !strings.Contains(err.Error(), "max pages (2)") {
			t.Fatalf("expected max pages error, got: %v", err)
		}
		if got := requests.Load(); got != 2 {
			t.Fatalf("expected 2 requests before stopping, got %d", got)
		}
	})

	t.Run("exact_max_pages_succeeds_on_is_last", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				_, _ = w.Write([]byte(`{"nextPageToken":"tok-2","issues":[{"id":"1","key":"ABC-1"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"isLast":true,"nextPageToken":"tok-ignored","issues":[{"id":"2","key":"ABC-2"}]}`))
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		res, err := client.Issues().FindIssues(context.Background(), "project = ABC", &FindIssuesOptions{
			FetchAll: true,
			MaxPages: 2,
		})
		if err != nil {
			t.Fatalf("expected success at exact MaxPages=2, got: %v", err)
		}
		if len(res.Issues) != 2 || !res.IsLast || requests.Load() != 2 {
			t.Fatalf("unexpected result: issues=%d isLast=%v requests=%d", len(res.Issues), res.IsLast, requests.Load())
		}
	})

	t.Run("max_pages_one_boundary_and_fetch_all_false", func(t *testing.T) {
		t.Parallel()

		srvLast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"isLast":true,"issues":[{"id":"1","key":"ABC-1"}]}`))
		}))
		defer srvLast.Close()

		cLast, err := NewClient(WithBaseURL(srvLast.URL), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}
		res, err := cLast.Issues().FindIssues(context.Background(), "project = ABC", &FindIssuesOptions{FetchAll: true, MaxPages: 1})
		if err != nil || len(res.Issues) != 1 || !res.IsLast {
			t.Fatalf("MaxPages=1 with isLast=true failed: res=%+v err=%v", res, err)
		}

		var moreReqs atomic.Int32
		srvMore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			moreReqs.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"isLast":false,"nextPageToken":"tok-2","issues":[{"id":"1","key":"ABC-1"}]}`))
		}))
		defer srvMore.Close()

		cMore, err := NewClient(WithBaseURL(srvMore.URL), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}
		// FetchAll=false ignores MaxPages=1.
		single, err := cMore.Issues().FindIssues(context.Background(), "project = ABC", &FindIssuesOptions{FetchAll: false, MaxPages: 1})
		if err != nil || len(single.Issues) != 1 {
			t.Fatalf("FetchAll=false with MaxPages=1 failed: res=%+v err=%v", single, err)
		}
		// FetchAll=true fails on page 1 when more pages exist and MaxPages=1.
		_, err = cMore.Issues().FindIssues(context.Background(), "project = ABC", &FindIssuesOptions{FetchAll: true, MaxPages: 1})
		if err == nil || !strings.Contains(err.Error(), "max pages (1)") {
			t.Fatalf("expected MaxPages=1 error, got: %v", err)
		}
		if moreReqs.Load() != 2 {
			t.Fatalf("expected 2 total requests, got %d", moreReqs.Load())
		}
	})

	t.Run("repeated_initial_token_returns_error", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"nextPageToken":"init-tok","issues":[{"id":"1","key":"ABC-1"}]}`))
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		_, err = client.Issues().FindIssues(context.Background(), "project = ABC", &FindIssuesOptions{
			FetchAll:      true,
			NextPageToken: " init-tok ",
		})
		if err == nil || !strings.Contains(err.Error(), "repeated nextPageToken") {
			t.Fatalf("expected repeated initial token error, got: %v", err)
		}
		if requests.Load() != 1 {
			t.Fatalf("expected 1 request before initial token repeat stop, got %d", requests.Load())
		}
	})

	t.Run("token_cycle_three_pages_returns_error", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch n {
			case 1:
				_, _ = w.Write([]byte(`{"nextPageToken":"tok-1","issues":[{"id":"1","key":"ABC-1"}]}`))
			case 2:
				_, _ = w.Write([]byte(`{"nextPageToken":"tok-2","issues":[{"id":"2","key":"ABC-2"}]}`))
			default:
				_, _ = w.Write([]byte(`{"nextPageToken":"tok-1","issues":[{"id":"3","key":"ABC-3"}]}`))
			}
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		_, err = client.Issues().FindIssues(context.Background(), "project = ABC", &FindIssuesOptions{
			FetchAll: true,
		})
		if err == nil || !strings.Contains(err.Error(), "repeated nextPageToken") {
			t.Fatalf("expected repeated token error, got: %v", err)
		}
		if requests.Load() != 3 {
			t.Fatalf("expected 3 requests before cycle stop, got %d", requests.Load())
		}
	})

	t.Run("empty_intermediate_page_continues", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				_, _ = w.Write([]byte(`{"isLast":false,"nextPageToken":"tok-2","issues":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"isLast":true,"issues":[{"id":"2","key":"ABC-2"}]}`))
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		res, err := client.Issues().FindIssues(context.Background(), "project = ABC", &FindIssuesOptions{FetchAll: true})
		if err != nil {
			t.Fatalf("expected empty intermediate page to continue, got: %v", err)
		}
		if len(res.Issues) != 1 || res.Issues[0].Key != "ABC-2" || !res.IsLast || requests.Load() != 2 {
			t.Fatalf("unexpected result: %+v requests=%d", res, requests.Load())
		}
	})

	t.Run("negative_max_pages_uses_default", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				_, _ = w.Write([]byte(`{"nextPageToken":"tok-2","issues":[{"id":"1","key":"ABC-1"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"isLast":true,"issues":[{"id":"2","key":"ABC-2"}]}`))
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		res, err := client.Issues().FindIssues(context.Background(), "project = ABC", &FindIssuesOptions{
			FetchAll: true,
			MaxPages: -1,
		})
		if err != nil || len(res.Issues) != 2 || !res.IsLast || requests.Load() != 2 {
			t.Fatalf("expected default max pages to succeed, got res=%+v requests=%d err=%v", res, requests.Load(), err)
		}
	})
}

func TestIssuesService_IssueProperties(t *testing.T) {
	t.Parallel()

	t.Run("get_set_delete_roundtrip", func(t *testing.T) {
		t.Parallel()

		var gotMethod, gotPath, gotContentType string
		var gotBody []byte
		statusCode := http.StatusOK
		respBody := `{"key":"example.settings","value":{"theme":"dark","enabled":true}}`

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			gotContentType = r.Header.Get("Content-Type")
			var err error
			gotBody, err = io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read body: %v", err)
			}
			w.WriteHeader(statusCode)
			if respBody != "" {
				_, _ = w.Write([]byte(respBody))
			}
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New(transport.WithRetry(transport.RetryConfig{MaxAttempts: 1}))))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		prop, err := client.Issues().GetIssueProperty(context.Background(), "PROJ-123", "example.settings")
		if err != nil {
			t.Fatalf("GetIssueProperty: %v", err)
		}
		if gotMethod != http.MethodGet || gotPath != "/rest/api/3/issue/PROJ-123/properties/example.settings" {
			t.Fatalf("unexpected GET request: %s %s", gotMethod, gotPath)
		}
		if prop.Key != "example.settings" {
			t.Fatalf("unexpected property key: %q", prop.Key)
		}
		var state struct {
			Theme   string `json:"theme"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.Unmarshal(prop.Value, &state); err != nil {
			t.Fatalf("unmarshal property value: %v", err)
		}
		if state.Theme != "dark" || !state.Enabled {
			t.Fatalf("unexpected property value: %+v", state)
		}

		// PUT returns 201 Created on first set and 200 OK on update.
		for _, code := range []int{http.StatusCreated, http.StatusOK} {
			statusCode = code
			respBody = ""
			err = client.Issues().SetIssueProperty(context.Background(), "PROJ-123", "example.settings", map[string]string{"theme": "light"})
			if err != nil {
				t.Fatalf("SetIssueProperty (HTTP %d): %v", code, err)
			}
			if gotMethod != http.MethodPut || gotPath != "/rest/api/3/issue/PROJ-123/properties/example.settings" {
				t.Fatalf("unexpected PUT request: %s %s", gotMethod, gotPath)
			}
			if gotContentType != "application/json" {
				t.Fatalf("unexpected content-type: %q", gotContentType)
			}
			if string(gotBody) != `{"theme":"light"}` {
				t.Fatalf("unexpected PUT body: %s", string(gotBody))
			}
		}

		statusCode = http.StatusNoContent
		respBody = ""
		if err := client.Issues().DeleteIssueProperty(context.Background(), "PROJ-123", "example.settings"); err != nil {
			t.Fatalf("DeleteIssueProperty: %v", err)
		}
		if gotMethod != http.MethodDelete || gotPath != "/rest/api/3/issue/PROJ-123/properties/example.settings" {
			t.Fatalf("unexpected DELETE request: %s %s", gotMethod, gotPath)
		}
	})

	t.Run("not_found_returns_api_error_404", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errorMessages":["Property does not exist"]}`))
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New(transport.WithRetry(transport.RetryConfig{MaxAttempts: 1}))))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		_, err = client.Issues().GetIssueProperty(context.Background(), "PROJ-123", "missing.prop")
		var apiErr *transport.APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 APIError on GET, got: %v", err)
		}

		err = client.Issues().DeleteIssueProperty(context.Background(), "PROJ-123", "missing.prop")
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 APIError on DELETE, got: %v", err)
		}
	})

	t.Run("validation_rejects_invalid_inputs_without_http_call", func(t *testing.T) {
		t.Parallel()

		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		var nilPtr *struct{ A string }
		oversized := map[string]string{"blob": strings.Repeat("a", MaxIssuePropertyBytes)}

		if _, err := client.Issues().GetIssueProperty(context.Background(), " ", "k"); err == nil {
			t.Fatal("expected error for blank ticketKey on GET")
		}
		if _, err := client.Issues().GetIssueProperty(context.Background(), "INC-1", " "); err == nil {
			t.Fatal("expected error for blank propertyKey on GET")
		}
		if err := client.Issues().SetIssueProperty(context.Background(), " ", "k", map[string]string{"a": "b"}); err == nil {
			t.Fatal("expected error for blank ticketKey on SET")
		}
		if err := client.Issues().SetIssueProperty(context.Background(), "INC-1", " ", map[string]string{"a": "b"}); err == nil {
			t.Fatal("expected error for blank propertyKey on SET")
		}
		if err := client.Issues().SetIssueProperty(context.Background(), "INC-1", "k", nil); err == nil {
			t.Fatal("expected error for nil value on SET")
		}
		if err := client.Issues().SetIssueProperty(context.Background(), "INC-1", "k", nilPtr); err == nil {
			t.Fatal("expected error for typed nil pointer on SET")
		}
		if err := client.Issues().SetIssueProperty(context.Background(), "INC-1", "k", oversized); err == nil {
			t.Fatal("expected error for oversized value on SET")
		}
		if err := client.Issues().SetIssueProperty(context.Background(), "INC-1", strings.Repeat("é", 128), true); err == nil {
			t.Fatal("expected error for a 256-byte property key")
		}
		if err := client.Issues().DeleteIssueProperty(context.Background(), " ", "k"); err == nil {
			t.Fatal("expected error for blank ticketKey on DELETE")
		}
		if err := client.Issues().DeleteIssueProperty(context.Background(), "INC-1", " "); err == nil {
			t.Fatal("expected error for blank propertyKey on DELETE")
		}
		for _, dot := range []string{".", ".."} {
			if _, err := client.Issues().GetIssueProperty(context.Background(), dot, "k"); err == nil {
				t.Fatalf("expected error for ticketKey=%q on GET", dot)
			}
			if _, err := client.Issues().GetIssueProperty(context.Background(), "INC-1", dot); err == nil {
				t.Fatalf("expected error for propertyKey=%q on GET", dot)
			}
			if err := client.Issues().SetIssueProperty(context.Background(), dot, "k", map[string]string{"a": "b"}); err == nil {
				t.Fatalf("expected error for ticketKey=%q on SET", dot)
			}
			if err := client.Issues().SetIssueProperty(context.Background(), "INC-1", dot, map[string]string{"a": "b"}); err == nil {
				t.Fatalf("expected error for propertyKey=%q on SET", dot)
			}
			if err := client.Issues().DeleteIssueProperty(context.Background(), dot, "k"); err == nil {
				t.Fatalf("expected error for ticketKey=%q on DELETE", dot)
			}
			if err := client.Issues().DeleteIssueProperty(context.Background(), "INC-1", dot); err == nil {
				t.Fatalf("expected error for propertyKey=%q on DELETE", dot)
			}
		}
		if calls.Load() != 0 {
			t.Fatalf("expected 0 HTTP calls on validation failures, got %d", calls.Load())
		}
	})

	t.Run("escapes_special_characters_without_double_encoding", func(t *testing.T) {
		t.Parallel()

		var gotEscapedPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotEscapedPath = r.URL.EscapedPath()
			switch r.Method {
			case http.MethodGet:
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"key":"k","value":{"ok":true}}`))
			case http.MethodPut:
				w.WriteHeader(http.StatusOK)
			case http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithTransport(transport.New(transport.WithRetry(transport.RetryConfig{MaxAttempts: 1}))))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		for _, tc := range []struct {
			key         string
			wantEscaped string
		}{
			{key: "a b", wantEscaped: "/rest/api/3/issue/PROJ-123/properties/a%20b"},
			{key: "a/b", wantEscaped: "/rest/api/3/issue/PROJ-123/properties/a%2Fb"},
			{key: strings.Repeat("é", 127) + "x", wantEscaped: "/rest/api/3/issue/PROJ-123/properties/" + strings.Repeat("%C3%A9", 127) + "x"},
		} {
			if _, err := client.Issues().GetIssueProperty(context.Background(), "PROJ-123", tc.key); err != nil {
				t.Fatalf("GET %q: %v", tc.key, err)
			}
			if gotEscapedPath != tc.wantEscaped {
				t.Fatalf("GET %q escaped path = %q, want %q", tc.key, gotEscapedPath, tc.wantEscaped)
			}
			if err := client.Issues().SetIssueProperty(context.Background(), "PROJ-123", tc.key, map[string]bool{"ok": true}); err != nil {
				t.Fatalf("SET %q: %v", tc.key, err)
			}
			if gotEscapedPath != tc.wantEscaped {
				t.Fatalf("SET %q escaped path = %q, want %q", tc.key, gotEscapedPath, tc.wantEscaped)
			}
			if err := client.Issues().DeleteIssueProperty(context.Background(), "PROJ-123", tc.key); err != nil {
				t.Fatalf("DELETE %q: %v", tc.key, err)
			}
			if gotEscapedPath != tc.wantEscaped {
				t.Fatalf("DELETE %q escaped path = %q, want %q", tc.key, gotEscapedPath, tc.wantEscaped)
			}
		}
	})
}
