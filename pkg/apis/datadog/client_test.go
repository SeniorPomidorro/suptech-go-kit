package datadog_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/apis/datadog"
	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

const (
	apiKey = "fixture-api-key"
	appKey = "fixture-app-key"
)

func newClient(t *testing.T, opts ...datadog.Option) *datadog.Client {
	t.Helper()
	client, err := datadog.NewClient(append([]datadog.Option{datadog.WithAPIKey(apiKey), datadog.WithAppKey(appKey)}, opts...)...)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return client
}

func serveClient(t *testing.T, handler http.HandlerFunc, opts ...datadog.Option) *datadog.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return newClient(t, append([]datadog.Option{datadog.WithBaseURL(srv.URL + "/")}, opts...)...)
}

func TestClient_NewClient_ValidatesURLAndCredentials(t *testing.T) {
	t.Parallel()
	for name, opt := range map[string]datadog.Option{
		"relative_url": datadog.WithBaseURL("/api"),
		"remote_http":  datadog.WithBaseURL("http://localhost.example.invalid"),
		"userinfo":     datadog.WithBaseURL("https://" + apiKey + "@example.invalid"),
		"query":        datadog.WithBaseURL("https://example.invalid/?key=" + appKey),
		"fragment":     datadog.WithBaseURL("https://example.invalid/#" + apiKey),
		"invalid_port": datadog.WithBaseURL("https://example.invalid:65536"),
		"missing_api":  datadog.WithAPIKey(""),
		"missing_app":  datadog.WithAppKey(""),
		"unsafe_key":   datadog.WithAppKey(appKey + "\r\nInjected: true"),
	} {
		t.Run(name, func(t *testing.T) {
			c, err := datadog.NewClient(datadog.WithAPIKey(apiKey), datadog.WithAppKey(appKey), opt)
			if c != nil || err == nil || strings.Contains(err.Error(), apiKey) || strings.Contains(err.Error(), appKey) {
				t.Fatal("expected invalid configuration to be rejected without exposing credentials")
			}
		})
	}
	for _, base := range []string{"https://api.datadoghq.eu", "http://localhost:9000", "http://[::1]:9000", "http://host.docker.internal:9000"} {
		t.Run(base, func(t *testing.T) { newClient(t, datadog.WithBaseURL(base)) })
	}
}

func TestClient_FindTeamByHandle_ExactMatchAcrossPages(t *testing.T) {
	t.Parallel()
	client := serveClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v2/team" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("DD-API-KEY") != apiKey || r.Header.Get("DD-APPLICATION-KEY") != appKey {
			t.Error("missing Datadog authentication headers")
		}
		query := r.URL.Query()
		pageSize, err := strconv.Atoi(query.Get("page[size]"))
		if len(query) != 3 || query.Get("filter[keyword]") != "alerts" || err != nil || pageSize <= 0 || pageSize > 100 {
			t.Error("expected only the team filter and valid pagination in the query")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch query.Get("page[number]") {
		case "0":
			// A full page without metadata has no explicit next link.
			_, _ = io.WriteString(w, `{"data":[`)
			for i := range pageSize {
				if i != 0 {
					_, _ = io.WriteString(w, ",")
				}
				_, _ = fmt.Fprintf(w, `{"id":"other-%d","type":"team","attributes":{"name":"Alerts Infrastructure","handle":"alerts-infra-%d"}}`, i, i)
			}
			_, _ = io.WriteString(w, `]}`)
		case "1":
			_, _ = fmt.Fprintf(w, `{"data":[{"id":"similar","type":"team","attributes":{"name":"Alerts Infra","handle":"alerts-infra"}}],"links":{"next":%q}}`, "http://"+r.Host+"/not-a-page")
		case "2":
			_, _ = io.WriteString(w, `{"data":[{"id":"exact","type":"team","attributes":{"name":"Alerts","handle":"alerts"}}]}`)
		default:
			t.Error("unexpected team search page")
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	got, err := client.FindTeamByHandle(context.Background(), "alerts")
	want := datadog.Team{ID: "exact", Name: "Alerts", Handle: "alerts"}
	if err != nil || got == nil || *got != want {
		t.Fatalf("FindTeamByHandle = %#v, %v; want %#v", got, err, want)
	}
}

func TestClient_GetTeam(t *testing.T) {
	t.Parallel()
	const team = `{"data":{"type":"team","id":"team-1","attributes":{"name":"Alerts","handle":"alerts"}}}`
	for name, tc := range map[string]struct {
		status int
		body   string
		want   *datadog.Team
	}{
		"found":     {http.StatusOK, team, &datadog.Team{ID: "team-1", Name: "Alerts", Handle: "alerts"}},
		"missing":   {http.StatusNotFound, `{}`, nil},
		"denied":    {http.StatusForbidden, `{}`, nil},
		"other_id":  {http.StatusOK, strings.Replace(team, "team-1", "other", 1), nil},
		"malformed": {http.StatusOK, `{"data":{"id":"team-1","type":"team"}}`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			client := serveClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/v2/team/team-1" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			got, err := client.GetTeam(context.Background(), "team-1")
			if !reflect.DeepEqual(got, tc.want) || (err == nil) != (tc.want != nil) {
				t.Fatalf("GetTeam = %#v, %v; want %#v", got, err, tc.want)
			}
			if errors.Is(err, datadog.ErrTeamNotFound) != (tc.status == http.StatusNotFound) {
				t.Fatalf("incorrect absence classification: %v", err)
			}
			if tc.status != http.StatusOK {
				var apiErr *transport.APIError
				if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status {
					t.Fatalf("expected HTTP error %d, got %v", tc.status, err)
				}
			}
		})
	}
}

