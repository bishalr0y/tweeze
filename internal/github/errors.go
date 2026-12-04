package github

import (
	"errors"
	"fmt"
	"time"
)

// ErrNotFound matches (via errors.Is) any 404 response.
var ErrNotFound = errors.New("not found")

// ErrRefNotFound means a branch, tag or commit does not exist in a repository
// that does. GitHub answers 422 for these, so it is distinct from ErrNotFound
// (which, for the commits endpoint, can also mean the repository is missing).
var ErrRefNotFound = errors.New("ref not found")

// ErrBadCredentials matches (via errors.Is) any 401 response.
var ErrBadCredentials = errors.New("bad credentials")

const authFix = `run "gh auth login" or set GITHUB_TOKEN`

// NotFoundError is returned for a 404. It matches ErrNotFound.
type NotFoundError struct {
	URL           string
	Authenticated bool
	// Repo, when set ("owner/repo"), says the repository itself was not found
	// rather than something inside it; the message then names it and says what
	// to check.
	Repo string
}

func (e *NotFoundError) Error() string {
	if e.Repo != "" {
		msg := "repository " + e.Repo + " not found"
		if e.Authenticated {
			return msg + ": misspelled, or private and your token has no access? \"tweeze auth status\" shows which token is used"
		}
		return msg + ": misspelled, or private? " + authFix
	}
	msg := "not found: " + e.URL
	if !e.Authenticated {
		msg += " (if this is a private repository, authenticate: " + authFix + ")"
	}
	return msg
}

// Unwrap makes errors.Is(err, ErrNotFound) work.
func (e *NotFoundError) Unwrap() error { return ErrNotFound }

// RateLimitError is returned, without retrying, when the primary rate limit is
// exhausted.
type RateLimitError struct {
	// Reset is when the limit resets; zero if GitHub did not say.
	Reset         time.Time
	Authenticated bool
}

func (e *RateLimitError) Error() string {
	msg := "GitHub API rate limit exceeded"
	if e.Reset.IsZero() {
		msg += " (reset time unknown)"
	} else {
		msg += fmt.Sprintf(", resets at %s (in %s)", e.Reset.Local().Format("15:04:05 MST"),
			time.Until(e.Reset).Round(time.Second))
	}
	if !e.Authenticated {
		msg += "; unauthenticated requests are limited to 60/hour: " + authFix
	}
	return msg
}

// APIError is any other non-2xx response, after retries are exhausted or when
// the failure is not retryable.
type APIError struct {
	Status   int
	URL      string
	Message  string // GitHub's "message" field, if any
	Attempts int
}

func (e *APIError) Error() string {
	msg := fmt.Sprintf("GET %s: HTTP %d", e.URL, e.Status)
	if e.Message != "" {
		msg += ": " + e.Message
	}
	if e.Attempts > 1 {
		msg += fmt.Sprintf(" (after %d attempts)", e.Attempts)
	}
	return msg
}
