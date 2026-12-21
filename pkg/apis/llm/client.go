// Package llm provides a client for OpenAI-compatible chat completion APIs,
// such as an LLM gateway that fronts several model providers.
package llm

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

// Option configures an LLM client.
type Option func(*Client)

// Client calls an OpenAI-compatible API.
type Client struct {
	baseURL   string
	apiKey    string
	transport *transport.Client
}

// NewClient creates a client. The base URL and API key are required.
func NewClient(opts ...Option) (*Client, error) {
	c := &Client{}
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
		return nil, errors.New("llm: API key must be nonempty and contain only visible ASCII characters")
	}
	if c.transport == nil {
		// The bearer key must not follow a redirect to another host, and a completion
		// is billed per call, so it is never retried.
		httpClient := &http.Client{
			Timeout: 2 * time.Minute,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		c.transport = transport.New(transport.WithHTTPClient(httpClient), transport.WithRetryReadsOnly())
	}
	return c, nil
}

// WithBaseURL sets the API root that precedes /chat/completions, for example
// https://gateway.example.com/v1. Plain HTTP is accepted only for localhost,
// loopback IPs and host.docker.internal.
func WithBaseURL(baseURL string) Option {
	return func(c *Client) { c.baseURL = baseURL }
}

// WithAPIKey sets the key sent as a bearer token.
func WithAPIKey(key string) Option {
	return func(c *Client) { c.apiKey = key }
}

// WithTransport supplies the transport. Configure its HTTP client to reject
// redirects so the key is not forwarded, and use transport.WithRetryReadsOnly
// so a billed completion is not repeated. The default transport does both.
func WithTransport(tr *transport.Client) Option {
	return func(c *Client) { c.transport = tr }
}

func parseBaseURL(raw string) (string, error) {
	base, err := url.Parse(raw)
	if err != nil || base.Hostname() == "" || base.Opaque != "" || base.User != nil ||
		base.ForceQuery || base.RawQuery != "" || strings.Contains(raw, "#") {
		return "", errors.New("llm: base URL must be an absolute URL without credentials, query or fragment")
	}
	if port := base.Port(); port != "" || strings.HasSuffix(base.Host, ":") {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", errors.New("llm: invalid base URL port")
		}
	}
	host := base.Hostname()
	local := strings.EqualFold(host, "localhost") || strings.EqualFold(host, "host.docker.internal") || net.ParseIP(host).IsLoopback()
	if base.Scheme != "https" && (base.Scheme != "http" || !local) {
		return "", errors.New("llm: base URL must use HTTPS outside local development")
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
