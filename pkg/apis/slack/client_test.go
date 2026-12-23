package slack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

func TestPostMessageReturnsSlackErrorOnOKFalse(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat.postMessage" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer xoxb-test" {
			t.Fatalf("unexpected authorization header: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"error":"channel_not_found"}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithToken("xoxb-test"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Messages().PostMessage(context.Background(), &PostMessageRequest{Channel: "C123", Text: "hello"})
	if err == nil {
		t.Fatalf("expected error")
	}
	slackErr, ok := err.(*Error)
	if !ok {
		t.Fatalf("expected slack.Error, got %T", err)
	}
	if slackErr.Code != "channel_not_found" {
		t.Fatalf("unexpected error code: %q", slackErr.Code)
	}
}

func TestGetConversationListUsesCursorPagination(t *testing.T) {
	t.Parallel()

	requestCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/conversations.list" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Method != http.MethodGet {
			t.Fatalf("unexpected method: %s", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer xoxb-test" {
			t.Fatalf("unexpected authorization header: %q", got)
		}

		q := r.URL.Query()
		if q.Get("types") != "public_channel,private_channel" {
			t.Fatalf("unexpected types value: %q", q.Get("types"))
		}
		if q.Get("exclude_archived") != "true" {
			t.Fatalf("expected exclude_archived=true, got %q", q.Get("exclude_archived"))
		}
		if q.Get("team_id") != "T123" {
			t.Fatalf("unexpected team_id: %q", q.Get("team_id"))
		}
		if q.Get("limit") != "999" {
			t.Fatalf("expected the largest page Slack allows, got limit %q", q.Get("limit"))
		}

		requestCount++
		w.Header().Set("Content-Type", "application/json")
		if requestCount == 1 {
			if q.Get("cursor") != "" {
				t.Fatalf("expected first request without cursor, got %q", q.Get("cursor"))
			}
			_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C1"},{"id":"C2"}],"response_metadata":{"next_cursor":"cursor-1"}}`))
			return
		}

		if q.Get("cursor") != "cursor-1" {
			t.Fatalf("expected second request cursor cursor-1, got %q", q.Get("cursor"))
		}
		_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C3"}],"response_metadata":{"next_cursor":""}}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithToken("xoxb-test"),
		WithTeamID("T123"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	channels, err := client.Conversations().GetConversationList(context.Background(), true, []string{"public_channel", "private_channel"})
	if err != nil {
		t.Fatalf("GetConversationList failed: %v", err)
	}
	if len(channels) != 3 {
		t.Fatalf("expected 3 channels, got %d", len(channels))
	}
	if got := channels[2].ID; got != "C3" {
		t.Fatalf("unexpected last channel ID: %s", got)
	}
}

func TestCreateUserGroup(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/usergroups.create" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		values, err := url.ParseQuery(string(bodyBytes))
		if err != nil {
			t.Fatalf("parse query: %v", err)
		}
		if values.Get("name") != "Backend" {
			t.Fatalf("unexpected name: %q", values.Get("name"))
		}
		if values.Get("handle") != "backend" {
			t.Fatalf("unexpected handle: %q", values.Get("handle"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"usergroup":{"id":"S1","name":"Backend","handle":"backend"}}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithToken("xoxb-test"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	group, err := client.UserGroups().CreateUserGroup(context.Background(), "Backend", "backend")
	if err != nil {
		t.Fatalf("CreateUserGroup failed: %v", err)
	}
	if strings.TrimSpace(group.ID) != "S1" {
		t.Fatalf("unexpected group id: %q", group.ID)
	}
}

func TestGetHistory(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/conversations.history" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Method != http.MethodGet {
			t.Fatalf("unexpected method: %s", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer xoxb-test" {
			t.Fatalf("unexpected authorization header: %q", got)
		}

		q := r.URL.Query()
		if q.Get("channel") != "C123" {
			t.Fatalf("unexpected channel: %q", q.Get("channel"))
		}
		if q.Get("limit") != "10" {
			t.Fatalf("unexpected limit: %q", q.Get("limit"))
		}
		if q.Get("oldest") != "1234567890.000000" {
			t.Fatalf("unexpected oldest: %q", q.Get("oldest"))
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U1","text":"hello","ts":"1234567890.000001"},{"type":"message","user":"U2","text":"world","ts":"1234567890.000002","thread_ts":"1234567890.000001","reply_count":3}],"has_more":false,"pin_count":1}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithToken("xoxb-test"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	resp, err := client.Conversations().GetHistory(context.Background(), &GetHistoryRequest{
		Channel: "C123",
		Limit:   10,
		Oldest:  "1234567890.000000",
	})
	if err != nil {
		t.Fatalf("GetHistory failed: %v", err)
	}
	if len(resp.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(resp.Messages))
	}
	if resp.Messages[0].Text != "hello" {
		t.Fatalf("unexpected first message text: %q", resp.Messages[0].Text)
	}
	if resp.Messages[1].ThreadTS != "1234567890.000001" {
		t.Fatalf("unexpected thread_ts: %q", resp.Messages[1].ThreadTS)
	}
	if resp.Messages[1].ReplyCount != 3 {
		t.Fatalf("unexpected reply_count: %d", resp.Messages[1].ReplyCount)
	}
	if resp.HasMore {
		t.Fatalf("expected has_more=false")
	}
	if resp.PinCount != 1 {
		t.Fatalf("expected pin_count=1, got %d", resp.PinCount)
	}
}

func TestGetHistoryValidation(t *testing.T) {
	t.Parallel()

	client, err := NewClient(WithToken("xoxb-test"), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	if _, err := client.Conversations().GetHistory(context.Background(), nil); err == nil {
		t.Fatalf("expected error for nil request")
	}
	if _, err := client.Conversations().GetHistory(context.Background(), &GetHistoryRequest{}); err == nil {
		t.Fatalf("expected error for empty channel")
	}
}

func TestGetReplies(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/conversations.replies" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Method != http.MethodGet {
			t.Fatalf("unexpected method: %s", r.Method)
		}

		q := r.URL.Query()
		if q.Get("channel") != "C123" {
			t.Fatalf("unexpected channel: %q", q.Get("channel"))
		}
		if q.Get("ts") != "1234567890.000001" {
			t.Fatalf("unexpected ts: %q", q.Get("ts"))
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U1","text":"parent","ts":"1234567890.000001","thread_ts":"1234567890.000001"},{"type":"message","user":"U2","text":"reply 1","ts":"1234567890.000002","thread_ts":"1234567890.000001"}],"has_more":false}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithToken("xoxb-test"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	resp, err := client.Conversations().GetReplies(context.Background(), &GetRepliesRequest{
		Channel: "C123",
		TS:      "1234567890.000001",
	})
	if err != nil {
		t.Fatalf("GetReplies failed: %v", err)
	}
	if len(resp.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(resp.Messages))
	}
	if resp.Messages[0].Text != "parent" {
		t.Fatalf("unexpected parent text: %q", resp.Messages[0].Text)
	}
	if resp.Messages[1].Text != "reply 1" {
		t.Fatalf("unexpected reply text: %q", resp.Messages[1].Text)
	}
}

func TestGetRepliesValidation(t *testing.T) {
	t.Parallel()

	client, err := NewClient(WithToken("xoxb-test"), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	if _, err := client.Conversations().GetReplies(context.Background(), nil); err == nil {
		t.Fatalf("expected error for nil request")
	}
	if _, err := client.Conversations().GetReplies(context.Background(), &GetRepliesRequest{Channel: "C123"}); err == nil {
		t.Fatalf("expected error for empty ts")
	}
	if _, err := client.Conversations().GetReplies(context.Background(), &GetRepliesRequest{TS: "123.456"}); err == nil {
		t.Fatalf("expected error for empty channel")
	}
}

func TestGetHistorySlackError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"error":"channel_not_found"}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithToken("xoxb-test"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Conversations().GetHistory(context.Background(), &GetHistoryRequest{Channel: "INVALID"})
	if err == nil {
		t.Fatalf("expected error")
	}
	slackErr, ok := err.(*Error)
	if !ok {
		t.Fatalf("expected slack.Error, got %T", err)
	}
	if slackErr.Code != "channel_not_found" {
		t.Fatalf("unexpected error code: %q", slackErr.Code)
	}
}

func TestSlackClientRespectsBasePath(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat.postMessage" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"channel":"C123","ts":"1.0"}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL+"/api"),
		WithToken("xoxb-test"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Messages().PostMessage(context.Background(), &PostMessageRequest{Channel: "C123", Text: "hello"})
	if err != nil {
		t.Fatalf("PostMessage failed: %v", err)
	}
}

func TestFindConversationByName(t *testing.T) {
	t.Parallel()

	t.Run("early_exit_on_first_page", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if r.URL.Path != "/conversations.list" {
				t.Errorf("unexpected path: %s", r.URL.Path)
			}
			q := r.URL.Query()
			if q.Get("exclude_archived") != "true" {
				t.Errorf("expected exclude_archived=true, got %q", q.Get("exclude_archived"))
			}
			if q.Get("types") != "public_channel" {
				t.Errorf("expected types=public_channel, got %q", q.Get("types"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C1","name":"monitoring-a"},{"id":"C2","name":"monitoring-b"}],"response_metadata":{"next_cursor":"page-2"}}`))
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithToken("xoxb-test"), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		ch, err := client.Conversations().FindConversationByName(context.Background(), "monitoring-b", true, []string{"public_channel"})
		if err != nil {
			t.Fatalf("FindConversationByName: %v", err)
		}
		if ch.ID != "C2" || ch.Name != "monitoring-b" {
			t.Fatalf("unexpected channel: %+v", ch)
		}
		if got := requests.Load(); got != 1 {
			t.Fatalf("expected early exit after 1 request, got %d", got)
		}
	})

	t.Run("found_on_second_page", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				if r.URL.Query().Get("cursor") != "" {
					t.Errorf("expected empty first cursor, got %q", r.URL.Query().Get("cursor"))
				}
				// Include "target-extra" so prefix/substring matching would fail.
				_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C1","name":"target-extra"}],"response_metadata":{"next_cursor":"c2"}}`))
				return
			}
			if got := r.URL.Query().Get("cursor"); got != "c2" {
				t.Errorf("expected second request cursor c2, got %q", got)
			}
			_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C2","name":"target"}],"response_metadata":{"next_cursor":""}}`))
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithToken("xoxb-test"), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		ch, err := client.Conversations().FindConversationByName(context.Background(), " target ", true, []string{"public_channel"})
		if err != nil {
			t.Fatalf("FindConversationByName: %v", err)
		}
		if ch.ID != "C2" || requests.Load() != 2 {
			t.Fatalf("unexpected channel/requests: ch=%+v requests=%d", ch, requests.Load())
		}
	})

	t.Run("not_found", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C1","name":"other-1"}],"response_metadata":{"next_cursor":"c2"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C2","name":"other-2"}],"response_metadata":{"next_cursor":""}}`))
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithToken("xoxb-test"), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		_, err = client.Conversations().FindConversationByName(context.Background(), "missing", true, []string{"public_channel"})
		if !errors.Is(err, ErrChannelNotFound) {
			t.Fatalf("expected ErrChannelNotFound, got: %v", err)
		}
		if requests.Load() != 2 {
			t.Fatalf("expected 2 requests, got %d", requests.Load())
		}
	})

	t.Run("repeated_cursor_returns_error", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch n {
			case 1:
				_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C1","name":"other"}],"response_metadata":{"next_cursor":"a"}}`))
			case 2:
				_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C2","name":"other2"}],"response_metadata":{"next_cursor":"b"}}`))
			default:
				_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C3","name":"other3"}],"response_metadata":{"next_cursor":"a"}}`))
			}
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithToken("xoxb-test"), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		_, err = client.Conversations().FindConversationByName(context.Background(), "missing", true, []string{"public_channel"})
		if err == nil || !strings.Contains(err.Error(), "repeated cursor") {
			t.Fatalf("expected repeated cursor error, got: %v", err)
		}
		if errors.Is(err, ErrChannelNotFound) {
			t.Fatalf("repeated cursor error must not match ErrChannelNotFound: %v", err)
		}
		if requests.Load() != 3 {
			t.Fatalf("expected 3 requests before cycle detection, got %d", requests.Load())
		}
	})

	t.Run("max_pages_exceeded", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"ok":true,"channels":[{"id":"C%d","name":"other-%d"}],"response_metadata":{"next_cursor":"c-%d"}}`, n, n, n)
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithToken("xoxb-test"), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		_, err = client.Conversations().FindConversationByName(context.Background(), "missing", true, []string{"public_channel"})
		if err == nil || !strings.Contains(err.Error(), "max pages") {
			t.Fatalf("expected max pages error, got: %v", err)
		}
		if errors.Is(err, ErrChannelNotFound) {
			t.Fatalf("max pages error must not match ErrChannelNotFound: %v", err)
		}
		if got := requests.Load(); got != defaultMaxConversationPages {
			t.Fatalf("expected %d requests, got %d", defaultMaxConversationPages, got)
		}
	})

	t.Run("empty_name_validation", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("unexpected HTTP request %s %s on empty name", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusInternalServerError)
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithToken("xoxb-test"), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}
		_, err = client.Conversations().FindConversationByName(context.Background(), "  ", true, nil)
		if err == nil || !strings.Contains(err.Error(), "conversation name is required") {
			t.Fatalf("expected conversation name validation error, got: %v", err)
		}
		if errors.Is(err, ErrChannelNotFound) {
			t.Fatalf("validation error must not match ErrChannelNotFound: %v", err)
		}
	})
}

func TestConversationsWithDeadlineBeyondPageLimit(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cursor := r.URL.Query().Get("cursor")
		page := 1
		if cursor != "" {
			if _, err := fmt.Sscanf(cursor, "page-%d", &page); err != nil || page > 101 {
				http.Error(w, "unexpected cursor", http.StatusBadRequest)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch page {
		case 1:
			_, _ = io.WriteString(w, `{"ok":true,"channels":[{"id":"C1"}],"response_metadata":{"next_cursor":"page-2"}}`)
		case 101:
			if r.URL.Query().Get("exclude_archived") == "true" {
				_, _ = io.WriteString(w, `{"ok":false,"error":"invalid_cursor"}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"channels":[{"id":"C2","name":"target"}],"response_metadata":{"next_cursor":""}}`)
		default:
			// Slack can filter every channel from a page that still has a successor.
			_, _ = fmt.Fprintf(w, `{"ok":true,"channels":[],"response_metadata":{"next_cursor":"page-%d"}}`, page+1)
		}
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithToken("xoxb-test"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	convs := client.Conversations()
	all, err := convs.GetConversationList(ctx, false, nil)
	if err != nil || len(all) != 2 || all[0].ID != "C1" || all[1].ID != "C2" {
		t.Fatalf("incomplete listing: %v, err=%v", all, err)
	}
	found, err := convs.FindConversationByName(ctx, "target", false, nil)
	if err != nil || found == nil || found.ID != "C2" {
		t.Fatalf("late match: %v, err=%v", found, err)
	}
	all, err = convs.GetConversationList(ctx, true, nil)
	if !IsErrorCode(err, "invalid_cursor") || all != nil {
		t.Fatalf("late error returned partial listing: %v, err=%v", all, err)
	}
}

func TestGetConversationListRepeatedCursorAndMaxPages(t *testing.T) {
	t.Parallel()

	t.Run("repeated_cursor_returns_error", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch n {
			case 1:
				_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C1"}],"response_metadata":{"next_cursor":"c1"}}`))
			case 2:
				_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C2"}],"response_metadata":{"next_cursor":"c2"}}`))
			default:
				_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C3"}],"response_metadata":{"next_cursor":"c1"}}`))
			}
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithToken("xoxb-test"), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		_, err = client.Conversations().GetConversationList(context.Background(), true, nil)
		if err == nil || !strings.Contains(err.Error(), "repeated cursor") {
			t.Fatalf("expected repeated cursor error, got: %v", err)
		}
		if requests.Load() != 3 {
			t.Fatalf("expected 3 requests, got %d", requests.Load())
		}
	})

	t.Run("exact_max_pages_succeeds", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			next := fmt.Sprintf("c-%d", n)
			if n == defaultMaxConversationPages {
				next = ""
			}
			_, _ = fmt.Fprintf(w, `{"ok":true,"channels":[{"id":"C%d"}],"response_metadata":{"next_cursor":%q}}`, n, next)
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithToken("xoxb-test"), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		channels, err := client.Conversations().GetConversationList(context.Background(), false, nil)
		if err != nil {
			t.Fatalf("expected exact %d pages to succeed, got: %v", defaultMaxConversationPages, err)
		}
		if len(channels) != defaultMaxConversationPages || requests.Load() != defaultMaxConversationPages {
			t.Fatalf("unexpected channels/requests: len=%d requests=%d", len(channels), requests.Load())
		}
	})

	t.Run("max_pages_exceeded", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"ok":true,"channels":[{"id":"C%d"}],"response_metadata":{"next_cursor":"c-%d"}}`, n, n)
		}))
		defer srv.Close()

		client, err := NewClient(WithBaseURL(srv.URL), WithToken("xoxb-test"), WithTransport(transport.New()))
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		_, err = client.Conversations().GetConversationList(context.Background(), false, nil)
		if err == nil || !strings.Contains(err.Error(), "max pages") {
			t.Fatalf("expected max pages error, got: %v", err)
		}
		if got := requests.Load(); got != defaultMaxConversationPages {
			t.Fatalf("expected %d requests, got %d", defaultMaxConversationPages, got)
		}
	})
}
