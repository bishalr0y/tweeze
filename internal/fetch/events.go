package fetch

import "time"

// Event is one item of the stream returned by Run. The concrete types are
// Planned, FileStarted, Progress, FileDone, Warning, Done and Failed.
type Event interface{ event() }

// Planned is always the first event (unless the run fails before starting).
type Planned struct {
	Files int   // files that will be written (skipped entries excluded)
	Bytes int64 // their total size
}

// FileStarted is sent when a worker starts on a file.
type FileStarted struct {
	Path string // relative to the destination
	Size int64
}

// Progress reports bytes written so far for one file. It is lossy: events may
// be dropped when the consumer is slow, but Bytes is cumulative and never
// decreases, and FileDone always carries the final count.
type Progress struct {
	Path  string
	Bytes int64
}

// FileDone is sent after a file is fully written and in place.
type FileDone struct {
	Path  string
	Bytes int64
}

// Warning reports something non-fatal, such as a skipped submodule.
type Warning struct {
	Path string
	Msg  string
}

// Done is the last event of a successful run.
type Done struct {
	Files   int
	Bytes   int64
	Elapsed time.Duration
}

// Failed is the last event of an unsuccessful run, including cancellation (Err
// is then the context's error).
type Failed struct{ Err error }

func (Planned) event()     {}
func (FileStarted) event() {}
func (Progress) event()    {}
func (FileDone) event()    {}
func (Warning) event()     {}
func (Done) event()        {}
func (Failed) event()      {}
