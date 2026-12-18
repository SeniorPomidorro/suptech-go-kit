package atlassian

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

func TestOperationsCreateAlert(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("unexpected method: %s", r.Method)
		}
		if r.URL.Path != "/jsm/ops/api/cloud-1/v1/alerts" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":"Request will be processed","requestId":"req-1","took":0.3}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithOpsCloudID("cloud-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	resp, err := client.Operations().CreateAlert(context.Background(), map[string]any{"message": "Disk full"})
	if err != nil {
		t.Fatalf("CreateAlert failed: %v", err)
	}
	if resp.RequestID != "req-1" {
		t.Fatalf("unexpected request id: %q", resp.RequestID)
	}
}

func TestOperationsListAlertsQuery(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/jsm/ops/api/cloud-1/v1/alerts" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("query") != "status:open" {
			t.Fatalf("unexpected query filter: %q", q.Get("query"))
		}
		if q.Get("size") != "10" {
			t.Fatalf("unexpected size: %q", q.Get("size"))
		}
		if q.Get("offset") != "20" {
			t.Fatalf("unexpected offset: %q", q.Get("offset"))
		}
		if q.Get("order") != "desc" {
			t.Fatalf("unexpected order: %q", q.Get("order"))
		}
		if q.Get("sort") != "createdAt" {
			t.Fatalf("unexpected sort: %q", q.Get("sort"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"count":1,"values":[{"id":"al-2","status":"open"}]}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithOpsCloudID("cloud-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	result, err := client.Operations().ListAlerts(context.Background(), &ListAlertsOptions{
		Query:  "status:open",
		Size:   10,
		Offset: 20,
		Order:  "desc",
		Sort:   "createdAt",
	})
	if err != nil {
		t.Fatalf("ListAlerts failed: %v", err)
	}
	if len(result.Values) != 1 {
		t.Fatalf("expected one alert, got %d", len(result.Values))
	}
	if result.Count != 1 {
		t.Fatalf("expected count=1, got %d", result.Count)
	}
}

func TestOperationsEnableTeamAndSchedules(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jsm/ops/api/cloud-1/v1/teams/team-1/enable-ops":
			if r.Method != http.MethodPost {
				t.Fatalf("unexpected method: %s", r.Method)
			}
			w.WriteHeader(http.StatusNoContent)
		case "/jsm/ops/api/cloud-1/v1/schedules":
			if r.URL.Query().Get("query") != "Primary" {
				t.Fatalf("unexpected query: %q", r.URL.Query().Get("query"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"values":[{"id":"sch-1","name":"Primary","teamId":"team-1"}]}`))
		case "/jsm/ops/api/cloud-1/v1/schedules/sch-1/on-calls":
			if r.URL.Query().Get("date") != "2026-01-01T00:00:00Z" {
				t.Fatalf("unexpected date: %q", r.URL.Query().Get("date"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"onCallParticipants":[{"id":"u-1","type":"user"}]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithAssetsCloudID("cloud-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	if err := client.Operations().EnableOpsForTeam(context.Background(), "team-1"); err != nil {
		t.Fatalf("EnableOpsForTeam failed: %v", err)
	}

	schedules, err := client.Operations().ListSchedules(context.Background(), &ListSchedulesOptions{Query: "Primary"})
	if err != nil {
		t.Fatalf("ListSchedules failed: %v", err)
	}
	if len(schedules.Values) != 1 || schedules.Values[0].ID != "sch-1" {
		t.Fatalf("unexpected schedules response: %+v", schedules.Values)
	}

	onCalls, err := client.Operations().ListOnCalls(context.Background(), "sch-1", &ListOnCallOptions{
		Date: "2026-01-01T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("ListOnCalls failed: %v", err)
	}
	if len(onCalls.OnCallParticipants) != 1 || onCalls.OnCallParticipants[0].ID != "u-1" {
		t.Fatalf("unexpected on-call response: %+v", onCalls)
	}
}

func TestOperationsGetMethods(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jsm/ops/api/cloud-2/v1/alerts/al-100":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"al-100","status":"open","message":"CPU high"}`))
		case "/jsm/ops/api/cloud-2/v1/teams":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"platformTeams":[{"teamId":"team-2","teamName":"Ops"}]}`))
		case "/jsm/ops/api/cloud-2/v1/notification-rules":
			if r.URL.Query().Get("size") != "10" {
				t.Fatalf("unexpected size: %q", r.URL.Query().Get("size"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"values":[{"id":"rule-1","name":"Default","actionType":"create-alert","enabled":true}]}`))
		case "/jsm/ops/api/cloud-2/v1/schedules/sch-2":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"sch-2","name":"Night","timezone":"UTC","enabled":true}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithOpsCloudID("cloud-2"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	alert, err := client.Operations().GetAlert(context.Background(), "al-100")
	if err != nil {
		t.Fatalf("GetAlert failed: %v", err)
	}
	if alert.ID != "al-100" || alert.Message != "CPU high" {
		t.Fatalf("unexpected alert: %+v", alert)
	}

	teams, err := client.Operations().ListTeams(context.Background())
	if err != nil {
		t.Fatalf("ListTeams failed: %v", err)
	}
	if len(teams.PlatformTeams) != 1 || teams.PlatformTeams[0].TeamID != "team-2" {
		t.Fatalf("unexpected teams response: %+v", teams.PlatformTeams)
	}

	rules, err := client.Operations().ListNotificationRules(context.Background(), &ListNotificationRulesOptions{Size: 10})
	if err != nil {
		t.Fatalf("ListNotificationRules failed: %v", err)
	}
	if len(rules.Values) != 1 || rules.Values[0].ID != "rule-1" {
		t.Fatalf("unexpected notification rules: %+v", rules.Values)
	}

	schedule, err := client.Operations().GetSchedule(context.Background(), "sch-2")
	if err != nil {
		t.Fatalf("GetSchedule failed: %v", err)
	}
	if schedule.ID != "sch-2" || schedule.Timezone != "UTC" {
		t.Fatalf("unexpected schedule: %+v", schedule)
	}
}