func TestClient_GetTeamRejectsInvalidIDs(t *testing.T) {
	t.Parallel()
	client := serveClient(t, func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid ID sent to Datadog: %s", r.URL)
	})
	for _, id := range []string{"", " ", ".", ".."} {
		if _, err := client.GetTeam(context.Background(), id); err == nil || errors.Is(err, datadog.ErrTeamNotFound) {
			t.Errorf("ID %q: expected validation error, got %v", id, err)
		}
	}
}

func TestClient_FindTeamByHandle_DistinguishesAbsenceFromFailures(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		body    string
		status  int
		missing bool
	}{
		"empty_data":       {body: `{"data":[]}`, missing: true},
		"different_case":   {body: `{"data":[{"id":"other","type":"team","attributes":{"name":"Alerts","handle":"Alerts"}}]}`, missing: true},
		"null_data":        {body: `{"data":null}`},
		"no_data":          {body: `{}`},
		"missing_handle":   {body: `{"data":[{"id":"some-id","type":"team","attributes":{"name":"Alerts"}}]}`},
		"trailing_json":    {body: `{"data":[]} {}`},
		"incomplete_pages": {body: `{"data":[],"meta":{"pagination":{"total":1}}}`},
		"api_not_found":    {status: http.StatusNotFound, body: `{"errors":["Unknown endpoint"]}`},
	} {
		t.Run(name, func(t *testing.T) {
			client := serveClient(t, func(w http.ResponseWriter, _ *http.Request) {
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				_, _ = io.WriteString(w, tc.body)
			})

			got, err := client.FindTeamByHandle(context.Background(), "alerts")
			if got != nil || err == nil || errors.Is(err, datadog.ErrTeamNotFound) != tc.missing {
				t.Fatalf("FindTeamByHandle = %#v, %v; want nil team and absence=%v", got, err, tc.missing)
			}
			if tc.status != 0 {
				var apiErr *transport.APIError
				if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status {
					t.Fatalf("expected API error with status %d, got %v", tc.status, err)
				}
			}
		})
	}
}

