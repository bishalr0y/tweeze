package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishalr0y/tweeze/internal/version"
)

// sleeper records requested delays without actually waiting.
type sleeper struct {
	mu     sync.Mutex
	delays []time.Duration
}

func (s *sleeper) sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	s.delays = append(s.delays, d)
	s.mu.Unlock()
	return ctx.Err()
}

// newClient serves handler as both API and raw host and returns a client with
// a fake sleeper plus a request counter.
func newClient(t *testing.T, token string, handler http.HandlerFunc) (*Client, *sleeper, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	s := &sleeper{}
	c := New(Options{BaseURL: srv.URL, RawURL: srv.URL, Token: token, Sleep: s.sleep})
	return c, s, &n
}

func get(t *testing.T, c *Client, path string) (*http.Response, error) {
	t.Helper()
	return c.Get(context.Background(), c.BaseURL()+path, nil)
}

func TestGetSuccessAndHeaders(t *testing.T) {
	var got http.Header
	c, _, n := newClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, _ = fmt.Fprint(w, "hello")
	})
	resp, err := get(t, c, "/x")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if n.Load() != 1 {
		t.Errorf("requests = %d, want 1", n.Load())
	}
	if want := "tweeze/" + version.Version; got.Get("User-Agent") != want {
		t.Errorf("User-Agent = %q, want %q", got.Get("User-Agent"), want)
	}
	if got.Get("X-GitHub-Api-Version") == "" {
		t.Error("missing X-GitHub-Api-Version")
	}
	if got.Get("Authorization") != "Bearer tok" {
		t.Errorf("Authorization = %q", got.Get("Authorization"))
	}
	if got.Get("Accept") != "application/vnd.github+json" {
		t.Errorf("Accept = %q", got.Get("Accept"))
	}
}

func TestGetHeaderOverride(t *testing.T) {
	var accept string
	c, _, _ := newClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		accept = r.Header.Get("Accept")
		if r.Header.Get("Authorization") != "" {
			t.Error("unauthenticated client must not send Authorization")
		}
	})
	resp, err := c.Get(context.Background(), c.BaseURL(), http.Header{"accept": {"application/vnd.github.sha"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if accept != "application/vnd.github.sha" {
		t.Errorf("Accept = %q", accept)
	}
}

func TestCustomUserAgent(t *testing.T) {
	var ua string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ua = r.UserAgent() }))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, UserAgent: "custom/1"})
	resp, err := c.Get(context.Background(), srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if ua != "custom/1" {
		t.Errorf("User-Agent = %q", ua)
	}
}

func TestDefaults(t *testing.T) {
	c := New(Options{})
	if c.BaseURL() != DefaultAPIURL || c.RawURL() != DefaultRawURL {
		t.Errorf("defaults = %q, %q", c.BaseURL(), c.RawURL())
	}
	if c.Authenticated() {
		t.Error("no token, should not be authenticated")
	}
	c = New(Options{BaseURL: "http://x/", RawURL: "http://y//", Token: "t"})
	if c.BaseURL() != "http://x" || c.RawURL() != "http://y" || !c.Authenticated() {
		t.Errorf("got %q %q %v", c.BaseURL(), c.RawURL(), c.Authenticated())
	}
}

func TestNewHTTPClientHasTimeouts(t *testing.T) {
	hc := NewHTTPClient()
	tr, ok := hc.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T", hc.Transport)
	}
	if tr.TLSHandshakeTimeout == 0 || tr.ResponseHeaderTimeout == 0 || tr.DialContext == nil || tr.IdleConnTimeout == 0 {
		t.Errorf("missing timeouts: %+v", tr)
	}
	if hc.Timeout != 0 {
		t.Error("overall Client.Timeout must be unset so large bodies can stream")
	}
}

func TestRetry5xxThenSuccess(t *testing.T) {
	var calls atomic.Int32
	c, s, n := newClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = fmt.Fprint(w, "ok")
	})
	resp, err := get(t, c, "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if n.Load() != 3 {
		t.Errorf("requests = %d, want 3", n.Load())
	}
	// Exponential backoff with jitter: attempt 1 in [250ms,500ms], 2 in [500ms,1s].
	if len(s.delays) != 2 ||
		s.delays[0] < 250*time.Millisecond || s.delays[0] > 500*time.Millisecond ||
		s.delays[1] < 500*time.Millisecond || s.delays[1] > time.Second {
		t.Errorf("delays = %v", s.delays)
	}
}