func TestOperationsRequireCloudID(t *testing.T) {
	t.Parallel()

	client, err := NewClient(
		WithBaseURL("https://api.atlassian.com"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Operations().ListTeams(context.Background())
	if err == nil || !strings.Contains(err.Error(), "operations cloud ID is required") {
		t.Fatalf("expected missing cloud id error, got: %v", err)
	}
}

func TestOperationsGetTimeline(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/jsm/ops/api/cloud-1/v1/schedules/sch-1/timeline" || q.Get("date") != "2026-11-30T00:00:00+03:00" || q.Get("interval") != "7" || q.Get("intervalUnit") != "days" {
			t.Errorf("unexpected request: %s?%s", r.URL.Path, r.URL.RawQuery)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"startDate":"2026-11-29T21:00:00Z","endDate":"2026-12-06T21:00:00Z","finalTimeline":{"rotations":[
			{"id":"rot-1","name":"Rotation1"},
			{"id":"rot-2","name":"Rotation 2","periods":[
				{"startDate":"2026-12-03T05:00:00Z","endDate":"2026-12-05T05:00:00Z","type":"override","responder":{"id":"u-1","type":"user"}},
				{"startDate":"2026-12-05T05:00:00Z","endDate":"2026-12-06T21:00:00Z","type":"base","responder":{"id":"t-1","type":"team"},"flattenedResponders":[{"id":"u-2","type":"user"}]}
			]}
		]}}`))
	}))
	defer srv.Close()

	client := newTimelineClient(t, srv.URL)

	got, err := client.Operations().GetTimeline(context.Background(), "sch-1", &GetTimelineOptions{
		Date: "2026-11-30T00:00:00+03:00", Interval: 7, IntervalUnit: "days",
	})
	if err != nil {
		t.Fatalf("GetTimeline failed: %v", err)
	}
	if got.FinalTimeline == nil {
		t.Fatal("finalTimeline is missing")
	}

	rotations := got.FinalTimeline.Rotations
	if len(rotations) != 2 || len(rotations[0].Periods) != 0 || len(rotations[1].Periods) != 2 {
		t.Fatalf("unexpected rotations: %+v", rotations)
	}
	override, team := rotations[1].Periods[0], rotations[1].Periods[1]
	if override.Responder == nil || team.Responder == nil {
		t.Fatalf("responder is missing: %+v %+v", override, team)
	}
	if override.Type != "override" || override.Responder.ID != "u-1" || override.StartDate != "2026-12-03T05:00:00Z" || override.EndDate != "2026-12-05T05:00:00Z" {
		t.Fatalf("unexpected override period: %+v", override)
	}
	if team.Responder.Type != "team" || len(team.FlattenedResponders) != 1 || team.FlattenedResponders[0].ID != "u-2" {
		t.Fatalf("unexpected team period: %+v", team)
	}
}

func TestOperationsGetTimelineNilOptionsSendsNoQuery(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"finalTimeline":{"rotations":[]}}`))
	}))
	defer srv.Close()

	if _, err := newTimelineClient(t, srv.URL).Operations().GetTimeline(context.Background(), "sch-1", nil); err != nil {
		t.Fatalf("GetTimeline failed: %v", err)
	}
}

