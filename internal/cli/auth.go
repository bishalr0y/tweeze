package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/github"
)

func newAuthCmd(a *app) *cobra.Command {
	auth := &cobra.Command{
		Use:   "auth",
		Short: "Inspect GitHub authentication",
		Long: `Inspect how tweeze authenticates to GitHub. tweeze uses the first token it
finds: the --token flag, GITHUB_TOKEN, GH_TOKEN, then your GitHub CLI login
("gh auth token"). Without one, requests are anonymous: public repositories only,
60 requests an hour.`,
		Example: `  tweeze auth status`,
	}
	auth.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show which token is used and the API rate limit",
		Long: `Show where tweeze finds its GitHub token (the --token flag, GITHUB_TOKEN,
GH_TOKEN, then "gh auth token"), who it authenticates as, and how many API
requests remain.`,
		Example: `  tweeze auth status
  tweeze auth status --token "$MY_TOKEN"`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return a.authStatus(cmd.Context()) },
	})
	return auth
}

func (a *app) authStatus(ctx context.Context) error {
	client, token, src := a.client()
	_, _ = fmt.Fprintf(a.out, "Token source: %s\n", src)

	if token == "" {
		_, _ = fmt.Fprintln(a.out, "User:         not logged in")
	} else {
		login, err := client.User(ctx)
		if errors.Is(err, github.ErrBadCredentials) {
			return fmt.Errorf("GitHub rejected the token from %s: check it, or run \"gh auth login\"", src)
		}
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(a.out, "User:         %s\n", login)
	}

	rl, err := client.RateLimit(ctx)
	if err != nil {
		return err
	}
	until := max(time.Until(rl.Reset).Round(time.Second), 0)
	_, _ = fmt.Fprintf(a.out, "Rate limit:   %d/%d requests remaining, resets at %s (in %s)\n",
		rl.Remaining, rl.Limit, rl.Reset.Local().Format("15:04:05 MST"), until)

	if token == "" {
		_, _ = fmt.Fprint(a.out, "\nUnauthenticated: GitHub allows only 60 requests/hour and hides private repositories.\n"+
			"Fix: run \"gh auth login\" or set GITHUB_TOKEN.\n")
	}
	return nil
}
