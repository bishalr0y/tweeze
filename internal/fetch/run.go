package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bishalr0y/tweeze/internal/githash"
	"github.com/bishalr0y/tweeze/internal/github"
)

const (
	tmpSuffix     = ".tweeze-tmp"
	lfsPrefix     = "version https://git-lfs.github.com/spec/v1"
	progressEvery = 50 * time.Millisecond
	defaultJobs   = 8
)

// goos is overridden in tests to exercise the Windows symlink rule.
var goos = runtime.GOOS

// Content supplies file bytes at a commit. *github.Client implements it.
type Content interface {
	FileContent(ctx context.Context, owner, repo, commit, path string) (io.ReadCloser, error)
}

// Options configures Run.
type Options struct {
	// Jobs is the number of parallel workers (default 8).
	Jobs int
	// Force allows overwriting existing files.
	Force bool
}

// ConflictError is returned (inside Failed) when files already exist and
// Force is not set. Nothing has been written when it is reported.
type ConflictError struct{ Paths []string }

func (e *ConflictError) Error() string {
	shown := e.Paths
	more := ""
	if len(shown) > 5 {
		more = fmt.Sprintf(" and %d more", len(shown)-5)
		shown = shown[:5]
	}
	return fmt.Sprintf("refusing to overwrite %d existing file(s): %s%s (use --force to overwrite)",
		len(e.Paths), strings.Join(shown, ", "), more)
}

// Run writes the plan to disk and streams Events. The channel ends with exactly
// one Done or Failed and is then closed. Consumers must read until it closes
// (after cancelling ctx, keep draining). It stops at the first error and
// cancels the remaining workers; files already completed stay in place, and no
// partial file is ever left behind.
func Run(ctx context.Context, content Content, plan *Plan, opts Options) <-chan Event {
	ch := make(chan Event, 64)
	go func() {
		defer close(ch)
		run(ctx, content, plan, opts, ch)
	}()
	return ch
}

func run(ctx context.Context, content Content, plan *Plan, opts Options, ch chan<- Event) {
	start := time.Now()
	if err := preflight(plan, opts.Force); err != nil {
		ch <- Failed{Err: err}
		return
	}

	var todo []Job
	var bytes int64
	for _, j := range plan.Jobs {
		if reason := skipReason(j); reason != "" {
			continue
		}
		todo = append(todo, j)
		bytes += j.Entry.Size
	}
	ch <- Planned{Files: len(todo), Bytes: bytes}
	for _, j := range plan.Jobs {
		if reason := skipReason(j); reason != "" {
			ch <- Warning{Path: j.Rel, Msg: reason}
		}
	}

	workers := opts.Jobs
	if workers <= 0 {
		workers = defaultJobs
	}
	workers = min(workers, max(len(todo), 1))

	rctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		firstErr  error
		errOnce   sync.Once
		doneFiles atomic.Int64
		doneBytes atomic.Int64
		wg        sync.WaitGroup
		queue     = make(chan Job)
	)
	fail := func(err error) {
		errOnce.Do(func() {
			firstErr = err
			cancel()
		})
	}
	w := &worker{content: content, plan: plan, force: opts.Force, ch: ch}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range queue {
				if rctx.Err() != nil {
					continue // another worker failed or the caller cancelled
				}
				n, err := w.do(rctx, j)
				if err != nil {
					fail(fmt.Errorf("%s: %w", j.Rel, err))
					continue // drain the queue so the feeder never blocks
				}
				doneFiles.Add(1)
				doneBytes.Add(n)
			}
		}()
	}
feed:
	for _, j := range todo {
		select {
		case queue <- j:
		case <-rctx.Done():
			break feed
		}
	}
	close(queue)
	wg.Wait()

	switch {
	case firstErr != nil:
		ch <- Failed{Err: firstErr}
	case ctx.Err() != nil:
		ch <- Failed{Err: ctx.Err()}
	default:
		ch <- Done{Files: int(doneFiles.Load()), Bytes: doneBytes.Load(), Elapsed: time.Since(start)}
	}
}

// skipReason says why a job is not written, or "" if it is.
func skipReason(j Job) string {
	switch {
	case j.Entry.Type == github.TypeCommit:
		return "skipped submodule (submodules are not downloaded)"
	case j.Entry.IsSymlink() && goos == "windows":
		return "skipped symlink (symlinks are not created on Windows)"
	}
	return ""
}

// preflight refuses, before writing anything, to clobber existing files.
func preflight(plan *Plan, force bool) error {
	var conflicts []string
	for _, j := range plan.Jobs {
		if skipReason(j) != "" {
			continue
		}
		st, err := os.Lstat(j.Local)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return fmt.Errorf("checking %s: %w", j.Local, err)
		case st.IsDir():
			return fmt.Errorf("cannot write %s: a directory exists at that path", j.Local)
		case !force:
			conflicts = append(conflicts, j.Local)
		}
	}
	if len(conflicts) > 0 {
		return &ConflictError{Paths: conflicts}
	}
	return nil
}