func TestOperationsGetTimelineRequiresScheduleID(t *testing.T) {
	t.Parallel()

	if _, err := newTimelineClient(t, "http://unused").Operations().GetTimeline(context.Background(), " ", nil); err == nil {
		t.Fatal("expected an error for an empty schedule ID")
	}
}

func newTimelineClient(t *testing.T, baseURL string) *Client {
	t.Helper()

	client, err := NewClient(
		WithBaseURL(baseURL),
		WithCloudBaseURL(baseURL),
		WithOpsCloudID("cloud-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return client
}

func TestOperationsGetTeamMembers(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.URL.Path != "/gateway/api/jsm/ops/web/cloud-1/v1/teams/members" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		if string(body) != `{"platformTeamId":"og-team-1","accountIds":["acc-1","acc-2"]}` {
			t.Errorf("unexpected body: %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"teamMembers":[
			{"accountId":"acc-1","roleId":"admin","jsmLicense":true,"compassLicense":false,"jiraAdmin":false},
			{"accountId":"acc-2","roleId":"user","jsmLicense":false,"compassLicense":false,"jiraAdmin":true}
		],"took":0.071,"requestId":"req-1"}`))
	}))
	defer srv.Close()

	got, err := newTimelineClient(t, srv.URL).Operations().GetTeamMembers(context.Background(), "og-team-1", []string{"acc-1", "acc-2"})
	if err != nil {
		t.Fatalf("GetTeamMembers failed: %v", err)
	}
	want := []OpsTeamMember{
		{AccountID: "acc-1", RoleID: OpsTeamRoleAdmin, JSMLicense: true},
		{AccountID: "acc-2", RoleID: OpsTeamRoleUser, JiraAdmin: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected members: %+v", got)
	}
}

func TestOperationsSetTeamMemberRole(t *testing.T) {
	t.Parallel()

	var method, path, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method, path, body = r.Method, r.URL.EscapedPath(), string(raw)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	err := newTimelineClient(t, srv.URL).Operations().SetTeamMemberRole(context.Background(), "og-team-1", "712020:acc-1", OpsTeamRoleAdmin)
	if err != nil {
		t.Fatalf("SetTeamMemberRole failed: %v", err)
	}
	if method != http.MethodPatch || path != "/gateway/api/jsm/ops/web/cloud-1/v1/teams/members/role/712020:acc-1" {
		t.Fatalf("unexpected request: %s %s", method, path)
	}
	if body != `{"platformTeamId":"og-team-1","roleId":"admin"}` {
		t.Fatalf("unexpected body: %s", body)
	}
}

func TestOperationsSetTeamMemberRoleReturnsAPIError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"code":404,"message":"not a member"}`, http.StatusNotFound)
	}))
	defer srv.Close()

	err := newTimelineClient(t, srv.URL).Operations().SetTeamMemberRole(context.Background(), "og-team-1", "acc-1", OpsTeamRoleAdmin)
	var apiErr *transport.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
		t.Fatalf("expected a 404 API error, got: %v", err)
	}
}

