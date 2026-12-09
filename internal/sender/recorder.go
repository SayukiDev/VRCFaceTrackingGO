package sender

import (
	"bufio"
	"encoding/json"
	"os"
	"sync/atomic"
	"time"

	"github.com/SayukiDev/VRCFaceTrackingGO/internal/params"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/tracking"
)

const (
	// recordingVersion is the format version in the file header.
	recordingVersion = 2
	// maxRecording ends a forgotten recording before it fills the disk.
	maxRecording = 10 * time.Minute
	// recordingQueue is how many frames may wait for the disk; frames
	// beyond it are dropped rather than holding up Send.
	recordingQueue = 512
)

// RecordingStatus is the state of the running recording, or of the last
// one once it ended.
type RecordingStatus struct {
	Active bool   `json:"active"`
	Path   string `json:"path"`
	// Frames counts the Sends that were written (unchanged ones leave no
	// line), Dropped the ones the disk was too slow for.
	Frames  int64   `json:"frames"`
	Dropped int64   `json:"dropped"`
	Bytes   int64   `json:"bytes"`
	Seconds float64 `json:"seconds"`
	Error   string  `json:"error"`
}

// A recording is a JSON Lines file: a "header" line, a "parameters" line
// whenever the set of outputs changes, and the two streams side by side:
// "input" lines with the tracking data and "sent" lines with the messages
// that went out. T is in seconds since the header's start; an input and a
// sent line of the same Send share it.
type (
	recordHeader struct {
		Type    string         `json:"type"`
		Version int            `json:"version"`
		Started time.Time      `json:"started"`
		Meta    map[string]any `json:"meta,omitempty"`
		// Shapes names the entries of an input line's shapes array.
		Shapes []string `json:"shapes"`
	}
	recordParameters struct {
		Type       string           `json:"type"`
		T          float64          `json:"t"`
		Parameters []DebugParameter `json:"parameters"`
	}
	// recordInput is the tracking data the outputs were evaluated
	// against. It is only written when it changed.
	recordInput struct {
		Type   string            `json:"type"`
		T      float64           `json:"t"`
		Eye    tracking.EyeData  `json:"eye"`
		Head   tracking.HeadData `json:"head"`
		Shapes []float32         `json:"shapes"`
	}
	// recordSent lists the messages of one Send as [address, value].
	recordSent struct {
		Type     string   `json:"type"`
		T        float64  `json:"t"`
		Messages [][2]any `json:"messages"`
	}
)

// recorderItem is what Send queues: a parameter list or a frame.
type recorderItem struct {
	t          time.Duration
	parameters []DebugParameter
	data       tracking.TrackingData
	messages   []params.Message
}

// recorder writes a recording on its own goroutine so the disk never
// blocks Send. Its queueing methods are called with Sender.mu held.
type recorder struct {
	path  string
	start time.Time
	queue chan recorderItem
	done  chan struct{}

	frames, dropped, bytes atomic.Int64
	// end is the duration at close, in nanoseconds; 0 while running.
	end atomic.Int64
	err atomic.Pointer[error]
}

func newRecorder(path string, meta map[string]any) (*recorder, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	r := &recorder{
		path:  path,
		start: time.Now(),
		queue: make(chan recorderItem, recordingQueue),
		done:  make(chan struct{}),
	}
	shapes := make([]string, tracking.ExpressionCount)
	for i := range shapes {
		shapes[i] = tracking.UnifiedExpression(i).String()
	}
	header := recordHeader{Type: "header", Version: recordingVersion, Started: r.start, Meta: meta, Shapes: shapes}
	go r.run(f, header)
	return r, nil
}

func (r *recorder) run(f *os.File, header recordHeader) {
	defer close(r.done)
	w := bufio.NewWriterSize(f, 1<<16)
	enc := json.NewEncoder(&countingWriter{w: w, n: &r.bytes})
	fail := func(err error) {
		if err != nil && r.err.Load() == nil {
			r.err.Store(&err)
		}
	}
	fail(enc.Encode(header))

	var last tracking.TrackingData
	first := true
	for item := range r.queue {
		if r.err.Load() != nil {
			continue // keep draining so Send never sees a full queue
		}
		t := item.t.Seconds()
		if item.parameters != nil {
			fail(enc.Encode(recordParameters{Type: "parameters", T: t, Parameters: item.parameters}))
			continue
		}
		wrote := false
		if first || item.data != last {
			first, last, wrote = false, item.data, true
			in := recordInput{Type: "input", T: t, Eye: item.data.Eye, Head: item.data.Head, Shapes: make([]float32, len(item.data.Shapes))}
			for i, s := range item.data.Shapes {
				in.Shapes[i] = s.Weight
			}
			fail(enc.Encode(in))
		}
		if len(item.messages) > 0 {
			wrote = true
			sent := recordSent{Type: "sent", T: t, Messages: make([][2]any, len(item.messages))}
			for i, m := range item.messages {
				sent.Messages[i] = [2]any{m.Address, m.Value}
			}
			fail(enc.Encode(sent))
		}
		if wrote {
			r.frames.Add(1)
		}
	}
	fail(w.Flush())
	fail(f.Close())
}

// parameters queues the current output list.
func (r *recorder) parameters(rows []DebugParameter) {
	r.push(recorderItem{t: time.Since(r.start), parameters: rows})
}

// frame queues one Send. messages must not be modified afterwards.
func (r *recorder) frame(d *tracking.TrackingData, messages []params.Message) {
	r.push(recorderItem{t: time.Since(r.start), data: *d, messages: messages})
}

func (r *recorder) push(item recorderItem) {
	select {
	case r.queue <- item:
	default:
		r.dropped.Add(1)
	}
}

// close ends the recording; nothing may be queued afterwards.
func (r *recorder) close() {
	r.end.Store(int64(max(time.Since(r.start), 1)))
	close(r.queue)
}

// wait blocks until a closed recorder has written everything.
func (r *recorder) wait() RecordingStatus {
	<-r.done
	return r.status(false)
}

func (r *recorder) status(active bool) RecordingStatus {
	elapsed := time.Duration(r.end.Load())
	if elapsed == 0 {
		elapsed = time.Since(r.start)
	}
	s := RecordingStatus{
		Active:  active,
		Path:    r.path,
		Frames:  r.frames.Load(),
		Dropped: r.dropped.Load(),
		Bytes:   r.bytes.Load(),
		Seconds: elapsed.Seconds(),
	}
	if err := r.err.Load(); err != nil {
		s.Error = (*err).Error()
	}
	return s
}

type countingWriter struct {
	w *bufio.Writer
	n *atomic.Int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n.Add(int64(n))
	return n, err
}