func TestRetryGivesUpAfterFourAttempts(t *testing.T) {
	c, s, n := newClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprint(w, `{"message":"Service unavailable"}`)
	})
	_, err := get(t, c, "/")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, want *APIError", err)
	}
	if n.Load() != 4 {
		t.Errorf("requests = %d, want exactly 4", n.Load())
	}
	if apiErr.Status != 503 || apiErr.Attempts != 4 || apiErr.Message != "Service unavailable" {
		t.Errorf("apiErr = %+v", apiErr)
	}
	if len(s.delays) != 3 {
		t.Errorf("sleeps = %d, want 3", len(s.delays))
	}
	if msg := err.Error(); !strings.Contains(msg, "503") || !strings.Contains(msg, "after 4 attempts") {
		t.Errorf("message = %q", msg)
	}
}

func TestRetryOnNetworkError(t *testing.T) {
	var calls atomic.Int32
	c, s, n := newClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			panic(http.ErrAbortHandler) // drops the connection mid-request
		}
		_, _ = fmt.Fprint(w, "ok")
	})
	resp, err := get(t, c, "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if n.Load() != 3 || len(s.delays) != 2 {
		t.Errorf("requests = %d, sleeps = %d", n.Load(), len(s.delays))
	}
}

func TestNetworkErrorGivesUp(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // connection refused from now on
	s := &sleeper{}
	c := New(Options{BaseURL: url, Sleep: s.sleep})
	_, err := c.Get(context.Background(), url, nil)
	if err == nil || !strings.Contains(err.Error(), "after 4 attempts") {
		t.Fatalf("err = %v", err)
	}
	if len(s.delays) != 3 {
		t.Errorf("sleeps = %d, want 3", len(s.delays))
	}
}

func TestPrimaryRateLimitStopsImmediately(t *testing.T) {
	reset := time.Now().Add(37 * time.Minute).Unix()
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
		for _, token := range []string{"", "tok"} {
			t.Run(fmt.Sprintf("%d/token=%q", status, token), func(t *testing.T) {
				c, s, n := newClient(t, token, func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("X-RateLimit-Remaining", "0")
					w.Header().Set("X-RateLimit-Reset", fmt.Sprint(reset))
					w.WriteHeader(status)
				})
				_, err := get(t, c, "/")
				var rl *RateLimitError
				if !errors.As(err, &rl) {
					t.Fatalf("err = %v, want *RateLimitError", err)
				}
				if n.Load() != 1 || len(s.delays) != 0 {
					t.Errorf("requests = %d, sleeps = %d; must not retry into a hard limit", n.Load(), len(s.delays))
				}
				if rl.Reset.Unix() != reset {
					t.Errorf("Reset = %v, want unix %d", rl.Reset, reset)
				}
				if rl.Authenticated != (token != "") {
					t.Errorf("Authenticated = %v", rl.Authenticated)
				}
				msg := err.Error()
				if !strings.Contains(msg, "resets at") {
					t.Errorf("message lacks reset time: %q", msg)
				}
				if hasFix := strings.Contains(msg, "gh auth login"); hasFix == (token != "") {
					t.Errorf("auth fix in message = %v for token %q: %q", hasFix, token, msg)
				}
			})
		}
	}
}

func TestRateLimitWithoutResetHeader(t *testing.T) {
	c, _, _ := newClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
	})
	_, err := get(t, c, "/")
	if err == nil || !strings.Contains(err.Error(), "reset time unknown") {
		t.Fatalf("err = %v", err)
	}
}

func TestSecondaryLimitHonoursShortRetryAfter(t *testing.T) {
	var calls atomic.Int32
	c, s, n := newClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
	})
	resp, err := get(t, c, "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if n.Load() != 2 || len(s.delays) != 1 || s.delays[0] != 2*time.Second {
		t.Errorf("requests = %d, delays = %v", n.Load(), s.delays)
	}
}

