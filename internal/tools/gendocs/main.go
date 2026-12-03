// Command gendocs writes the shell completion scripts and the man pages that
// are shipped in the release archives. It runs as a goreleaser "before" hook:
//
//	go run ./internal/tools/gendocs completions manpages
//
// Both are generated from the command tree, so a command or flag added later
// is included with no change here, and neither output is committed.
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"

	"github.com/bishalr0y/tweeze/internal/cli"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: gendocs <completions-dir> <manpages-dir>")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "gendocs:", err)
		os.Exit(1)
	}
}

func run(completionsDir, manDir string) error {
	root := cli.NewRootCmd(cli.DefaultEnv(io.Discard, io.Discard))
	if err := writeCompletions(root, completionsDir); err != nil {
		return err
	}
	return writeManPages(root, manDir)
}

// completionFiles maps each file name to the generator of its content. The
// names are what the package managers expect: tweeze.bash for bash, _tweeze
// for zsh, tweeze.fish for fish.
func completionFiles(root *cobra.Command) map[string]func(io.Writer) error {
	return map[string]func(io.Writer) error{
		"tweeze.bash": func(w io.Writer) error { return root.GenBashCompletionV2(w, true) },
		"_tweeze":     root.GenZshCompletion,
		"tweeze.fish": func(w io.Writer) error { return root.GenFishCompletion(w, true) },
		"tweeze.ps1":  root.GenPowerShellCompletionWithDesc,
	}
}

func writeCompletions(root *cobra.Command, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, gen := range completionFiles(root) {
		if err := writeFile(filepath.Join(dir, name), gen); err != nil {
			return err
		}
	}
	return nil
}

func writeFile(path string, gen func(io.Writer) error) (err error) {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	return gen(f)
}

// writeManPages writes tweeze.1 and one page per subcommand (tweeze-get.1, ...).
func writeManPages(root *cobra.Command, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// The pages are stamped with the build date.
	header := &doc.GenManHeader{Title: "TWEEZE", Section: "1", Source: "tweeze"}
	return doc.GenManTreeFromOpts(root, doc.GenManTreeOptions{Header: header, Path: dir, CommandSeparator: "-"})
}
