package tui

import (
	"os"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
)

func TestMain(m *testing.M) {
	// Real timers would make every test wait on the debounce and the spinner.
	previewDebounce = time.Millisecond
	previewSpinner = spinner.Spinner{Frames: []string{"⠋"}, FPS: time.Millisecond}
	os.Exit(m.Run())
}
