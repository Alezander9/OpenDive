package tick

import (
	"image"
	"strings"
	"time"

	"github.com/Alezander9/OpenDive/capture"
)

// decide is the one place that chooses what goes to the model: every tick
// brings all raw data since the last one, and decide returns what to send, or
// nil to send nothing. Nothing else filters frames or words.
//
// Today: a frame goes when the screen changed beyond noise and has settled
// after our own action, newest only; words and the user's requests go as
// text. A tick is sent only for something new for the model: a request,
// words, an error, or, while a task is open, a changed screen (idle
// discipline: a quiet screen or no task costs nothing). A changed screen
// waits until the reply in flight has ended and its lines have run: most
// such changes are its own, and its last line may close the task.
func (d *decider) decide(t *Tick) *Send {
	trigger := false
	for _, e := range t.Events {
		switch e.Kind {
		case "user":
			d.quietUntil = e.At.Add(userQuiet)
		case "act":
			d.act, d.actQuiet = e.At, actQuiet[e.Text]
		case "did":
			d.text = append(d.text, e.Text) // rides along; never a reason to send
		default: // typed, heard, error, interrupted, recall
			d.text = append(d.text, e.Text)
			trigger = true
		}
	}
	for _, w := range t.Words {
		if w.Final {
			d.text, d.partial = append(d.text, "heard: "+w.Text), ""
		} else {
			d.partial = "hearing: " + w.Text
		}
		trigger = true
	}
	for _, f := range t.Frames {
		if area(f.Dirty) >= noiseArea {
			d.frame = &f
		}
	}
	newFrame := d.frame != nil && d.frame != d.sent
	if !trigger && !(newFrame && len(t.Tasks) > 0 && !t.Acting) && !d.waiting {
		return nil
	}
	// Hold while the user is busy, and until the screen settles after our action.
	lastChange := d.act
	if d.frame != nil && d.frame.At.After(lastChange) {
		lastChange = d.frame.At
	}
	since := t.Now.Sub(d.act)
	if t.Now.Before(d.quietUntil) || since < d.actQuiet || since < settleCap && t.Now.Sub(lastChange) < settleGap {
		d.waiting = true
		return nil
	}
	d.waiting = false
	s := &Send{Text: d.text}
	if d.partial != "" {
		s.Text = append(s.Text, d.partial)
	}
	if newFrame {
		s.Frame, d.sent = d.frame, d.frame
	}
	d.text, d.partial = nil, ""
	return s
}

// decider is what decide keeps from tick to tick.
type decider struct {
	frame, sent *capture.Frame // the newest frame, and the last one sent
	text        []string       // lines not sent yet
	partial     string         // the newest partial words
	act         time.Time      // our last action, and the quiet period after it
	actQuiet    time.Duration
	quietUntil  time.Time // no tick before this, after user input
	waiting     bool      // something is held until the screen settles
}

const (
	userQuiet = 500 * time.Millisecond
	settleGap = 50 * time.Millisecond  // settled: no change for this long
	settleCap = 300 * time.Millisecond // or this long after our action
	noiseArea = 40                     // px² of change below which a frame is noise (a caret blink)
)

// actQuiet is the least wait after our own action, by command verb.
var actQuiet = map[string]time.Duration{"click": 100 * time.Millisecond, "drag": 100 * time.Millisecond, "text": 50 * time.Millisecond, "press": 50 * time.Millisecond}

func area(rs []image.Rectangle) int {
	a := 0
	for _, r := range rs {
		a += r.Dx() * r.Dy()
	}
	return a
}

// verb is a command line's first word.
func verb(line string) string { v, _, _ := strings.Cut(line, " "); return v }
