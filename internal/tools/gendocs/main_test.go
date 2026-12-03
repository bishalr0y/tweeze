package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/cli"
)

// commandNames lists every visible command, recursively, as "tweeze get" etc.
func commandNames(c *cobra.Command, out *[]string) {
	for _, sub := range c.Commands() {
		if sub.Hidden || !sub.IsAvailableCommand() {
			continue
		}
		*out = append(*out, sub.CommandPath())
		commandNames(sub, out)
	}
}

func TestGeneratesCompletionsAndAManPageForEveryCommand(t *testing.T) {
	dir := t.TempDir()
	comp, man := filepath.Join(dir, "completions"), filepath.Join(dir, "manpages")
	if err := run(comp, man); err != nil {
		t.Fatal(err)
	}

	// Completion scripts for the four shells.
	for name, marker := range map[string]string{
		"tweeze.bash": "_tweeze",
		"_tweeze":     "#compdef tweeze",
		"tweeze.fish": "complete -c tweeze",
		"tweeze.ps1":  "Register-ArgumentCompleter",
	} {
		b, err := os.ReadFile(filepath.Join(comp, name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), marker) {
			t.Errorf("%s does not contain %q", name, marker)
		}
	}

	// A man page for tweeze and for each of its commands, found by walking the
	// command tree: nothing here lists the commands, so new ones are included.
	root := cli.NewRootCmd(cli.DefaultEnv(io.Discard, io.Discard))
	var names []string
	commandNames(root, &names)
	if len(names) < 9 {
		t.Fatalf("only %d commands found: %v", len(names), names)
	}
	if _, err := os.Stat(filepath.Join(man, "tweeze.1")); err != nil {
		t.Error("no tweeze.1")
	}
	for _, n := range names {
		file := strings.ReplaceAll(n, " ", "-") + ".1"
		b, err := os.ReadFile(filepath.Join(man, file))
		if err != nil {
			t.Errorf("no man page for %q: %v", n, err)
			continue
		}
		if !strings.Contains(string(b), ".TH") || !strings.Contains(string(b), "SYNOPSIS") {
			t.Errorf("%s is not a man page:\n%s", file, b)
		}
	}
	top, _ := os.ReadFile(filepath.Join(man, "tweeze.1"))
	if !strings.Contains(string(top), "SEE ALSO") || !strings.Contains(string(top), "tweeze-get(1)") {
		t.Errorf("tweeze.1 should point at the commands:\n%s", top)
	}
}

func TestGeneratingTwiceOverwrites(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		if err := run(filepath.Join(dir, "c"), filepath.Join(dir, "m")); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
}

func TestFailsWhenTheDirectoryCannotBeCreated(t *testing.T) {
	file := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(filepath.Join(file, "sub"), t.TempDir()); err == nil {
		t.Error("a completions directory under a file must fail")
	}
	if err := run(t.TempDir(), filepath.Join(file, "sub")); err == nil {
		t.Error("a manpages directory under a file must fail")
	}
}
