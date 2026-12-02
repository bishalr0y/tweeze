// Package githubtest is an in-memory fake of the parts of GitHub that tweeze
// uses, served over httptest. It is shared by the tests of every package.
//
// It serves two hosts, like the real thing: an API host (APIURL) and a raw
// content host (RawURL). Blob and tree SHAs are real git object ids, so tests
// can check hashes against "git hash-object".
//
//	srv := githubtest.New(t)
//	repo := srv.AddRepo("o", "r")
//	c1 := repo.Commit("main", map[string]string{"a.txt": "hi"})
//	client := srv.Client("")
package githubtest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bishalr0y/tweeze/internal/github"
)

// Request is one request seen by the fake, for assertions.
type Request struct {
	Host          string // "api" or "raw"
	Method        string
	Path          string // decoded
	EscapedPath   string // as sent on the wire
	Query         string
	Authorization string
}

type failRule struct {
	substr string
	status int
	left   int
}

// Server is the fake GitHub.
type Server struct {
	t        testing.TB
	api, raw *httptest.Server

	mu          sync.Mutex
	repos       map[string]*Repo
	reqs        []Request
	token       string
	truncate    bool
	rateLimited bool
	fails       []*failRule
	reset       time.Time
}

// New starts a fake GitHub that is shut down when the test ends.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{t: t, repos: map[string]*Repo{}, reset: time.Now().Add(time.Hour)}
	s.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.serve("api", w, r) }))
	s.raw = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.serve("raw", w, r) }))
	t.Cleanup(func() { s.api.Close(); s.raw.Close() })
	return s
}

// APIURL is the base URL of the API host.
func (s *Server) APIURL() string { return s.api.URL }

// RawURL is the base URL of the raw content host.
func (s *Server) RawURL() string { return s.raw.URL }

// Client returns a github.Client wired to this server. Retry sleeps are
// skipped so failure tests run instantly.
func (s *Server) Client(token string) *github.Client {
	return github.New(s.Options(token))
}

// Options returns client options wired to this server (with instant retry
// sleeps), for tests that need to set more fields such as Logf.
func (s *Server) Options(token string) github.Options {
	return github.Options{
		BaseURL: s.api.URL,
		RawURL:  s.raw.URL,
		Token:   token,
		Sleep:   func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}
}

// AddRepo creates a repository (default branch "main", public).
func (s *Server) AddRepo(owner, name string, opts ...RepoOption) *Repo {
	r := &Repo{
		srv: s, owner: owner, name: name, defaultBranch: "main",
		commits: map[string]*commit{}, branches: map[string]string{}, tags: map[string]string{},
		blobs: map[string][]byte{}, trees: map[string][]treeEntry{},
	}
	for _, o := range opts {
		o(r)
	}
	s.mu.Lock()
	s.repos[owner+"/"+name] = r
	s.mu.Unlock()
	return r
}

// RequireToken makes the fake validate tokens: private repos answer 404
// without one, and any other token answers 401. Without RequireToken any
// non-empty token is accepted.
func (s *Server) RequireToken(token string) {
	s.mu.Lock()
	s.token = token
	s.mu.Unlock()
}

// TruncateTrees makes recursive tree requests answer with a partial list and
// "truncated": true, as GitHub does for very large repositories.
func (s *Server) TruncateTrees(on bool) {
	s.mu.Lock()
	s.truncate = on
	s.mu.Unlock()
}

// RateLimited makes every API request answer with an exhausted primary rate
// limit (403 and X-RateLimit-Remaining: 0). /rate_limit and the raw host are
// unaffected.
func (s *Server) RateLimited(on bool) {
	s.mu.Lock()
	s.rateLimited = on
	s.mu.Unlock()
}

// FailNext answers the next n requests whose decoded path contains substr
// with the given status (on either host).
func (s *Server) FailNext(substr string, status, n int) {
	s.mu.Lock()
	s.fails = append(s.fails, &failRule{substr: substr, status: status, left: n})
	s.mu.Unlock()
}

// Requests returns a copy of the request log.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.reqs...)
}

// ResetRequests clears the request log.
func (s *Server) ResetRequests() {
	s.mu.Lock()
	s.reqs = nil
	s.mu.Unlock()
}

// Count returns how many logged requests went to host ("api", "raw" or ""
// for either) with a decoded path containing substr.
func (s *Server) Count(host, substr string) int {
	n := 0
	for _, r := range s.Requests() {
		if (host == "" || r.Host == host) && strings.Contains(r.Path, substr) {
			n++
		}
	}
	return n
}

func (s *Server) serve(host string, w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.reqs = append(s.reqs, Request{
		Host: host, Method: r.Method, Path: r.URL.Path, EscapedPath: r.URL.EscapedPath(),
		Query: r.URL.RawQuery, Authorization: r.Header.Get("Authorization"),
	})

	for _, f := range s.fails {
		if f.left > 0 && strings.Contains(r.URL.Path, f.substr) {
			f.left--
			writeJSON(w, f.status, map[string]string{"message": "injected failure"})
			return
		}
	}

	authed := false
	if h := r.Header.Get("Authorization"); h != "" {
		tok := strings.TrimPrefix(h, "Bearer ")
		if s.token != "" && tok != s.token {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
			return
		}
		authed = true
	}

	if host == "raw" {
		s.serveRaw(w, r, authed)
		return
	}
	s.serveAPI(w, r, authed)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func notFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
}

// repo looks up a repo, hiding private ones from unauthenticated callers.
func (s *Server) repo(owner, name string, authed bool) *Repo {
	r := s.repos[owner+"/"+name]
	if r == nil || (r.private && !authed) {
		return nil
	}
	return r
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (s *Server) limits(authed bool) (limit, remaining int) {
	limit = 60
	if authed {
		limit = 5000
	}
	used := 0
	for _, r := range s.reqs {
		if r.Host == "api" && r.Path != "/rate_limit" {
			used++
		}
	}
	remaining = max(limit-used, 0)
	if s.rateLimited {
		remaining = 0
	}
	return limit, remaining
}

func (s *Server) rateLimitHeaders(w http.ResponseWriter, authed bool) {
	limit, remaining := s.limits(authed)
	w.Header().Set("X-RateLimit-Limit", fmt.Sprint(limit))
	w.Header().Set("X-RateLimit-Remaining", fmt.Sprint(remaining))
	w.Header().Set("X-RateLimit-Reset", fmt.Sprint(s.reset.Unix()))
}

// Repo returns a repository previously created with AddRepo, failing the test
// if it does not exist.
func (s *Server) Repo(owner, name string) *Repo {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.repos[owner+"/"+name]
	if r == nil {
		s.t.Fatalf("githubtest: no repo %s/%s", owner, name)
	}
	return r
}
