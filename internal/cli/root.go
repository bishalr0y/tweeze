// Package cli contains the cobra commands. It is a thin front-end over the engine packages.
package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

// GlobalOptions holds the values of the persistent flags shared by every command.
type GlobalOptions struct {
	Token   string
	Verbose bool
	NoColor bool
	Jobs    int
}

// NewRootCmd builds the root command. out and errOut are where results and
// diagnostics go (stdout and stderr respectively).
func NewRootCmd(out, errOut io.Writer) *cobra.Command {
	opts := &GlobalOptions{}

	root := &cobra.Command{
		Use:   "tweeze",
		Short: "Pull parts of GitHub repositories onto disk and keep them in sync",
		Long: `tweeze pulls parts of GitHub repositories (files, folders) onto disk and,
optionally, keeps them in sync with upstream.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Until the TUI exists, bare "tweeze" prints help.
			return cmd.Help()
		},
	}
	root.SetOut(out)
	root.SetErr(errOut)

	pf := root.PersistentFlags()
	pf.StringVar(&opts.Token, "token", "", "GitHub token (overrides GITHUB_TOKEN, GH_TOKEN and gh)")
	pf.BoolVarP(&opts.Verbose, "verbose", "v", false, "verbose output")
	pf.BoolVar(&opts.NoColor, "no-color", false, "disable colored output")
	pf.IntVarP(&opts.Jobs, "jobs", "j", 8, "number of parallel downloads")

	root.AddCommand(newVersionCmd())
	return root
}

// Execute runs the CLI and returns the process exit code. Errors are written
// to errOut; stdout carries only results.
func Execute(args []string, out, errOut io.Writer) int {
	root := NewRootCmd(out, errOut)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		_, _ = fmt.Fprintln(errOut, "error:", err)
		return 1
	}
	return 0
}