func TestOperationsTeamMemberMethodsRequireIDs(t *testing.T) {
	t.Parallel()

	ops := newTimelineClient(t, "http://unused").Operations()
	tests := map[string]error{
		"members_without_team":    func() error { _, err := ops.GetTeamMembers(context.Background(), " ", []string{"acc-1"}); return err }(),
		"members_without_account": func() error { _, err := ops.GetTeamMembers(context.Background(), "og-team-1", nil); return err }(),
		"role_without_team":       ops.SetTeamMemberRole(context.Background(), "", "acc-1", OpsTeamRoleAdmin),
		"role_without_account":    ops.SetTeamMemberRole(context.Background(), "og-team-1", " ", OpsTeamRoleAdmin),
		"role_without_role":       ops.SetTeamMemberRole(context.Background(), "og-team-1", "acc-1", ""),
	}
	for name, err := range tests {
		if err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestOperationsTeamMemberMethodsCallTheSiteGateway(t *testing.T) {
	t.Parallel()

	var hits []string
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"teamMembers":[]}`))
	}))
	defer site.Close()
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the cloud API got %s %s, the gateway is on the site", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer cloud.Close()
	client, err := NewClient(WithBaseURL(site.URL), WithCloudBaseURL(cloud.URL), WithOpsCloudID("cloud-1"), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	if _, err := client.Operations().GetTeamMembers(context.Background(), "og-team-1", []string{"acc-1"}); err != nil {
		t.Fatalf("GetTeamMembers failed: %v", err)
	}
	if err := client.Operations().SetTeamMemberRole(context.Background(), "og-team-1", "acc-1", OpsTeamRoleAdmin); err != nil {
		t.Fatalf("SetTeamMemberRole failed: %v", err)
	}
	want := []string{"POST /gateway/api/jsm/ops/web/cloud-1/v1/teams/members", "PATCH /gateway/api/jsm/ops/web/cloud-1/v1/teams/members/role/acc-1"}
	if !reflect.DeepEqual(hits, want) {
		t.Fatalf("unexpected site requests: %v", hits)
	}
}

func TestOperationsGetTeamMembersRefusesABlankAccountID(t *testing.T) {
	t.Parallel()

	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"teamMembers":[]}`))
	}))
	defer srv.Close()

	_, err := newTimelineClient(t, srv.URL).Operations().GetTeamMembers(context.Background(), "og-team-1", []string{"acc-1", " "})
	if err == nil || calls != 0 {
		t.Fatalf("expected an error before any request, got err=%v after %d requests", err, calls)
	}
}

func TestOperationsCloseAlert(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		req      *CloseAlertRequest
		wantBody string
	}{
		"with_details": {req: &CloseAlertRequest{Source: "autocloser", Note: "acked for 31 minutes"}, wantBody: `{"source":"autocloser","note":"acked for 31 minutes"}`},
		// a nil request sends an empty object, not a JSON null
		"nil_request": {wantBody: `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/jsm/ops/api/cloud-1/v1/alerts/al-7/close" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read body: %v", err)
				}
				if string(body) != tc.wantBody {
					t.Errorf("unexpected body: %s", body)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusAccepted)
				if _, err := w.Write([]byte(`{"result":"Request will be processed","requestId":"req-close-1","took":0.01}`)); err != nil {
					t.Errorf("write response: %v", err)
				}
			}))
			defer srv.Close()

			resp, err := newTimelineClient(t, srv.URL).Operations().CloseAlert(context.Background(), "al-7", tc.req)

			if err != nil {
				t.Fatalf("CloseAlert failed: %v", err)
			}
			if resp.RequestID != "req-close-1" {
				t.Fatalf("unexpected request id: %q", resp.RequestID)
			}
		})
	}
}

func TestOperationsCloseAlertRequiresAlertID(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("no request expected, got %s %s", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	_, err := newTimelineClient(t, srv.URL).Operations().CloseAlert(context.Background(), "  ", nil)

	if err == nil {
		t.Fatal("expected an error for a blank alert ID")
	}
}

// The live API sends ackTime as an ISO date-time string (format seen on an acknowledged alert),
// omits it on alerts never acknowledged and may send null; none of these may fail the page.
func TestOperationsListAlertsDecodesAckTime(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"count":3,"values":[` +
			`{"id":"al-1","status":"acked","acknowledged":true,"ackTime":"2026-09-06T13:26:11.150Z"},` +
			`{"id":"al-2","status":"open","acknowledged":false},` +
			`{"id":"al-3","status":"acked","acknowledged":true,"ackTime":null}]}`)); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	defer srv.Close()

	result, err := newTimelineClient(t, srv.URL).Operations().ListAlerts(context.Background(), &ListAlertsOptions{Query: "status:open AND acknowledged:true"})

	if err != nil {
		t.Fatalf("ListAlerts failed: %v", err)
	}
	got := map[string]string{}
	for _, alert := range result.Values {
		got[alert.ID] = alert.AckTime
	}
	want := map[string]string{"al-1": "2026-09-06T13:26:11.150Z", "al-2": "", "al-3": ""}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected ack times: %v", got)
	}
}
