package zoom

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

// testEnv wires a Zoom client to an httptest server that serves both /oauth/token and arbitrary API paths.
type testEnv struct {
	server          *httptest.Server
	tokenCalls      atomic.Int64
	apiCalls        atomic.Int64
	tokenHandler    func(w http.ResponseWriter, r *http.Request)
	apiHandler      func(w http.ResponseWriter, r *http.Request)
	lastTokenAuth   string
	lastBearerAuth  string
	advertiseAPIURL string // value to put in api_url field of token response (defaults to server URL)
}

// newTestEnv builds an env. Pass nil for handlers to use defaults (token = 1h valid, API = 200 {}).
// pinAPIURL=true sets WithAPIURL so requests go to server regardless of api_url returned by token.
func newTestEnv(t *testing.T, pinAPIURL bool) (*Client, *testEnv) {
	t.Helper()
	env := &testEnv{}

	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		env.tokenCalls.Add(1)
		env.lastTokenAuth = r.Header.Get("Authorization")
		if env.tokenHandler != nil {
			env.tokenHandler(w, r)
			return
		}
		apiURL := env.advertiseAPIURL
		if apiURL == "" {
			apiURL = env.server.URL
		}
		_, _ = io.WriteString(w, fmt.Sprintf(
			`{"access_token":"tok-%d","token_type":"bearer","expires_in":3600,"scope":"meeting:write:meeting:admin","api_url":%q}`,
			env.tokenCalls.Load(), apiURL,
		))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		env.apiCalls.Add(1)
		env.lastBearerAuth = r.Header.Get("Authorization")
		if env.apiHandler != nil {
			env.apiHandler(w, r)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	})

	env.server = httptest.NewServer(mux)
	t.Cleanup(env.server.Close)

	tr := transport.New(transport.WithRetry(transport.RetryConfig{MaxAttempts: 1}))
	opts := []Option{
		WithS2SAuth("acc-id", "client-id", "client-secret"),
		WithOAuthURL(env.server.URL + "/oauth/token"),
		WithTransport(tr),
	}
	if pinAPIURL {
		opts = append(opts, WithAPIURL(env.server.URL))
	}

	c, err := NewClient(opts...)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c, env
}

func TestTokenSource_FetchAndCache(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)
	ctx := context.Background()

	tok1, err := c.tokens.Token(ctx)
	if err != nil {
		t.Fatalf("first Token: %v", err)
	}
	if tok1 == "" {
		t.Fatal("token is empty")
	}
	if got := env.tokenCalls.Load(); got != 1 {
		t.Fatalf("token calls after first fetch: want 1, got %d", got)
	}

	tok2, err := c.tokens.Token(ctx)
	if err != nil {
		t.Fatalf("second Token: %v", err)
	}
	if tok2 != tok1 {
		t.Fatalf("cached token mismatch: %q vs %q", tok1, tok2)
	}
	if got := env.tokenCalls.Load(); got != 1 {
		t.Fatalf("token endpoint hit on cached read: got %d calls", got)
	}
}

