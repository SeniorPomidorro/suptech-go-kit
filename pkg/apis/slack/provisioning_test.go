package slack

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

func serveSlack(t *testing.T, handler http.HandlerFunc, opts ...Option) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client, err := NewClient(append([]Option{WithBaseURL(srv.URL), WithToken("xoxb-test")}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestFindUserGroupByHandle(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		groups  string
		wantID  string
		wantErr error
	}{
		"active": {
			groups: `[{"id":"S1","handle":"ops","date_delete":42},{"id":"S2","handle":"ops-extra"},{"id":"S3","handle":"ops"}]`,
			wantID: "S3",
		},
		"not_name_or_id": {groups: `[{"id":"ops","name":"ops","handle":"ops-extra"}]`, wantErr: ErrUserGroupNotFound},
		"disabled":       {groups: `[{"id":"S1","handle":"ops","date_delete":42}]`, wantErr: ErrUserGroupNotFound},
		"empty":          {groups: `[]`, wantErr: ErrUserGroupNotFound},
		"ambiguous":      {groups: `[{"id":"S1","handle":"ops"},{"id":"S2","handle":"OPS"}]`, wantErr: ErrUserGroupAmbiguous},
		"no_id":          {groups: `[{"handle":"ops"}]`},
		"no_handle":      {groups: `[{"id":"S1"}]`},
		"null":           {groups: `null`},
	} {
		t.Run(name, func(t *testing.T) {
			client := serveSlack(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/usergroups.list" || r.URL.Query().Get("team_id") != "T1" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				_, _ = io.WriteString(w, `{"ok":true,"usergroups":`+tc.groups+`}`)
			}, WithTeamID("T1"))
			group, err := client.UserGroups().FindUserGroupByHandle(context.Background(), " Ops ")
			switch {
			case tc.wantID != "":
				if err != nil || group == nil || group.ID != tc.wantID {
					t.Fatalf("got %#v, %v; want %s", group, err, tc.wantID)
				}
			case tc.wantErr != nil:
				if group != nil || !errors.Is(err, tc.wantErr) {
					t.Fatalf("got %#v, %v; want %v", group, err, tc.wantErr)
				}
			case group != nil || err == nil || errors.Is(err, ErrUserGroupNotFound) || errors.Is(err, ErrUserGroupAmbiguous):
				t.Fatalf("malformed group list returned %#v, %v", group, err)
			}
		})
	}
}

func TestIncompleteSlackResponsesAreNotAbsence(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		``, `null`, `{`, `{"channels":[]}`, `{"ok":null,"channels":[]}`, `{"ok":"true","channels":[]}`,
		`{"OK":true,"channels":[]}`, `{"ok":true}`, `{"ok":true,"channels":null}`, `{"ok":true,"channels":[{"name":"alerts"}]}`,
	} {
		t.Run(body, func(t *testing.T) {
			client := serveSlack(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, body)
			})
			ch, err := client.Conversations().FindConversationByName(context.Background(), "alerts", true, []string{"public_channel"})
			if ch != nil || err == nil || errors.Is(err, ErrChannelNotFound) {
				t.Fatalf("incomplete channel response returned %#v, %v", ch, err)
			}
		})
	}
}