type worker struct {
	content Content
	plan    *Plan
	force   bool
	ch      chan<- Event
}

// do materialises one job and returns the bytes written.
func (w *worker) do(ctx context.Context, j Job) (int64, error) {
	w.ch <- FileStarted{Path: j.Rel, Size: j.Entry.Size}
	var n int64
	var err error
	if j.Entry.IsSymlink() {
		n, err = w.symlink(ctx, j)
	} else {
		n, err = w.file(ctx, j)
	}
	if err != nil {
		return 0, err
	}
	w.ch <- FileDone{Path: j.Rel, Bytes: n}
	return n, nil
}

func (w *worker) open(ctx context.Context, j Job) (io.ReadCloser, error) {
	r := w.plan.Resolved
	return w.content.FileContent(ctx, r.Owner, r.Repo, r.Commit, j.RepoPath)
}

func (w *worker) file(ctx context.Context, j Job) (n int64, err error) {
	rc, err := w.open(ctx, j)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rc.Close() }()

	if err := os.MkdirAll(filepath.Dir(j.Local), 0o755); err != nil {
		return 0, err
	}
	perm := os.FileMode(0o644)
	if j.Entry.IsExecutable() {
		perm = 0o755
	}
	tmp := j.Local + tmpSuffix
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()

	hasher := githash.New(j.Entry.Size)
	head := &prefixWriter{max: len(lfsPrefix)}
	prog := &progressWriter{path: j.Rel, ch: w.ch}
	dst := io.MultiWriter(f, hasher, head, prog)
	if _, err := io.Copy(dst, &ctxReader{ctx: ctx, r: rc}); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if got := githash.Sum(hasher); got != j.Entry.SHA {
		return 0, fmt.Errorf("hash mismatch (got blob %s, expected %s): the download was corrupted or truncated", got, j.Entry.SHA)
	}
	if err := f.Close(); err != nil {
		return 0, err
	}
	if !w.force {
		if _, err := os.Lstat(j.Local); err == nil {
			return 0, &ConflictError{Paths: []string{j.Local}}
		}
	}
	if err := os.Rename(tmp, j.Local); err != nil {
		return 0, err
	}
	committed = true
	if strings.HasPrefix(string(head.buf), lfsPrefix) {
		w.ch <- Warning{Path: j.Rel, Msg: "Git LFS pointer file written; LFS content is not downloaded"}
	}
	return prog.n, nil
}

func (w *worker) symlink(ctx context.Context, j Job) (int64, error) {
	rc, err := w.open(ctx, j)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(io.LimitReader(&ctxReader{ctx: ctx, r: rc}, 4097))
	if err != nil {
		return 0, err
	}
	if len(b) > 4096 {
		return 0, errors.New("symlink target is implausibly long")
	}
	if got := githash.Bytes(b); got != j.Entry.SHA {
		return 0, fmt.Errorf("hash mismatch (got blob %s, expected %s)", got, j.Entry.SHA)
	}
	target := string(b)
	if err := os.MkdirAll(filepath.Dir(j.Local), 0o755); err != nil {
		return 0, err
	}
	if w.force {
		if err := os.Remove(j.Local); err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
	}
	if err := os.Symlink(target, j.Local); err != nil {
		return 0, err
	}
	if escapes(j.Rel, target) {
		w.ch <- Warning{Path: j.Rel, Msg: fmt.Sprintf("symlink points outside the download: %s -> %s", j.Rel, target)}
	}
	return int64(len(b)), nil
}

// escapes reports whether a symlink at rel with the given target resolves
// outside the destination directory.
func escapes(rel, target string) bool {
	if filepath.IsAbs(target) || strings.HasPrefix(target, "/") {
		return true
	}
	joined := filepath.Join(filepath.Dir(filepath.FromSlash(rel)), filepath.FromSlash(target))
	return !filepath.IsLocal(joined)
}

// ctxReader fails reads once ctx is done, even if the underlying body does not.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// prefixWriter keeps the first max bytes written, to sniff for an LFS pointer.
type prefixWriter struct {
	max int
	buf []byte
}

func (p *prefixWriter) Write(b []byte) (int, error) {
	if room := p.max - len(p.buf); room > 0 {
		p.buf = append(p.buf, b[:min(room, len(b))]...)
	}
	return len(b), nil
}

// progressWriter counts bytes and emits throttled, droppable Progress events.
type progressWriter struct {
	path string
	ch   chan<- Event
	n    int64
	last time.Time
}

func (p *progressWriter) Write(b []byte) (int, error) {
	p.n += int64(len(b))
	if now := time.Now(); now.Sub(p.last) >= progressEvery {
		p.last = now
		select {
		case p.ch <- Progress{Path: p.path, Bytes: p.n}:
		default: // consumer is slow: drop, the next event is cumulative anyway
		}
	}
	return len(b), nil
}