func TestTokenSource_RefreshesNearExpiry(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)
	// Override: 5s expiry — well below refreshBuffer (1m), so cache treats it as expired immediately.
	env.tokenHandler = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"access_token":"short","token_type":"bearer","expires_in":5,"api_url":"`+env.server.URL+`"}`)
	}
	ctx := context.Background()

	if _, err := c.tokens.Token(ctx); err != nil {
		t.Fatalf("first Token: %v", err)
	}
	if _, err := c.tokens.Token(ctx); err != nil {
		t.Fatalf("second Token: %v", err)
	}
	if got := env.tokenCalls.Load(); got != 2 {
		t.Fatalf("expected refresh on near-expiry: want 2 calls, got %d", got)
	}
}

func TestTokenSource_Invalidate(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)
	ctx := context.Background()

	if _, err := c.tokens.Token(ctx); err != nil {
		t.Fatalf("Token: %v", err)
	}
	c.tokens.Invalidate()
	if _, err := c.tokens.Token(ctx); err != nil {
		t.Fatalf("Token after invalidate: %v", err)
	}
	if got := env.tokenCalls.Load(); got != 2 {
		t.Fatalf("Invalidate did not force refetch: got %d calls", got)
	}
}

func TestTokenSource_BasicAuthHeader(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)
	if _, err := c.tokens.Token(context.Background()); err != nil {
		t.Fatalf("Token: %v", err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("client-id:client-secret"))
	if env.lastTokenAuth != want {
		t.Fatalf("token request auth header mismatch: want %q, got %q", want, env.lastTokenAuth)
	}
}

func TestClient_APIURLFromTokenResponse(t *testing.T) {
	t.Parallel()
	// Don't pin via WithAPIURL — let client learn it from api_url field.
	c, env := newTestEnv(t, false)
	ctx := context.Background()

	// First call provokes token fetch + api request.
	if _, err := c.Users().Get(ctx, "test@example.com"); err != nil {
		t.Fatalf("Users().Get: %v", err)
	}
	if got := env.apiCalls.Load(); got != 1 {
		t.Fatalf("api calls: want 1, got %d", got)
	}
}

func TestClient_WithAPIURLOverridesTokenAPIURL(t *testing.T) {
	t.Parallel()
	// api_url advertised by token endpoint is bogus; WithAPIURL should win and we still hit the test server.
	c, env := newTestEnv(t, true)
	env.advertiseAPIURL = "https://nowhere.invalid"
	ctx := context.Background()

	if _, err := c.Users().Get(ctx, "test@example.com"); err != nil {
		t.Fatalf("Users().Get: %v", err)
	}
	if got := env.apiCalls.Load(); got != 1 {
		t.Fatalf("api calls: want 1, got %d", got)
	}
}

func TestClient_BearerHeaderInjected(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)
	if _, err := c.Users().Get(context.Background(), "test@example.com"); err != nil {
		t.Fatalf("Users().Get: %v", err)
	}
	if !strings.HasPrefix(env.lastBearerAuth, "Bearer tok-") {
		t.Fatalf("api request bearer header mismatch: got %q", env.lastBearerAuth)
	}
}

func TestClient_RefreshesAndRetriesOn401InvalidToken(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)
	// Fail first API request with 401+code 124, succeed on second.
	env.apiHandler = func(w http.ResponseWriter, _ *http.Request) {
		if env.apiCalls.Load() == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"code":124,"message":"Invalid access token."}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"u1","email":"x@y.z"}`)
	}

	user, err := c.Users().Get(context.Background(), "x@y.z")
	if err != nil {
		t.Fatalf("Users().Get: %v", err)
	}
	if user.Email != "x@y.z" {
		t.Fatalf("decoded user email: want x@y.z, got %q", user.Email)
	}
	if got := env.apiCalls.Load(); got != 2 {
		t.Fatalf("api calls: want 2 (initial + retry), got %d", got)
	}
	if got := env.tokenCalls.Load(); got != 2 {
		t.Fatalf("token calls: want 2 (initial + force-refresh), got %d", got)
	}
}

func TestClient_DoesNotRetryOn401MissingScope(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)
	env.apiHandler = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"code":4711,"message":"Invalid access token, does not contain scopes:[meeting:delete:meeting:admin]"}`)
	}

	_, err := c.Users().Get(context.Background(), "x@y.z")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !IsMissingScope(err) {
		t.Fatalf("expected IsMissingScope, got: %v", err)
	}
	if IsInvalidToken(err) {
		t.Fatalf("missing-scope error should not match IsInvalidToken: %v", err)
	}
	if got := env.apiCalls.Load(); got != 1 {
		t.Fatalf("api calls: want 1 (no retry), got %d", got)
	}
}

func TestClient_DoesNotRetryAfterSecond401(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)
	// Always fail with code 124 — second attempt must surface error, not loop forever.
	env.apiHandler = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"code":124,"message":"Invalid access token."}`)
	}

	_, err := c.Users().Get(context.Background(), "x@y.z")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !IsInvalidToken(err) {
		t.Fatalf("expected IsInvalidToken, got: %v", err)
	}
	if got := env.apiCalls.Load(); got != 2 {
		t.Fatalf("api calls: want exactly 2 (initial + one retry), got %d", got)
	}
}

