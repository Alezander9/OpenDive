// Package log is the run's append-only log: one JSONL file per run in
// <dir>/runs, frames as JPEG files by hash in <dir>/frames. It is never
// rewritten; the model's context and the bench are views of it.
package log

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Log struct {
	Start time.Time
	Path  string
	dir   string
	mu    sync.Mutex
	f     *os.File
}

// Open starts a run's log with a header record.
func Open(dir string, header map[string]any) (*Log, error) {
	start := time.Now()
	for _, d := range []string{"runs", "frames"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(dir, "runs", start.Format("20060102-150405")+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	l := &Log{Start: start, Path: path, dir: dir, f: f}
	header["kind"], header["start"] = "run", start
	l.Write(header)
	return l, nil
}

// Ms is t in milliseconds since the run started, on the monotonic clock.
// The zero time is 0: a stage that did not happen.
func (l *Log) Ms(t time.Time) float64 {
	if t.IsZero() {
		return 0
	}
	return float64(t.Sub(l.Start).Microseconds()) / 1000
}

// Write appends one record. A log that cannot be written stops the run.
func (l *Log) Write(rec any) {
	b, err := json.Marshal(rec)
	if err != nil {
		panic(err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.f.Write(append(b, '\n')); err != nil {
		panic(err)
	}
}

// Event appends a record of a kind with fields, at now.
func (l *Log) Event(kind string, fields map[string]any) {
	fields["kind"], fields["ms"] = kind, l.Ms(time.Now())
	l.Write(fields)
}

// Frame stores a JPEG once and returns its file name.
func (l *Log) Frame(jpg []byte) string {
	sum := sha256.Sum256(jpg)
	name := hex.EncodeToString(sum[:8]) + ".jpg"
	p := filepath.Join(l.dir, "frames", name)
	if _, err := os.Stat(p); err != nil {
		if err := os.WriteFile(p, jpg, 0o644); err != nil {
			panic(err)
		}
	}
	return name
}

// Tick is one recorded period, empty or not. Every time is ms since the run
// start: the period's start and end, and when it was processed. Images are
// the frames the model gets, Text its lines.
type Tick struct {
	Kind   string   `json:"kind"` // "tick"
	N      int      `json:"n"`
	Start  float64  `json:"start"`
	End    float64  `json:"end"`
	Done   float64  `json:"done"`
	Frames int      `json:"frames"` // captured in the period
	Images []string `json:"images,omitempty"`
	Text   string   `json:"text,omitempty"`
}

// Request is one request: the ticks it carried (by N), when it was sent, when
// the provider created the response, the first reply text, the end, and its
// lines.
type Request struct {
	Kind    string  `json:"kind"` // "request"
	N       int     `json:"n"`
	Ticks   []int   `json:"ticks"`
	Rebuilt bool    `json:"rebuilt,omitempty"`
	Sent    float64 `json:"sent"`
	Created float64 `json:"created"`
	First   float64 `json:"first"`
	End     float64 `json:"end"`
	Lines   []*Line `json:"lines,omitempty"`
	Input   int     `json:"input"` // tokens: uncached input, cached, output
	Cached  int     `json:"cached"`
	Output  int     `json:"output"`
	USD     float64 `json:"usd"`
	Err     string  `json:"err,omitempty"`
}

// Line is one command line of a reply: when it was complete, when it had run.
type Line struct {
	Text string  `json:"text"`
	Done float64 `json:"done"`
	Ran  float64 `json:"ran"`
	Err  string  `json:"err,omitempty"`
}