func TestSecondaryLimitWithLongRetryAfterFails(t *testing.T) {
	c, s, n := newClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"message":"You have exceeded a secondary rate limit"}`)
	})
	_, err := get(t, c, "/")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 403 {
		t.Fatalf("err = %v", err)
	}
	if n.Load() != 1 || len(s.delays) != 0 {
		t.Errorf("requests = %d, sleeps = %d", n.Load(), len(s.delays))
	}
	if !strings.Contains(err.Error(), "secondary rate limit") {
		t.Errorf("message = %q", err)
	}
}

func TestRetryAfterOn503(t *testing.T) {
	var calls atomic.Int32
	c, s, _ := newClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	resp, err := get(t, c, "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(s.delays) != 1 || s.delays[0] != 3*time.Second {
		t.Errorf("delays = %v", s.delays)
	}
}

func TestPlainForbiddenIsNotRetried(t *testing.T) {
	c, _, n := newClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	_, err := get(t, c, "/")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || n.Load() != 1 {
		t.Fatalf("err = %v, requests = %d", err, n.Load())
	}
	if strings.Contains(err.Error(), "attempts") {
		t.Errorf("single attempt should not mention attempts: %q", err)
	}
}

func TestNotFound(t *testing.T) {
	for _, token := range []string{"", "tok"} {
		c, _, n := newClient(t, token, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		})
		_, err := get(t, c, "/repos/o/r")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
		var nf *NotFoundError
		if !errors.As(err, &nf) || !strings.Contains(nf.URL, "/repos/o/r") {
			t.Errorf("err = %#v", err)
		}
		if hint := strings.Contains(err.Error(), "private repository"); hint != (token == "") {
			t.Errorf("private-repo hint = %v with token %q: %q", hint, token, err)
		}
		if n.Load() != 1 {
			t.Errorf("404 must not be retried; requests = %d", n.Load())
		}
	}
}

func TestBadCredentials(t *testing.T) {
	c, _, n := newClient(t, "bad", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := get(t, c, "/")
	if !errors.Is(err, ErrBadCredentials) || n.Load() != 1 {
		t.Fatalf("err = %v, requests = %d", err, n.Load())
	}
	if strings.Contains(err.Error(), "bad") && strings.Contains(err.Error(), "Bearer") {
		t.Errorf("error must not leak the token: %q", err)
	}
}

func TestTokenOnlySentToGitHubHosts(t *testing.T) {
	var apiAuth, rawAuth, foreignAuth, redirectedAuth atomic.Value
	record := func(dst *atomic.Value) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { dst.Store(r.Header.Get("Authorization")) }
	}
	foreign := httptest.NewServer(record(&foreignAuth))
	defer foreign.Close()
	redirTarget := httptest.NewServer(record(&redirectedAuth))
	defer redirTarget.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, redirTarget.URL, http.StatusFound)
			return
		}
		apiAuth.Store(r.Header.Get("Authorization"))
	}))
	defer api.Close()
	raw := httptest.NewServer(record(&rawAuth))
	defer raw.Close()

	c := New(Options{BaseURL: api.URL, RawURL: raw.URL, Token: "secret"})
	for _, u := range []string{api.URL, raw.URL, foreign.URL, api.URL + "/redirect"} {
		resp, err := c.Get(context.Background(), u, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	for name, tc := range map[string]struct {
		got  *atomic.Value
		want string
	}{
		"api host":          {&apiAuth, "Bearer secret"},
		"raw host":          {&rawAuth, "Bearer secret"},
		"foreign host":      {&foreignAuth, ""},
		"redirect to other": {&redirectedAuth, ""},
	} {
		if got := tc.got.Load(); got != tc.want {
			t.Errorf("%s: Authorization = %q, want %q", name, got, tc.want)
		}
	}
}

func TestContextCancelledDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, Sleep: func(ctx context.Context, d time.Duration) error {
		cancel()
		return ctx.Err()
	}})
	_, err := c.Get(ctx, srv.URL, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if n.Load() != 1 {
		t.Errorf("requests = %d, want 1", n.Load())
	}
}

func TestContextDeadlineWithRealBackoff(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL}) // real sleep
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.Get(ctx, srv.URL, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("took %v, should return promptly", time.Since(start))
	}
	if n.Load() != 1 {
		t.Errorf("requests = %d, want 1", n.Load())
	}
}

func TestContextCancelledDuringRequest(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-block }))
	defer srv.Close()
	defer close(block)
	c := New(Options{BaseURL: srv.URL, Sleep: (&sleeper{}).sleep})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Get(ctx, srv.URL, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestInvalidURL(t *testing.T) {
	c := New(Options{})
	if _, err := c.Get(context.Background(), "http://bad host/\x7f", nil); err == nil {
		t.Fatal("expected error")
	}
}

func TestRateLimit(t *testing.T) {
	c, _, _ := newClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rate_limit" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{"resources":{"core":{"limit":60,"remaining":42,"reset":1893456000}}}`)
	})
	info, err := c.RateLimit(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Limit != 60 || info.Remaining != 42 || info.Reset.Unix() != 1893456000 {
		t.Errorf("info = %+v", info)
	}
}

