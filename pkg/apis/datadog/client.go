// Package datadog provides a Datadog API client for teams and Slack integration channels.
package datadog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

const defaultBaseURL = "https://api.datadoghq.com"

// Option configures a Datadog client.
type Option func(*Client)

// Client is a Datadog REST API client.
type Client struct {
	baseURL string
	apiKey  string
	appKey  string
	read    *transport.Client
	write   *transport.Client
}

// NewClient creates a Datadog client. Both API and application keys are required.
func NewClient(opts ...Option) (*Client, error) {
	c := &Client{baseURL: defaultBaseURL}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}

	base, err := parseBaseURL(c.baseURL)
	if err != nil {
		return nil, err
	}
	c.baseURL = base
	if !validKey(c.apiKey) {
		return nil, errors.New("datadog: API key must be nonempty and contain only visible ASCII characters")
	}
	if !validKey(c.appKey) {
		return nil, errors.New("datadog: application key must be nonempty and contain only visible ASCII characters")
	}
	if c.read == nil {
		// These authentication headers must not follow redirects to another endpoint.
		httpClient := &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		c.read = transport.New(transport.WithHTTPClient(httpClient))
		c.write = transport.New(
			transport.WithHTTPClient(httpClient),
			transport.WithRetry(transport.RetryConfig{MaxAttempts: 1}),
		)
	}
	return c, nil
}

// WithBaseURL overrides the default https://api.datadoghq.com endpoint.
// Plain HTTP is accepted only for localhost, loopback IPs and host.docker.internal.
func WithBaseURL(baseURL string) Option {
	return func(c *Client) { c.baseURL = baseURL }
}

// WithAPIKey configures the DD-API-KEY header.
func WithAPIKey(key string) Option {
	return func(c *Client) { c.apiKey = key }
}

// WithAppKey configures the DD-APPLICATION-KEY header.
func WithAppKey(key string) Option {
	return func(c *Client) { c.appKey = key }
}

// WithTransport supplies a transport for reads and writes. Configure its HTTP
// client to reject redirects so Datadog keys are not forwarded, and disable
// retries for non-idempotent creates. The default transport does both.
func WithTransport(tr *transport.Client) Option {
	return func(c *Client) { c.read, c.write = tr, tr }
}

func parseBaseURL(raw string) (string, error) {
	base, err := url.Parse(raw)
	if err != nil || base.Hostname() == "" || base.Opaque != "" || base.User != nil ||
		base.ForceQuery || base.RawQuery != "" || strings.Contains(raw, "#") {
		return "", errors.New("datadog: base URL must be an absolute URL without credentials, query or fragment")
	}
	if port := base.Port(); port != "" || strings.HasSuffix(base.Host, ":") {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", errors.New("datadog: invalid base URL port")
		}
	}
	host := base.Hostname()
	local := strings.EqualFold(host, "localhost") || strings.EqualFold(host, "host.docker.internal") || net.ParseIP(host).IsLoopback()
	if base.Scheme != "https" && (base.Scheme != "http" || !local) {
		return "", errors.New("datadog: base URL must use HTTPS outside local development")
	}
	return strings.TrimRight(base.String(), "/"), nil
}

func validKey(key string) bool {
	if key == "" {
		return false
	}
	for i := range len(key) {
		if key[i] < '!' || key[i] > '~' {
			return false
		}
	}
	return true
}

func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, body, out any) error {
	endpoint := c.baseURL + path
	if len(query) != 0 {
		endpoint += "?" + query.Encode()
	}

	var payload io.Reader
	tr := c.read
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", c.safeError(err))
		}
		payload = bytes.NewReader(data)
		tr = c.write
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, payload)
	if err != nil {
		return fmt.Errorf("build request: %w", c.safeError(err))
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("DD-API-KEY", c.apiKey)
	req.Header.Set("DD-APPLICATION-KEY", c.appKey)

	resp, err := tr.Do(req)
	if err != nil {
		return fmt.Errorf("send request: %w", c.safeError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		// Do not return upstream diagnostics: a proxy can echo the credentials.
		return &transport.APIError{StatusCode: resp.StatusCode, Status: http.StatusText(resp.StatusCode)}
	}

	dec := json.NewDecoder(resp.Body)
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("decode response: %w", c.safeError(err))
	}
	err = dec.Decode(&struct{}{})
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("complete response: %w", c.safeError(err))
	}
	return errors.New("unexpected data after JSON response")
}

func (c *Client) safeError(err error) error {
	if !c.containsKey(err.Error()) {
		return err
	}
	// A custom HTTP client can put request details into an error. Do not retain
	// an error with an echoed key, even in the unwrap chain.
	var urlErr *url.Error
	switch {
	case errors.As(err, &urlErr):
		return &url.Error{Op: c.safeDiagnostic(urlErr.Op), URL: c.safeDiagnostic(urlErr.URL), Err: c.safeError(urlErr.Err)}
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	default:
		return errors.New("diagnostic withheld because it contains a credential")
	}
}

func (c *Client) containsKey(s string) bool {
	return strings.Contains(s, c.apiKey) || strings.Contains(s, c.appKey)
}

func (c *Client) safeDiagnostic(s string) string {
	if c.containsKey(s) {
		return "[redacted]"
	}
	return s
}