func TestMeetings_EndPostsActionEnd(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)

	var (
		gotMethod string
		gotPath   string
		gotBody   []byte
	)
	env.apiHandler = func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}

	if err := c.Meetings().End(context.Background(), 12345); err != nil {
		t.Fatalf("End: %v", err)
	}
	if gotMethod != http.MethodPut {
		t.Errorf("method: want PUT, got %s", gotMethod)
	}
	if gotPath != "/meetings/12345/status" {
		t.Errorf("path: want /meetings/12345/status, got %s", gotPath)
	}
	if !strings.Contains(string(gotBody), `"action":"end"`) {
		t.Errorf("body: want action=end, got %s", string(gotBody))
	}
}

func TestErrors_HelpersOnNonZoomError(t *testing.T) {
	t.Parallel()
	if IsInvalidToken(nil) || IsMissingScope(nil) {
		t.Fatal("nil error must not match any classifier")
	}
	plain := errors.New("plain error")
	if IsInvalidToken(plain) || IsMissingScope(plain) {
		t.Fatal("non-zoom error must not match any classifier")
	}
}

func TestErrors_HelpersOnZoomCodes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		code           int
		message        string
		wantInvalid    bool
		wantMissingSc  bool
	}{
		{"invalid token", ErrCodeInvalidAccessToken, "Invalid access token.", true, false},
		{"missing scope by code", ErrCodeMissingScope, "anything", false, true},
		{"missing scope by message", 1234, "does not contain scopes:[foo]", false, true},
		{"unrelated", 5555, "something else", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := &Error{Code: tc.code, Message: tc.message}
			if got := IsInvalidToken(err); got != tc.wantInvalid {
				t.Errorf("IsInvalidToken: want %v, got %v", tc.wantInvalid, got)
			}
			if got := IsMissingScope(err); got != tc.wantMissingSc {
				t.Errorf("IsMissingScope: want %v, got %v", tc.wantMissingSc, got)
			}
		})
	}
}

// Sanity check that a refresh that fails surfaces a proper error (not a panic / not a stale token).
func TestTokenSource_RefreshFailureSurfaces(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)
	env.tokenHandler = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"reason":"Invalid client_id or client_secret"}`)
	}
	_, err := c.tokens.Token(context.Background())
	if err == nil {
		t.Fatal("expected error from failed refresh")
	}
	var ze *Error
	if !errors.As(err, &ze) {
		t.Fatalf("expected *zoom.Error, got %T: %v", err, err)
	}
	if ze.StatusCode != http.StatusBadRequest {
		t.Fatalf("status code: want 400, got %d", ze.StatusCode)
	}
}


func TestMeetings_ListPastParticipants_Paginates(t *testing.T) {
	c, env := newTestEnv(t, true)
	var gotPath string
	env.apiHandler = func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		if r.URL.Query().Get("next_page_token") == "" {
			_, _ = io.WriteString(w, `{"next_page_token":"t2","participants":[{"id":"1","name":"A","user_email":"a@x.com"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"participants":[{"id":"2","name":"B"}]}`)
	}

	got, err := c.Meetings().ListPastParticipants(context.Background(), "ab/c==")
	if err != nil {
		t.Fatalf("ListPastParticipants: %v", err)
	}
	// interior slash must reach the wire single-encoded, not re-escaped by the client
	if want := "/past_meetings/ab%2Fc==/participants"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if len(got) != 2 || got[0].UserEmail != "a@x.com" || got[1].Name != "B" {
		t.Fatalf("unexpected participants: %+v", got)
	}
}

func TestMeetings_ListPastParticipants_DoubleEncodesLeadingSlash(t *testing.T) {
	c, env := newTestEnv(t, true)
	var gotPath string
	env.apiHandler = func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		_, _ = io.WriteString(w, `{"participants":[]}`)
	}

	if _, err := c.Meetings().ListPastParticipants(context.Background(), "/abc=="); err != nil {
		t.Fatalf("ListPastParticipants: %v", err)
	}
	if want := "/past_meetings/%252Fabc==/participants"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
}

func TestMeetings_ListPastParticipants_StopsOnEchoedToken(t *testing.T) {
	c, env := newTestEnv(t, true)
	env.apiHandler = func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"next_page_token":"same","participants":[{"id":"1","name":"A"}]}`)
	}

	got, err := c.Meetings().ListPastParticipants(context.Background(), "abc==")
	if err != nil {
		t.Fatalf("ListPastParticipants: %v", err)
	}
	// first page + one echoed page, then bail — not an infinite loop
	if len(got) != 2 {
		t.Fatalf("expected 2 participants (two pages then stop), got %d", len(got))
	}
}

