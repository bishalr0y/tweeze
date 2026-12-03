package humanize

import "testing"

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{
		0: "0 B", 1: "1 B", 600: "600 B", 1023: "1023 B",
		1024: "1 KB", 1536: "1.5 KB", 10 * 1024: "10 KB", 182 * 1024: "182 KB",
		1024 * 1024: "1 MB", 1_300_000: "1.2 MB", 5 << 30: "5 GB", 3 << 40: "3 TB",
	} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
}