func TestSlackRejectsMissingOrUnexpectedResources(t *testing.T) {
	t.Parallel()
	client := serveSlack(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true,"channel":{"id":"C2"},"usergroup":{"id":"S2","handle":"other"}}`)
	})
	ctx := context.Background()
	if ch, err := client.Conversations().GetChannelByID(ctx, "C1"); err == nil || ch != nil {
		t.Errorf("accepted different channel: %#v", ch)
	}
	if ch, err := client.Conversations().CreateConversation(ctx, "ops", false); err == nil || ch != nil {
		t.Errorf("accepted nameless created channel: %#v", ch)
	}
	if group, err := client.UserGroups().CreateUserGroup(ctx, "Ops", "ops"); err == nil || group != nil {
		t.Errorf("accepted mismatched group handle: %#v", group)
	}
	req := &UpdateUserGroupUsersRequest{UserGroup: "S1", Users: []string{"U1"}}
	if group, err := client.UserGroups().UpdateUserGroupUsers(ctx, req); err == nil || group != nil {
		t.Errorf("accepted mismatched group ID: %#v", group)
	}
	if users, err := client.Users().GetUsersByGroupID(ctx, "S1"); err == nil || users != nil {
		t.Errorf("missing members reported as empty: %#v", users)
	}
	if user, err := client.Users().GetUserByEmail(ctx, "ops@example.invalid"); err == nil || user != nil {
		t.Errorf("accepted missing user: %#v", user)
	}
}

func TestCreateConversationReturnsNameTakenWithoutLookup(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	client := serveSlack(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/conversations.create" || r.PostFormValue("name") != "alerts" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		_, _ = io.WriteString(w, `{"ok":false,"error":"name_taken"}`)
	})
	ch, err := client.Conversations().CreateConversation(context.Background(), "alerts", false)
	if ch != nil || !IsErrorCode(err, ErrCodeNameTaken) || calls.Load() != 1 {
		t.Fatalf("got %#v, %v in %d calls; want only a name conflict", ch, err, calls.Load())
	}
}

func TestSlackDefaultRetriesReadsButNotInvitations(t *testing.T) {
	t.Parallel()
	var reads, writes atomic.Int32
	client := serveSlack(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/conversations.info":
			if reads.Add(1) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"channel":{"id":"C1"}}`)
		case "/conversations.invite":
			writes.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()
	ch, err := client.Conversations().GetChannelByID(ctx, "C1")
	if err != nil || ch == nil || ch.ID != "C1" || reads.Load() != 2 {
		t.Fatalf("channel lookup after rate limit: %#v, %v (%d reads)", ch, err, reads.Load())
	}
	err = client.Conversations().InviteUserToChannel(ctx, "C1", "U1")
	var apiErr *transport.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable || writes.Load() != 1 {
		t.Fatalf("expected a single 503, got %v (%d writes)", err, writes.Load())
	}
}

func TestSlackCreatesNeverReplayAfterServerFailure(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	tr := transport.New(transport.WithRetry(transport.RetryConfig{MaxAttempts: 2, InitialBackoff: time.Nanosecond}))
	client := serveSlack(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}, WithTransport(tr))
	ctx := context.Background()
	_, channelErr := client.Conversations().CreateConversation(ctx, "alerts", false)
	_, groupErr := client.UserGroups().CreateUserGroup(ctx, "Ops", "ops")
	for _, err := range []error{channelErr, groupErr} {
		var apiErr *transport.APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("want original 503, got %v", err)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("two creates sent %d requests", calls.Load())
	}
}

func TestInviteUserToChannel(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		body string
		ok   bool
	}{
		"invited": {`{"ok":true,"channel":{"id":"C1"}}`, true},
		"member":  {`{"ok":false,"error":"already_in_channel"}`, true},
		"self":    {`{"ok":false,"error":"cant_invite_self"}`, true},
		"denied":  {`{"ok":false,"error":"missing_scope","ERROR":"already_in_channel"}`, false},
		"case":    {`{"ok":false,"error":"missing_scope","OK":true,"channel":{"id":"C1"}}`, false},
		"empty":   {`{"ok":true}`, false},
		"other":   {`{"ok":true,"channel":{"id":"C2"}}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			client := serveSlack(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/conversations.invite" || r.PostFormValue("users") != "U1" || r.PostFormValue("channel") != "C1" {
					t.Errorf("unexpected invite: %s %v", r.URL.Path, r.PostForm)
				}
				_, _ = io.WriteString(w, tc.body)
			})
			err := client.Conversations().InviteUserToChannel(context.Background(), "C1", "U1")
			if (err == nil) != tc.ok || (name == "denied" && !IsErrorCode(err, "missing_scope")) {
				t.Fatalf("unexpected result: %v", err)
			}
		})
	}
}

func TestInviteDoesNotHideBatchFailures(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	client := serveSlack(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"ok":false,"error":"already_in_channel"}`)
	})
	ctx := context.Background()
	if err := client.Conversations().InviteUserToChannel(ctx, "C1", "U1,U2"); err == nil || calls.Load() != 0 {
		t.Fatal("single invite accepted multiple users")
	}
	_, err := client.Conversations().InviteUsersToChannel(ctx, []string{"U1", "U2"}, "C1")
	if !IsErrorCode(err, ErrCodeAlreadyInChannel) {
		t.Fatalf("batch error lost: %v", err)
	}
}
