// Command tweeze pulls parts of GitHub repositories onto disk and keeps them in sync.
package main

import (
	"os"

	"github.com/bishalr0y/tweeze/internal/cli"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:], os.Stdout, os.Stderr))
}
