package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/version"
)

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Long: `Print the tweeze version, the commit it was built from and when.

Released builds report their release (for example "tweeze 0.3.0"); a build made
with "go install" or "make build" without a version says "dev".`,
		Example: `  tweeze version`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "tweeze %s\n", version.String())
			return err
		},
	}
}
