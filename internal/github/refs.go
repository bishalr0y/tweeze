package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// MaxRefs caps how many branches (or tags) are listed. Repositories can have
// tens of thousands; the first thousand is plenty for a picker, and a ref that
// is not listed can still be typed.
const MaxRefs = 1000

// RefList is a page-joined list of branch or tag names.
type RefList struct {
	// Names are in the order GitHub returned them.
	Names []string
	// Truncated is true when there were more than MaxRefs and the rest was
	// left out.
	Truncated bool
}

// Branches lists the repository's branches.
func (c *Client) Branches(ctx context.Context, owner, repo string) (RefList, error) {
	return c.listRefs(ctx, owner, repo, "branches")
}

// Tags lists the repository's tags.
func (c *Client) Tags(ctx context.Context, owner, repo string) (RefList, error) {
	return c.listRefs(ctx, owner, repo, "tags")
}

// listRefs follows the Link header from page to page, 100 names at a time,
// until the list ends or MaxRefs names are in hand.
func (c *Client) listRefs(ctx context.Context, owner, repo, kind string) (RefList, error) {
	var out RefList
	next := c.repoURL(owner, repo, kind) + "?per_page=100"
	for next != "" {
		page, link, err := c.refPage(ctx, next)
		if err != nil {
			return RefList{}, err
		}
		out.Names = append(out.Names, page...)
		next = link
		if len(out.Names) >= MaxRefs {
			if len(out.Names) > MaxRefs || next != "" {
				out.Truncated = true
			}
			out.Names = out.Names[:MaxRefs]
			break
		}
	}
	return out, nil
}

func (c *Client) refPage(ctx context.Context, u string) (names []string, next string, err error) {
	resp, err := c.Get(ctx, u, nil)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var items []struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return nil, "", fmt.Errorf("GET %s: decoding response: %w", u, err)
	}
	for _, it := range items {
		names = append(names, it.Name)
	}
	return names, nextLink(resp.Header), nil
}

// nextLink returns the rel="next" target of a Link header, or "". The client
// only sends the token to GitHub's own hosts, so a hostile target cannot get
// it.
func nextLink(h http.Header) string {
	for _, part := range strings.Split(h.Get("Link"), ",") {
		if !strings.Contains(part, `rel="next"`) {
			continue
		}
		part = strings.TrimSpace(part)
		lo, hi := strings.Index(part, "<"), strings.Index(part, ">")
		if lo == 0 && hi > lo {
			return part[lo+1 : hi]
		}
	}
	return ""
}
