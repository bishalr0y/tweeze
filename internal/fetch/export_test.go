package fetch

// SetGOOS overrides the OS used for the symlink rule and returns a restore func.
func SetGOOS(s string) func() {
	old := goos
	goos = s
	return func() { goos = old }
}

// RelativeTo exposes relativeTo for table tests.
var RelativeTo = relativeTo
