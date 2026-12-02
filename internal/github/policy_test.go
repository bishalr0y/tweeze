package github

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoDefaultHTTPClient enforces the repo rule that nothing uses the
// stdlib's default client (no timeouts, can hang forever). All requests must go
// through Client.Get.
func TestNoDefaultHTTPClient(t *testing.T) {
	forbidden := []string{
		"http" + ".DefaultClient",
		"http" + ".Get(",
		"http" + ".Post(",
		"http" + ".Head(",
		"http" + ".PostForm(",
	}
	root := filepath.Join("..", "..") // module root
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == ".git" || name == "dist" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, f := range forbidden {
			if strings.Contains(string(b), f) {
				t.Errorf("%s uses %s; use github.Client instead", path, f)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