func TestClient_FindTeamByHandle_RepeatedPageIsNotAbsence(t *testing.T) {
	t.Parallel()
	client := serveClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page[number]") == "2" {
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"other","type":"team","attributes":{"name":"Infra","handle":"infra"}}],"links":{"next":"next"}}`)
	})
	if _, err := client.FindTeamByHandle(context.Background(), "alerts"); err == nil || errors.Is(err, datadog.ErrTeamNotFound) {
		t.Fatalf("repeated page must fail the lookup, got %v", err)
	}
}

func TestClient_FindTeamByHandle_RepeatedFinalPageIsNotAbsence(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	client := serveClient(t, func(w http.ResponseWriter, r *http.Request) {
		if n := calls.Add(1); n > 2 || r.URL.Query().Get("page[number]") != strconv.Itoa(int(n-1)) {
			t.Errorf("unexpected page: %s", r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"meta":{"pagination":{"total":200}},"data":[`)
		for i := range 100 {
			if i != 0 {
				_, _ = io.WriteString(w, ",")
			}
			_, _ = fmt.Fprintf(w, `{"id":"%d","type":"team","attributes":{"name":"Infra","handle":"infra-%d"}}`, i, i)
		}
		_, _ = io.WriteString(w, `]}`)
	})
	got, err := client.FindTeamByHandle(context.Background(), "alerts")
	if got != nil || err == nil || errors.Is(err, datadog.ErrTeamNotFound) || calls.Load() != 2 {
		t.Fatalf("repeated terminal page: got %#v, %v after %d requests", got, err, calls.Load())
	}
}

func assertJSONRequest(t *testing.T, r *http.Request, wantJSON string) {
	t.Helper()
	if r.Header.Get("Content-Type") != "application/json" {
		t.Error("expected a JSON request")
	}
	var got, want any
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Errorf("decode request body: %v", err)
		return
	}
	if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
		t.Errorf("invalid expected JSON: %v", err)
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("request body = %#v; want %#v", got, want)
	}
}

func TestClient_CreateTeam_JSONAPI(t *testing.T) {
	t.Parallel()
	client := serveClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.RequestURI != "/api/v2/team" {
			t.Errorf("unexpected request: %s %s", r.Method, r.RequestURI)
		}
		assertJSONRequest(t, r, `{"data":{"type":"team","attributes":{"handle":"alerts","name":"Alerts"}}}`)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"data":{"id":"team-1","type":"team","attributes":{"name":"Alerts Engineering","handle":"alerts"}}}`)
	})

	got, err := client.CreateTeam(context.Background(), "Alerts", "alerts")
	want := datadog.Team{ID: "team-1", Name: "Alerts Engineering", Handle: "alerts"}
	if err != nil || got == nil || *got != want {
		t.Fatalf("CreateTeam = %#v, %v; want %#v", got, err, want)
	}
}

func TestClient_SlackChannel_UsesEscapedPathAndDisplayFields(t *testing.T) {
	t.Parallel()
	const collection = "/api/v1/integration/slack/configuration/accounts/ops%2Fworkspace%20east/channels"
	const channelJSON = `{"name":"#alerts","display":{"message":true,"mute_buttons":false,"notified":true,"snapshot":false,"tags":true}}`
	client := serveClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.RequestURI == collection+"/%23alerts":
		case r.Method == http.MethodPost && r.RequestURI == collection:
			assertJSONRequest(t, r, channelJSON)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.RequestURI)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, channelJSON)
	})

	want := datadog.SlackChannel{
		Name:    "#alerts",
		Display: datadog.SlackChannelDisplay{Message: true, Notified: true, Tags: true},
	}
	t.Run("get", func(t *testing.T) {
		got, err := client.GetSlackChannel(context.Background(), "ops/workspace east", "#alerts")
		if err != nil || got == nil || *got != want {
			t.Fatalf("GetSlackChannel = %#v, %v; want %#v", got, err, want)
		}
	})
	t.Run("create", func(t *testing.T) {
		got, err := client.CreateSlackChannel(context.Background(), "ops/workspace east", want)
		if err != nil || got == nil || *got != want {
			t.Fatalf("CreateSlackChannel = %#v, %v; want %#v", got, err, want)
		}
	})
}

func TestClient_GetSlackChannel_ClassifiesLookupErrorsWithoutEchoedCredentials(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status   int
		notFound bool
	}{
		"missing":     {status: http.StatusNotFound, notFound: true},
		"forbidden":   {status: http.StatusForbidden},
		"unavailable": {status: http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			client := serveClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Request-ID", r.Header.Get("DD-API-KEY"))
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, r.Header.Get("DD-APPLICATION-KEY"))
			}, datadog.WithTransport(transport.New(transport.WithRetry(transport.RetryConfig{MaxAttempts: 1}))))

			got, err := client.GetSlackChannel(context.Background(), "workspace", "#alerts")

			var apiErr *transport.APIError
			if got != nil || !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status {
				t.Fatalf("GetSlackChannel = %#v, %v; want API error %d", got, err, tc.status)
			}
			if notFound := errors.Is(err, datadog.ErrSlackChannelNotFound); notFound != tc.notFound {
				t.Fatalf("not-found classification for HTTP %d = %t; want %t", tc.status, notFound, tc.notFound)
			}
			if strings.Contains(err.Error(), appKey) || strings.Contains(apiErr.RequestID, apiKey) || strings.Contains(apiErr.Headers.Get("X-Request-ID"), apiKey) {
				t.Fatal("API error contains echoed credentials")
			}
		})
	}
}

func TestClient_Create_MalformedSuccessIsAnError(t *testing.T) {
	t.Parallel()
	client := serveClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{}`)
	})

	if team, err := client.CreateTeam(context.Background(), "Alerts", "alerts"); team != nil || err == nil {
		t.Fatalf("CreateTeam = %#v, %v; want malformed response error", team, err)
	}
	if channel, err := client.CreateSlackChannel(context.Background(), "workspace", datadog.SlackChannel{Name: "#alerts"}); channel != nil || err == nil {
		t.Fatalf("CreateSlackChannel = %#v, %v; want malformed response error", channel, err)
	}
}

