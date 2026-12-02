package lock

// SetMaxDiffBytes lowers the diff size limit for a test and returns a restore func.
func SetMaxDiffBytes(n int64) func() {
	old := maxDiffBytes
	maxDiffBytes = n
	return func() { maxDiffBytes = old }
}
