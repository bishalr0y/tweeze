package github

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

// TokenSource says where the active token came from.
type TokenSource int

const (
	// SourceNone means no token was found: requests are unauthenticated (60 req/hr).
	SourceNone TokenSource = iota
	// SourceFlag is the --token flag.
	SourceFlag
	// SourceGitHubToken is the GITHUB_TOKEN environment variable.
	SourceGitHubToken
	// SourceGHToken is the GH_TOKEN environment variable.
	SourceGHToken
	// SourceGHCLI is the output of "gh auth token".
	SourceGHCLI
)

// String returns a human readable name, used by "auth status" and -v output.
func (s TokenSource) String() string {
	switch s {
	case SourceFlag:
		return "--token flag"
	case SourceGitHubToken:
		return "GITHUB_TOKEN"
	case SourceGHToken:
		return "GH_TOKEN"
	case SourceGHCLI:
		return "gh auth token"
	default:
		return "none"
	}
}

// AuthEnv holds the lookups ResolveTokenWith depends on, so they can be faked.
type AuthEnv struct {
	// Getenv looks up an environment variable.
	Getenv func(string) string
	// GHAuthToken returns the output of "gh auth token". An error means gh is
	// absent or not logged in, and is ignored by the chain.
	GHAuthToken func() (string, error)
}

// ResolveToken finds a token in this order: the flag value, GITHUB_TOKEN,
// GH_TOKEN, "gh auth token", then none.
func ResolveToken(flag string) (string, TokenSource) {
	return ResolveTokenWith(flag, AuthEnv{Getenv: os.Getenv, GHAuthToken: ghAuthToken})
}

// ResolveTokenWith is ResolveToken with injectable environment lookups.
func ResolveTokenWith(flag string, env AuthEnv) (string, TokenSource) {
	if t := strings.TrimSpace(flag); t != "" {
		return t, SourceFlag
	}
	if t := strings.TrimSpace(env.Getenv("GITHUB_TOKEN")); t != "" {
		return t, SourceGitHubToken
	}
	if t := strings.TrimSpace(env.Getenv("GH_TOKEN")); t != "" {
		return t, SourceGHToken
	}
	if out, err := env.GHAuthToken(); err == nil {
		if t := strings.TrimSpace(out); t != "" {
			return t, SourceGHCLI
		}
	}
	return "", SourceNone
}

func ghAuthToken() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", "auth", "token").Output()
	return string(out), err
}