func TestClient_Create_DoesNotRetryByDefault(t *testing.T) {
	t.Parallel()
	for name, create := range map[string]func(*datadog.Client) error{
		"team": func(c *datadog.Client) error {
			_, err := c.CreateTeam(context.Background(), "Alerts", "alerts")
			return err
		},
		"slack_channel": func(c *datadog.Client) error {
			_, err := c.CreateSlackChannel(context.Background(), "workspace", datadog.SlackChannel{Name: "#alerts"})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			var attempts atomic.Int32
			client := serveClient(t, func(w http.ResponseWriter, _ *http.Request) {
				attempts.Add(1)
				w.WriteHeader(http.StatusServiceUnavailable)
			})

			err := create(client)
			var apiErr *transport.APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable || attempts.Load() != 1 {
				t.Fatalf("create error = %v, attempts = %d; want one attempt and API error 503", err, attempts.Load())
			}
		})
	}
}

func TestClient_WithTransport_UsesSuppliedRetryPolicy(t *testing.T) {
	t.Parallel()
	tr := transport.New(transport.WithRetry(transport.RetryConfig{MaxAttempts: 2, InitialBackoff: time.Nanosecond}))
	var attempts atomic.Int32
	client := serveClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"id":"team-1","type":"team","attributes":{"name":"Alerts","handle":"alerts"}}}`)
	}, datadog.WithTransport(tr))

	if _, err := client.CreateTeam(context.Background(), "Alerts", "alerts"); err != nil || attempts.Load() != 2 {
		t.Fatalf("create error = %v, attempts = %d; want success after the supplied retry", err, attempts.Load())
	}
}

func TestClient_DefaultTransport_DoesNotFollowRedirects(t *testing.T) {
	t.Parallel()
	client := serveClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirected" {
			t.Error("default transport followed the redirect")
			return
		}
		w.Header().Set("Location", "/redirected")
		w.WriteHeader(http.StatusTemporaryRedirect)
	})

	_, err := client.CreateTeam(context.Background(), "Alerts", "alerts")
	var apiErr *transport.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("expected original redirect status, got %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestClient_FindTeamByHandle_PreservesCancellationWithoutEchoedCredentials(t *testing.T) {
	t.Parallel()
	tr := transport.New(transport.WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("request with %s: %w", r.Header.Get("DD-APPLICATION-KEY"), context.Canceled)
		}),
	}))
	client := newClient(t, datadog.WithTransport(tr))

	got, err := client.FindTeamByHandle(context.Background(), "alerts")
	var urlErr *url.Error
	if got != nil || !errors.Is(err, context.Canceled) || !errors.As(err, &urlErr) {
		t.Fatalf("FindTeamByHandle = %#v, %v; want wrapped canceled transport error", got, err)
	}
	if strings.Contains(err.Error(), appKey) || strings.Contains(urlErr.Error(), appKey) {
		t.Fatal("transport error contains echoed credentials")
	}
}
