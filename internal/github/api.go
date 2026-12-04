package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/bishalr0y/tweeze/internal/source"
)

const rawAccept = "application/vnd.github.raw+json"

var commitSHARe = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// Resolved is a source pinned to a commit.
type Resolved struct {
	Owner string
	Repo  string
	// Ref is the branch, tag or SHA the user asked for; the default branch
	// name when none was given.
	Ref string
	// Commit is the commit SHA Ref resolved to. Use it for every later call.
	Commit string
	// Path is the path inside the repository ("" for the root).
	Path string
	// Kind is a hint carried over from the source URL.
	Kind source.Kind
}

// escapePath percent-escapes every segment of a slash-separated path.
func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// repoURL builds an API URL under /repos/{owner}/{repo}. Each part must
// already be escaped.
func (c *Client) repoURL(owner, repo string, parts ...string) string {
	u := c.baseURL + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
	for _, p := range parts {
		u += "/" + p
	}
	return u
}

// DefaultBranch returns the repository's default branch name.
func (c *Client) DefaultBranch(ctx context.Context, owner, repo string) (string, error) {
	var out struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := c.GetJSON(ctx, c.repoURL(owner, repo), &out); err != nil {
		var nf *NotFoundError
		if errors.As(err, &nf) {
			nf.Repo = owner + "/" + repo // say which repository, and what to check
		}
		return "", err
	}
	if out.DefaultBranch == "" {
		return "", fmt.Errorf("%s/%s: GitHub returned no default branch", owner, repo)
	}
	return out.DefaultBranch, nil
}

// User returns the login of the authenticated user (GET /user). It fails with
// ErrBadCredentials if the token is rejected, and is only meaningful when the
// client has a token.
func (c *Client) User(ctx context.Context) (string, error) {
	var out struct {
		Login string `json:"login"`
	}
	if err := c.GetJSON(ctx, c.baseURL+"/user", &out); err != nil {
		return "", err
	}
	return out.Login, nil
}

// ResolveRef resolves a branch, tag or SHA to a full commit SHA. A ref that
// does not exist in an existing repository yields ErrRefNotFound; a 404
// (missing or private repository) yields ErrNotFound.
func (c *Client) ResolveRef(ctx context.Context, owner, repo, ref string) (string, error) {
	if ref == "" {
		return "", errors.New("empty ref")
	}
	u := c.repoURL(owner, repo, "commits", escapePath(ref))
	resp, err := c.Get(ctx, u, http.Header{"Accept": {"application/vnd.github.sha"}})
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnprocessableEntity {
			return "", fmt.Errorf("%w: %q in %s/%s", ErrRefNotFound, ref, owner, repo)
		}
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	if err != nil {
		return "", fmt.Errorf("reading commit sha: %w", err)
	}
	sha := strings.TrimSpace(string(body))
	if !commitSHARe.MatchString(sha) {
		return "", fmt.Errorf("unexpected commit sha %q for ref %q", sha, ref)
	}
	return sha, nil
}

// Resolve pins a parsed source to a commit. With no ref it uses the default
// branch. For tree/blob/raw URLs whose ref may contain "/", it tries the
// candidate splits longest first and takes the first ref that exists.
func (c *Client) Resolve(ctx context.Context, src source.Source) (Resolved, error) {
	res := Resolved{Owner: src.Owner, Repo: src.Repo, Kind: src.Kind}
	candidates := src.RefCandidates()

	if len(candidates) == 1 && candidates[0].Ref == "" {
		branch, err := c.DefaultBranch(ctx, src.Owner, src.Repo)
		if err != nil {
			return Resolved{}, err
		}
		candidates[0].Ref = branch
	}

	tried := make([]string, 0, len(candidates))
	for _, cand := range candidates {
		sha, err := c.ResolveRef(ctx, src.Owner, src.Repo, cand.Ref)
		if err == nil {
			res.Ref, res.Path, res.Commit = cand.Ref, cand.Path, sha
			return res, nil
		}
		if !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrRefNotFound) {
			return Resolved{}, err
		}
		tried = append(tried, fmt.Sprintf("%q", cand.Ref))
	}

	// Nothing resolved. Tell a missing/private repo apart from a missing ref.
	if _, err := c.DefaultBranch(ctx, src.Owner, src.Repo); err != nil {
		return Resolved{}, err
	}
	return Resolved{}, fmt.Errorf("%w: tried %s in %s/%s", ErrRefNotFound, strings.Join(tried, ", "), src.Owner, src.Repo)
}

// Blob returns the content of a git blob by SHA (used for merge bases and diffs).
func (c *Client) Blob(ctx context.Context, owner, repo, blobSHA string) ([]byte, error) {
	u := c.repoURL(owner, repo, "git", "blobs", url.PathEscape(blobSHA))
	resp, err := c.Get(ctx, u, http.Header{"Accept": {rawAccept}})
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading blob %s: %w", blobSHA, err)
	}
	return b, nil
}

// FileContent streams a file at a commit. It tries raw.githubusercontent.com
// first, which does not count against the API rate limit. If that answers 404
// while authenticated (a private repository), it falls back to the contents
// API, and remembers that for the rest of the repository's files. The caller
// must close the returned body.
func (c *Client) FileContent(ctx context.Context, owner, repo, commitSHA, path string) (io.ReadCloser, error) {
	key := owner + "/" + repo
	if _, skip := c.rawSkip.Load(key); !skip {
		rawURL := c.rawURL + "/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) +
			"/" + url.PathEscape(commitSHA) + "/" + escapePath(path)
		resp, err := c.Get(ctx, rawURL, nil)
		if err == nil {
			return resp.Body, nil
		}
		if !errors.Is(err, ErrNotFound) || !c.Authenticated() {
			return nil, err
		}
	}
	u := c.repoURL(owner, repo, "contents", escapePath(path)) + "?ref=" + url.QueryEscape(commitSHA)
	resp, err := c.Get(ctx, u, http.Header{"Accept": {rawAccept}})
	if err != nil {
		return nil, err
	}
	c.rawSkip.Store(key, true)
	return resp.Body, nil
}
