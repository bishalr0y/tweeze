// Package github is the GitHub HTTP layer: auth chain, retries, rate-limit
// handling and (in later files) the API calls tweeze needs.
//
// Every request goes through Client.Get, so retry, rate-limit and auth
// behaviour is implemented, and tested, exactly once.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bishalr0y/tweeze/internal/version"
)

const (
	// DefaultAPIURL is the GitHub REST API base URL.
	DefaultAPIURL = "https://api.github.com"
	// DefaultRawURL is the host serving raw file contents.
	DefaultRawURL = "https://raw.githubusercontent.com"

	apiVersion    = "2022-11-28"
	maxAttempts   = 4
	maxRetryAfter = 60 * time.Second
	baseBackoff   = 500 * time.Millisecond
)

// Options configures a Client. The zero value is usable.
type Options struct {
	// BaseURL is the API base URL (default DefaultAPIURL).
	BaseURL string
	// RawURL is the raw content host (default DefaultRawURL).
	RawURL string
	// Token is sent as a Bearer token, only to BaseURL and RawURL hosts.
	Token string
	// UserAgent defaults to "tweeze/<version>".
	UserAgent string
	// HTTPClient defaults to NewHTTPClient().
	HTTPClient *http.Client
	// Logf, if set, receives one line per HTTP attempt (method, URL, status,
	// duration). It never sees the token. Used for -v output.
	Logf func(format string, args ...any)
	// Sleep waits between retries; it must return early with ctx.Err() when
	// ctx is done. Tests inject a fake. Defaults to a timer.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Client talks to GitHub. Create one with New and share it.
type Client struct {
	baseURL string
	rawURL  string
	token   string
	ua      string
	http    *http.Client
	sleep   func(ctx context.Context, d time.Duration) error
	logf    func(format string, args ...any)
	hosts   map[string]bool // hosts that may receive the token

	// rawSkip records repos where raw.githubusercontent.com answered 404 but
	// the contents API succeeded (private repos), so later files skip the raw
	// attempt.
	rawSkip sync.Map
}

// New builds a Client from opts.
func New(opts Options) *Client {
	c := &Client{
		baseURL: strings.TrimRight(orDefault(opts.BaseURL, DefaultAPIURL), "/"),
		rawURL:  strings.TrimRight(orDefault(opts.RawURL, DefaultRawURL), "/"),
		token:   opts.Token,
		ua:      orDefault(opts.UserAgent, "tweeze/"+version.Version),
		http:    opts.HTTPClient,
		sleep:   opts.Sleep,
		logf:    opts.Logf,
		hosts:   map[string]bool{},
	}
	if c.http == nil {
		c.http = NewHTTPClient()
	}
	if c.sleep == nil {
		c.sleep = sleepCtx
	}
	for _, raw := range []string{c.baseURL, c.rawURL} {
		if u, err := url.Parse(raw); err == nil {
			c.hosts[u.Host] = true
		}
	}
	c.http = c.guardRedirects(c.http)
	return c
}

// guardRedirects returns a copy of hc that strips the Authorization header
// when a redirect leaves the GitHub hosts. net/http only compares host names
// (ignoring ports) and would otherwise forward the token more widely than we
// promise.
func (c *Client) guardRedirects(hc *http.Client) *http.Client {
	cp := *hc
	prev := hc.CheckRedirect
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !c.hosts[req.URL.Host] {
			req.Header.Del("Authorization")
		}
		if prev != nil {
			return prev(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &cp
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// BaseURL returns the API base URL, without a trailing slash.
func (c *Client) BaseURL() string { return c.baseURL }

// RawURL returns the raw content host URL, without a trailing slash.
func (c *Client) RawURL() string { return c.rawURL }

// Authenticated reports whether requests carry a token.
func (c *Client) Authenticated() bool { return c.token != "" }

// NewHTTPClient returns an http.Client with connection-level timeouts. It has
// no overall Client.Timeout, so large downloads can stream; callers bound
// requests with a context instead.
func NewHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			ExpectContinueTimeout: time.Second,
			IdleConnTimeout:       90 * time.Second,
			MaxIdleConnsPerHost:   16,
		},
	}
}

// Get performs a GET with auth, retries and error classification. hdr may
// override default headers such as Accept. On success the caller must close
// the response body. Failures are returned as *RateLimitError, *NotFoundError
// (errors.Is ErrNotFound), ErrBadCredentials, *APIError, or a context error.
func (c *Client) Get(ctx context.Context, rawURL string, hdr http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("Accept", "application/vnd.github+json")
	for k, vs := range hdr {
		req.Header[http.CanonicalHeaderKey(k)] = vs
	}
	// The token goes only to GitHub hosts, never to a foreign host.
	if c.token != "" && c.hosts[req.URL.Host] {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	for attempt := 1; ; attempt++ {
		began := time.Now()
		resp, err := c.http.Do(req)
		c.logAttempt(rawURL, attempt, began, resp, err)
		var delay time.Duration
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if attempt == maxAttempts {
				return nil, fmt.Errorf("GET %s: %w (after %d attempts)", rawURL, err, attempt)
			}
			delay = backoff(attempt)
		case resp.StatusCode < 400:
			return resp, nil
		default:
			d, retry, herr := c.handleError(resp, rawURL, attempt)
			if !retry {
				return nil, herr
			}
			delay = d
		}
		if err := c.sleep(ctx, delay); err != nil {
			return nil, err
		}
	}
}

func (c *Client) logAttempt(rawURL string, attempt int, began time.Time, resp *http.Response, err error) {
	if c.logf == nil {
		return
	}
	took := time.Since(began).Round(time.Millisecond)
	suffix := ""
	if attempt > 1 {
		suffix = fmt.Sprintf(" [attempt %d]", attempt)
	}
	if err != nil {
		c.logf("GET %s -> error: %v (%s)%s", rawURL, err, took, suffix)
		return
	}
	c.logf("GET %s -> %d (%s)%s", rawURL, resp.StatusCode, took, suffix)
}

// GetJSON GETs rawURL and decodes the JSON body into v.
func (c *Client) GetJSON(ctx context.Context, rawURL string, v any) error {
	resp, err := c.Get(ctx, rawURL, nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("GET %s: decoding response: %w", rawURL, err)
	}
	return nil
}

// RateLimitInfo is the core API rate limit state.
type RateLimitInfo struct {
	Limit     int
	Remaining int
	Reset     time.Time
}

// RateLimit returns the current core rate limit (GET /rate_limit, which does
// not itself count against the limit).
func (c *Client) RateLimit(ctx context.Context) (RateLimitInfo, error) {
	var out struct {
		Resources struct {
			Core struct {
				Limit     int   `json:"limit"`
				Remaining int   `json:"remaining"`
				Reset     int64 `json:"reset"`
			} `json:"core"`
		} `json:"resources"`
	}
	if err := c.GetJSON(ctx, c.baseURL+"/rate_limit", &out); err != nil {
		return RateLimitInfo{}, err
	}
	core := out.Resources.Core
	return RateLimitInfo{Limit: core.Limit, Remaining: core.Remaining, Reset: time.Unix(core.Reset, 0)}, nil
}

// handleError consumes a >=400 response. It reports whether to retry (after
// delay) or the final error to return. The body is always closed.
func (c *Client) handleError(resp *http.Response, rawURL string, attempt int) (delay time.Duration, retry bool, err error) {
	defer func() { _ = resp.Body.Close() }()
	status := resp.StatusCode
	ra, hasRA := retryAfter(resp.Header)
	limited := status == http.StatusForbidden || status == http.StatusTooManyRequests

	switch {
	case limited && resp.Header.Get("X-RateLimit-Remaining") == "0":
		// Primary limit exhausted: never retry into a hard limit.
		return 0, false, &RateLimitError{Reset: resetTime(resp.Header), Authenticated: c.Authenticated()}
	case limited && hasRA && ra <= maxRetryAfter && attempt < maxAttempts:
		// Secondary limit asking for a short pause.
		return ra, true, nil
	case status >= 500 && attempt < maxAttempts:
		if hasRA && ra <= maxRetryAfter {
			return ra, true, nil
		}
		return backoff(attempt), true, nil
	}

	switch status {
	case http.StatusUnauthorized:
		return 0, false, fmt.Errorf("%w: GitHub rejected the token (check --token, GITHUB_TOKEN or \"gh auth status\")", ErrBadCredentials)
	case http.StatusNotFound:
		return 0, false, &NotFoundError{URL: rawURL, Authenticated: c.Authenticated()}
	}
	return 0, false, &APIError{Status: status, URL: rawURL, Message: errorMessage(resp.Body), Attempts: attempt}
}

func errorMessage(body io.Reader) string {
	var v struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 4096)).Decode(&v); err != nil {
		return ""
	}
	return v.Message
}

func retryAfter(h http.Header) (time.Duration, bool) {
	secs, err := strconv.Atoi(strings.TrimSpace(h.Get("Retry-After")))
	if err != nil || secs < 0 {
		return 0, false
	}
	return time.Duration(secs) * time.Second, true
}

func resetTime(h http.Header) time.Time {
	secs, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(secs, 0)
}

// backoff is exponential (500ms, 1s, 2s, ...) with jitter in [d/2, d].
func backoff(attempt int) time.Duration {
	d := baseBackoff << (attempt - 1)
	return d/2 + rand.N(d/2+1)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
