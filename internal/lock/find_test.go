package lock

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func touch(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("version = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func resolved(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestFindWalksUpLikeGoMod(t *testing.T) {
	root := resolved(t, t.TempDir())
	lockPath := filepath.Join(root, FileName)
	touch(t, lockPath)
	deep := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, start := range []string{root, filepath.Join(root, "a"), deep} {
		got, err := findUp(start, root)
		if err != nil || resolved(t, got) != lockPath {
			t.Errorf("findUp(%q) = %q, %v; want %q", start, got, err, lockPath)
		}
	}
}

func TestFindPrefersTheNearestLockfile(t *testing.T) {
	root := resolved(t, t.TempDir())
	touch(t, filepath.Join(root, FileName))
	inner := filepath.Join(root, "sub")
	touch(t, filepath.Join(inner, FileName))
	if err := os.MkdirAll(filepath.Join(inner, "deeper"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := findUp(filepath.Join(inner, "deeper"), root)
	if err != nil || resolved(t, got) != filepath.Join(inner, FileName) {
		t.Errorf("got %q, %v; want the nearest lockfile", got, err)
	}
}

func TestFindNotFound(t *testing.T) {
	root := resolved(t, t.TempDir())
	deep := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := findUp(deep, root); !errors.Is(err, ErrNoLockfile) {
		t.Errorf("err = %v, want ErrNoLockfile", err)
	}
}

func TestFindIgnoresADirectoryNamedLikeTheLockfile(t *testing.T) {
	root := resolved(t, t.TempDir())
	if err := os.MkdirAll(filepath.Join(root, FileName), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := findUp(root, root); !errors.Is(err, ErrNoLockfile) {
		t.Errorf("err = %v", err)
	}
}

func TestFindPublicEntryPoint(t *testing.T) {
	root := resolved(t, t.TempDir())
	touch(t, filepath.Join(root, FileName))
	got, err := Find(root)
	if err != nil || resolved(t, got) != filepath.Join(root, FileName) {
		t.Errorf("Find = %q, %v", got, err)
	}
}

func TestLocate(t *testing.T) {
	t.Run("existing lockfile wins, even above the git root", func(t *testing.T) {
		root := resolved(t, t.TempDir())
		touch(t, filepath.Join(root, FileName))
		repo := filepath.Join(root, "repo")
		if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		p, existed, err := locate(repo, root)
		if err != nil || !existed || resolved(t, p) != filepath.Join(root, FileName) {
			t.Errorf("got %q existed=%v err=%v", p, existed, err)
		}
	})
	t.Run("new lockfile goes at the git root", func(t *testing.T) {
		root := resolved(t, t.TempDir())
		sub := filepath.Join(root, "pkg", "deep")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		p, existed, err := locate(sub, root)
		if err != nil || existed || resolved(t, filepath.Dir(p)) != root || filepath.Base(p) != FileName {
			t.Errorf("got %q existed=%v err=%v", p, existed, err)
		}
		if _, err := os.Stat(p); err == nil {
			t.Error("Locate must not create the file")
		}
	})
	t.Run(".git may be a file (worktrees, submodules)", func(t *testing.T) {
		root := resolved(t, t.TempDir())
		touch(t, filepath.Join(root, ".git"))
		sub := filepath.Join(root, "x")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		p, _, err := locate(sub, root)
		if err != nil || resolved(t, filepath.Dir(p)) != root {
			t.Errorf("got %q, %v", p, err)
		}
	})
	t.Run("no git repository: the start directory", func(t *testing.T) {
		root := resolved(t, t.TempDir())
		sub := filepath.Join(root, "x")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		p, existed, err := locate(sub, root)
		if err != nil || existed || resolved(t, filepath.Dir(p)) != sub {
			t.Errorf("got %q existed=%v err=%v", p, existed, err)
		}
	})
	t.Run("public entry point", func(t *testing.T) {
		root := resolved(t, t.TempDir())
		touch(t, filepath.Join(root, FileName))
		p, existed, err := Locate(root)
		if err != nil || !existed || resolved(t, p) != filepath.Join(root, FileName) {
			t.Errorf("got %q existed=%v err=%v", p, existed, err)
		}
	})
}