func TestRateLimitErrors(t *testing.T) {
	c, _, _ := newClient(t, "", func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(w, "not json") })
	if _, err := c.RateLimit(context.Background()); err == nil || !strings.Contains(err.Error(), "decoding") {
		t.Errorf("err = %v", err)
	}
	c, _, _ = newClient(t, "", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })
	if _, err := c.RateLimit(context.Background()); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestBackoffBounds(t *testing.T) {
	for attempt := 1; attempt <= 3; attempt++ {
		full := baseBackoff << (attempt - 1)
		for i := 0; i < 200; i++ {
			if d := backoff(attempt); d < full/2 || d > full {
				t.Fatalf("backoff(%d) = %v, want within [%v, %v]", attempt, d, full/2, full)
			}
		}
	}
}

func TestRetryAfterParsing(t *testing.T) {
	for in, want := range map[string]bool{"5": true, " 5 ": true, "0": true, "": false, "abc": false, "-1": false, "Wed, 21 Oct 2026 07:28:00 GMT": false} {
		if _, ok := retryAfter(http.Header{"Retry-After": {in}}); ok != want {
			t.Errorf("retryAfter(%q) ok = %v, want %v", in, ok, want)
		}
	}
}

func TestErrorMessageIgnoresNonJSON(t *testing.T) {
	if got := errorMessage(strings.NewReader("<html>")); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestRedirectLoopIsCapped(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL, http.StatusFound)
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, Sleep: (&sleeper{}).sleep})
	_, err := c.Get(context.Background(), srv.URL, nil)
	if err == nil || !strings.Contains(err.Error(), "10 redirects") {
		t.Fatalf("err = %v", err)
	}
}

func TestCustomRedirectPolicyIsPreserved(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/next", http.StatusFound)
		}
	}))
	defer srv.Close()
	called := false
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		called = true
		return http.ErrUseLastResponse
	}}
	c := New(Options{BaseURL: srv.URL, HTTPClient: hc})
	resp, err := c.Get(context.Background(), srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !called || resp.StatusCode != http.StatusFound {
		t.Errorf("custom CheckRedirect called = %v, status = %d", called, resp.StatusCode)
	}
	if hc.CheckRedirect == nil {
		t.Error("caller's client must not be modified")
	}
}

func TestSleepCtx(t *testing.T) {
	if err := sleepCtx(context.Background(), time.Millisecond); err != nil {
		t.Errorf("err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepCtx(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestLogfReportsEveryAttemptWithoutTheToken(t *testing.T) {
	var lines []string
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	c := New(Options{
		BaseURL: srv.URL, Token: "super-secret-token", Sleep: (&sleeper{}).sleep,
		Logf: func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) },
	})
	resp, err := c.Get(context.Background(), srv.URL+"/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(lines) != 2 || !strings.Contains(lines[0], "GET "+srv.URL+"/x -> 502") ||
		!strings.Contains(lines[1], "-> 200") || !strings.Contains(lines[1], "[attempt 2]") {
		t.Errorf("lines = %q", lines)
	}
	for _, l := range lines {
		if strings.Contains(l, "super-secret-token") || strings.Contains(l, "Bearer") {
			t.Errorf("log line leaks the token: %q", l)
		}
	}
}

func TestLogfReportsNetworkErrors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	var lines []string
	c := New(Options{BaseURL: url, Sleep: (&sleeper{}).sleep, Logf: func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }})
	_, _ = c.Get(context.Background(), url, nil)
	if len(lines) != 4 || !strings.Contains(lines[0], "-> error:") {
		t.Errorf("lines = %q", lines)
	}
}