func TestMeetings_CreateSerializesScheduledFields(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)

	var gotBody string
	env.apiHandler = func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = io.WriteString(w, `{"id":99,"join_url":"https://zoom.us/j/99"}`)
	}

	jbh := true
	jbhTime := 0
	waiting := false
	m, err := c.Meetings().Create(context.Background(), "user-1", &CreateMeetingRequest{
		Topic:     "Postmortem INC-1",
		Type:      MeetingTypeScheduled,
		StartTime: "2026-04-09T10:00:00Z",
		Timezone:  "UTC",
		Settings: &CreateMeetingSetting{
			JoinBeforeHost: &jbh,
			JbhTime:        &jbhTime,
			WaitingRoom:    &waiting,
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if m.JoinURL != "https://zoom.us/j/99" {
		t.Fatalf("unexpected join_url: %q", m.JoinURL)
	}
	for _, want := range []string{`"start_time":"2026-04-09T10:00:00Z"`, `"timezone":"UTC"`, `"jbh_time":0`, `"join_before_host":true`, `"waiting_room":false`} {
		if !strings.Contains(gotBody, want) {
			t.Errorf("request body %s missing %s", gotBody, want)
		}
	}
}

func TestUsers_FindByEmail_Paginates(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)
	env.apiHandler = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("next_page_token") == "" {
			_, _ = io.WriteString(w, `{"next_page_token":"p2","users":[{"id":"u1","email":"other@example.com"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"users":[{"id":"u2","email":"Target@Example.com"}]}`)
	}

	u, err := c.Users().FindByEmail(context.Background(), "target@example.com")
	if err != nil {
		t.Fatalf("FindByEmail: %v", err)
	}
	if u.ID != "u2" {
		t.Fatalf("want u2, got %q", u.ID)
	}
}

func TestUsers_FindByEmail_EdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("empty email makes no API call", func(t *testing.T) {
		t.Parallel()
		c, env := newTestEnv(t, true)
		_, err := c.Users().FindByEmail(context.Background(), "   ")
		if err == nil {
			t.Fatal("expected error for blank email")
		}
		if env.apiCalls.Load() != 0 {
			t.Fatalf("expected 0 api calls, got %d", env.apiCalls.Load())
		}
	})

	t.Run("not found returns ErrUserNotFound", func(t *testing.T) {
		t.Parallel()
		c, env := newTestEnv(t, true)
		env.apiHandler = func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"users":[{"id":"u1","email":"other@example.com"}]}`)
		}
		_, err := c.Users().FindByEmail(context.Background(), "missing@example.com")
		if !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("expected ErrUserNotFound, got %v", err)
		}
	})

	t.Run("echoed next_page_token stops pagination", func(t *testing.T) {
		t.Parallel()
		c, env := newTestEnv(t, true)
		env.apiHandler = func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"next_page_token":"stuck","users":[{"id":"u1","email":"other@example.com"}]}`)
		}
		_, err := c.Users().FindByEmail(context.Background(), "missing@example.com")
		if !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("expected ErrUserNotFound, got %v", err)
		}
		if got := env.apiCalls.Load(); got != 2 {
			t.Fatalf("expected 2 api calls before bailout, got %d", got)
		}
	})
}

func TestMeetings_Create_RecurringNoFixedTime(t *testing.T) {
	t.Parallel()
	c, env := newTestEnv(t, true)

	var gotBody string
	env.apiHandler = func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/users/host@example.com/meetings" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		gotBody = string(b)
		_, _ = io.WriteString(w, `{"id":98765432101,"type":3,"join_url":"https://zoom.us/j/98765432101"}`)
	}

	m, err := c.Meetings().Create(context.Background(), "host@example.com", &CreateMeetingRequest{
		Topic: "Weekly sync",
		Type:  MeetingTypeRecurringNoFixedTime,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !strings.Contains(gotBody, `"type":3`) || strings.Contains(gotBody, `"start_time"`) || strings.Contains(gotBody, `"duration"`) {
		t.Fatalf("unexpected create payload for recurring no fixed time: %s", gotBody)
	}
	if m.ID != 98765432101 || m.Type != 3 || m.JoinURL != "https://zoom.us/j/98765432101" {
		t.Fatalf("unexpected meeting response: %+v", m)
	}
}
