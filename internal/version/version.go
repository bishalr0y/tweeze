// Package version holds build metadata injected with -ldflags -X.
package version

// These are overridden at build time by the Makefile and goreleaser.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// String returns a human readable one-line summary.
func String() string {
	return Version + " (commit " + Commit + ", built " + Date + ")"
}
