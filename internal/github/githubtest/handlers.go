package githubtest

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

const rawAccept = "application/vnd.github.raw+json"

// serveAPI routes api.github.com style requests. s.mu is held.
func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request, authed bool) {
	segs := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	s.rateLimitHeaders(w, authed)

	if segs[0] == "rate_limit" {
		limit, remaining := s.limits(authed)
		writeJSON(w, http.StatusOK, map[string]any{"resources": map[string]any{
			"core": map[string]any{"limit": limit, "remaining": remaining, "reset": s.reset.Unix()},
		}})
		return
	}
	if s.rateLimited {
		writeJSON(w, http.StatusForbidden, map[string]string{"message": "API rate limit exceeded"})
		return
	}
	if segs[0] == "user" {
		if !authed {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Requires authentication"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"login": "tester"})
		return
	}
	if segs[0] != "repos" || len(segs) < 3 {
		notFound(w)
		return
	}
	repo := s.repo(segs[1], segs[2], authed)
	if repo == nil {
		notFound(w)
		return
	}
	rest := segs[3:]
	if len(rest) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"full_name": repo.owner + "/" + repo.name, "private": repo.private, "default_branch": repo.defaultBranch,
		})
		return
	}
	switch rest[0] {
	case "commits":
		repo.serveCommit(w, r, strings.Join(rest[1:], "/"))
	case "git":
		if len(rest) < 3 {
			notFound(w)
			return
		}
		id := strings.Join(rest[2:], "/")
		switch rest[1] {
		case "trees":
			s.serveTree(w, r, repo, id)
		case "blobs":
			repo.serveBlob(w, r, id)
		default:
			notFound(w)
		}
	case "contents":
		repo.serveContents(w, r, strings.Join(rest[1:], "/"))
	case "branches":
		repo.serveRefList(w, r, repo.branches)
	case "tags":
		repo.serveRefList(w, r, repo.tags)
	default:
		notFound(w)
	}
}

// serveCommit answers GET /commits/{ref}. Like GitHub, an unknown ref in an
// existing repo is a 422, not a 404.
func (repo *Repo) serveCommit(w http.ResponseWriter, r *http.Request, ref string) {
	c, ok := repo.resolve(ref)
	if !ok {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "No commit found for SHA: " + ref})
		return
	}
	if r.Header.Get("Accept") == "application/vnd.github.sha" {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprint(w, c.sha)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sha": c.sha})
}

type treeJSON struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
	Size int64  `json:"size,omitempty"`
}

// treeFor finds a tree by tree sha, commit sha or ref.
func (repo *Repo) treeFor(id string) ([]treeEntry, bool) {
	if t, ok := repo.trees[id]; ok {
		return t, true
	}
	if c, ok := repo.resolve(id); ok {
		return repo.trees[c.tree], true
	}
	return nil, false
}

func (s *Server) serveTree(w http.ResponseWriter, r *http.Request, repo *Repo, id string) {
	entries, ok := repo.treeFor(id)
	if !ok {
		notFound(w)
		return
	}
	var out []treeJSON
	var walk func(prefix string, es []treeEntry)
	recursive := r.URL.Query().Get("recursive") != ""
	walk = func(prefix string, es []treeEntry) {
		for _, e := range es {
			out = append(out, treeJSON{Path: prefix + e.name, Mode: e.mode, Type: e.typ, SHA: e.sha, Size: e.size})
			if recursive && e.typ == "tree" {
				walk(prefix+e.name+"/", repo.trees[e.sha])
			}
		}
	}
	walk("", entries)
	truncated := false
	if recursive && s.truncate {
		truncated = true
		out = out[:len(out)/2]
	}
	if out == nil {
		out = []treeJSON{}
	}
	// As on GitHub, "sha" echoes the id that was requested.
	writeJSON(w, http.StatusOK, map[string]any{"sha": id, "tree": out, "truncated": truncated})
}

func (repo *Repo) serveBlob(w http.ResponseWriter, r *http.Request, sha string) {
	content, ok := repo.blobs[sha]
	if !ok {
		notFound(w)
		return
	}
	if r.Header.Get("Accept") == rawAccept {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(content)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sha": sha, "size": len(content), "encoding": "base64",
		"content": base64.StdEncoding.EncodeToString(content),
	})
}

func (repo *Repo) serveContents(w http.ResponseWriter, r *http.Request, p string) {
	ref := r.URL.Query().Get("ref")
	if ref == "" {
		ref = repo.defaultBranch
	}
	c, ok := repo.resolve(ref)
	if !ok {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "No commit found for the ref " + ref})
		return
	}
	n, ok := c.files[p]
	if !ok || n.typ != "blob" {
		notFound(w)
		return
	}
	content := repo.blobs[n.sha]
	if r.Header.Get("Accept") == rawAccept {
		w.Header().Set("Content-Type", "application/vnd.github.raw+json")
		_, _ = w.Write(content)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"type": "file", "path": p, "sha": n.sha, "size": len(content),
		"encoding": "base64", "content": base64.StdEncoding.EncodeToString(content),
	})
}

// serveRefList serves /branches or /tags, alphabetical and paginated with a
// Link header like GitHub (per_page default 30, max 100).
func (repo *Repo) serveRefList(w http.ResponseWriter, r *http.Request, refs map[string]string) {
	q := r.URL.Query()
	perPage, _ := strconv.Atoi(q.Get("per_page"))
	if perPage <= 0 {
		perPage = 30
	}
	perPage = min(perPage, 100)
	page, _ := strconv.Atoi(q.Get("page"))
	if page <= 0 {
		page = 1
	}
	names := make([]string, 0, len(refs))
	for n := range refs {
		names = append(names, n)
	}
	sort.Strings(names)

	start := min((page-1)*perPage, len(names))
	end := min(start+perPage, len(names))
	items := make([]map[string]any, 0, end-start)
	for _, n := range names[start:end] {
		items = append(items, map[string]any{"name": n, "commit": map[string]string{"sha": refs[n]}})
	}
	if end < len(names) {
		next := url.Values{"per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(page + 1)}}
		last := (len(names) + perPage - 1) / perPage
		lastQ := url.Values{"per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(last)}}
		base := repo.srv.api.URL + r.URL.Path
		w.Header().Set("Link", fmt.Sprintf(`<%s?%s>; rel="next", <%s?%s>; rel="last"`,
			base, next.Encode(), base, lastQ.Encode()))
	}
	writeJSON(w, http.StatusOK, items)
}

// serveRaw serves raw.githubusercontent.com style requests: /{o}/{r}/{ref}/{path}.
func (s *Server) serveRaw(w http.ResponseWriter, r *http.Request, authed bool) {
	segs := strings.SplitN(strings.Trim(r.URL.Path, "/"), "/", 4)
	if len(segs) < 4 {
		http.Error(w, "404: Not Found", http.StatusNotFound)
		return
	}
	repo := s.repo(segs[0], segs[1], authed)
	if repo == nil {
		http.Error(w, "404: Not Found", http.StatusNotFound)
		return
	}
	c, ok := repo.resolve(segs[2])
	if !ok {
		http.Error(w, "404: Not Found", http.StatusNotFound)
		return
	}
	n, ok := c.files[segs[3]]
	if !ok || n.typ != "blob" {
		http.Error(w, "404: Not Found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(repo.blobs[n.sha])
}
