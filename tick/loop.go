// Package tick is the main loop. Producers (capture, speech, input, the
// user's typing) add raw data at any time; each tick takes all of it, lets
// decide choose what to send, encodes that, and sends it as one request, or
// none. While a reply streams the next tick is built in parallel and goes out
// the moment the reply ends; only one request is ever in flight. Each
// complete line of the reply runs at once.
package tick

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Alezander9/OpenDive/capture"
	"github.com/Alezander9/OpenDive/command"
	"github.com/Alezander9/OpenDive/input"
	"github.com/Alezander9/OpenDive/log"
	"github.com/Alezander9/OpenDive/model"
	"github.com/Alezander9/OpenDive/speech"
)

// Tick is all raw data since the last tick.
type Tick struct {
	Frames []capture.Frame
	Words  []speech.Words
	Events []Event
	Tasks  []Task // open tasks
	Acting bool   // a reply streams or its lines run
	Now    time.Time
}

// Event is something that happened: typed, heard, user (the user's own mouse
// or keys), act (we ran a line; Text is its verb), did, error, interrupted,
// recall. Text is the line the model reads, when it reads one.
type Event struct {
	At   time.Time
	Kind string
	Text string
}

// Task is a request of the user's, numbered by the app.
type Task struct {
	ID    int
	Text  string
	Notes []string
}

// Send is what decide chose for the model.
type Send struct {
	Frame *capture.Frame
	Text  []string
}

// built is the next request: what one or more ticks chose, encoded.
type built struct {
	jpg                              []byte
	text                             []string
	frames                           int // captured since the last request
	change, collect, decide, encoded time.Time
}

type Loop struct {
	Model  *model.Model
	Log    *log.Log
	Env    *command.Env
	State  func(acting bool) // shows whether a reply streams
	MaxUSD float64           // the run stops when its spend passes this
	Cap    int               // the context is rebuilt past this many tokens; 0 never

	mu       sync.Mutex
	raw      Tick
	wake     chan struct{}
	changed  chan struct{} // closed at the next frame
	cut      chan struct{} // closed at the user's next input
	tasks    []Task        // open
	ids      int           // tasks made
	memory   []string
	said     []string // every text line sent, for recall
	d        decider
	n, empty int
	next     *built
	inFlight bool
	skip     *bool // set to skip the rest of the reply in flight
	lines    chan line
	busy     int // lines queued or running
	spent    float64
	tokens   int    // the context's size at the last reply
	lastJPG  []byte // the last frame sent
}

type line struct {
	cmd  string
	rec  *log.Line
	skip *bool
	done func()
}

func New(m *model.Model, l *log.Log, env *command.Env, state func(bool), maxUSD float64) *Loop {
	lp := &Loop{Model: m, Log: l, Env: env, State: state, MaxUSD: maxUSD, wake: make(chan struct{}, 1), changed: make(chan struct{}), cut: make(chan struct{}), lines: make(chan line, 64)}
	env.Changed = lp.Changed
	env.Cut = lp.Cut
	env.Memory = lp.memoryVerb
	return lp
}

// add changes the raw data under the lock and wakes the loop.
func (l *Loop) add(f func(t *Tick)) {
	l.mu.Lock()
	f(&l.raw)
	l.mu.Unlock()
	l.poke()
}

// poke wakes the loop.
func (l *Loop) poke() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// Frame adds a captured frame.
func (l *Loop) Frame(f capture.Frame) {
	l.add(func(t *Tick) { t.Frames = append(t.Frames, f) })
	l.mu.Lock()
	close(l.changed)
	l.changed = make(chan struct{})
	l.mu.Unlock()
}

// Changed is closed at the next frame.
func (l *Loop) Changed() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.changed
}

// Cut is closed at the user's next input: it ends a sleep or wait at once.
func (l *Loop) Cut() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cut
}

// Words adds recognized speech.
func (l *Loop) Words(w speech.Words) { l.add(func(t *Tick) { t.Words = append(t.Words, w) }) }

func (l *Loop) event(kind, text string) {
	l.add(func(t *Tick) { t.Events = append(t.Events, Event{At: time.Now(), Kind: kind, Text: text}) })
}

// Instruct opens a task for what the user typed or said.
func (l *Loop) Instruct(how, text string) {
	l.mu.Lock()
	l.ids++
	id := l.ids
	l.tasks = append(l.tasks, Task{ID: id, Text: text})
	l.mu.Unlock()
	l.Log.Event("task", map[string]any{"id": id, "how": how, "text": text})
	l.event(how, fmt.Sprintf("#%d %s: %s", id, how, text))
}

// User reports the user's own mouse or key event. The user wins: the rest of
// a reply in flight is skipped, holds are released, ticks wait a moment.
func (l *Loop) User(kind string) {
	l.mu.Lock()
	acting := l.inFlight || l.busy > 0
	if acting && l.skip != nil {
		*l.skip = true
	}
	close(l.cut)
	l.cut = make(chan struct{})
	l.mu.Unlock()
	held := len(input.Held()) > 0
	if held {
		input.ReleaseAll()
	}
	l.event("user", kind)
	if acting || held {
		l.Log.Event("interrupted", map[string]any{"by": kind})
		l.event("interrupted", "user input ("+kind+"): the rest of your reply was skipped, all holds released")
	}
}

// Run runs ticks until ctx ends.
func (l *Loop) Run(ctx context.Context) {
	go l.runner()
	poll := time.NewTicker(33 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.wake:
		case <-poll.C:
			if !l.d.waiting && !l.d.looking {
				continue
			}
		}
		l.mu.Lock()
		t := l.raw
		l.raw = Tick{}
		t.Acting, t.Now = l.inFlight || l.busy > 0, time.Now()
		t.Tasks = slices.Clone(l.tasks)
		l.mu.Unlock()
		collect := t.Now
		s := l.d.decide(&t)
		decided := time.Now()
		if s == nil {
			l.mu.Lock()
			l.empty++
			l.mu.Unlock()
			continue
		}
		b := &built{text: s.Text, frames: len(t.Frames), collect: collect, decide: decided}
		if s.Frame != nil {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, s.Frame.Img, &jpeg.Options{Quality: 80}); err != nil {
				panic(err)
			}
			b.jpg, b.change = buf.Bytes(), s.Frame.At
		}
		b.encoded = time.Now()
		l.mu.Lock()
		if n := l.next; n != nil { // merge with what waits: newest frame, all text
			b.text, b.frames = append(n.text, b.text...), b.frames+n.frames
			if b.jpg == nil {
				b.jpg, b.change = n.jpg, n.change
			}
		}
		l.next = b
		if !l.inFlight {
			l.start(ctx)
		}
		l.mu.Unlock()
	}
}

// start sends the built request. The lock is held.
func (l *Loop) start(ctx context.Context) {
	b := l.next
	l.next, l.inFlight = nil, true
	text := b.text
	if l.Cap > 0 && l.tokens > l.Cap {
		l.Log.Event("rebuild", map[string]any{"tokens": l.tokens})
		l.Model.Rebuild(keepTicks)
		l.tokens = 0
		b.text = append(l.recap(), b.text...)
		if b.jpg == nil {
			b.jpg = l.lastJPG
		}
	}
	if b.jpg != nil {
		l.lastJPG = b.jpg
	}
	l.n++
	skip := false
	l.skip = &skip
	rec := &log.Tick{Kind: "tick", N: l.n, Empty: l.empty, Frames: b.frames, Change: l.Log.Ms(b.change), Collect: l.Log.Ms(b.collect),
		Decide: l.Log.Ms(b.decide), Encode: l.Log.Ms(b.encoded), Text: strings.Join(b.text, "\n")}
	l.empty = 0
	l.said = append(l.said, text...)
	var jpgs [][]byte
	if b.jpg != nil {
		jpgs = [][]byte{b.jpg}
		rec.Images = []string{l.Log.Frame(b.jpg)}
	}
	l.State(true)
	go func() {
		var wg sync.WaitGroup
		var mu sync.Mutex // rec.Lines grows here while the runner fills in earlier ones
		rec.Sent = l.Log.Ms(time.Now())
		r, err := l.Model.Send(ctx, jpgs, rec.Text, func(s string) {
			mu.Lock()
			lr := &log.Line{Text: s, Done: l.Log.Ms(time.Now())}
			rec.Lines = append(rec.Lines, lr)
			mu.Unlock()
			wg.Add(1)
			l.mu.Lock()
			l.busy++
			l.mu.Unlock()
			l.lines <- line{cmd: s, rec: lr, skip: &skip, done: wg.Done}
		})
		rec.End, rec.Created, rec.First = l.Log.Ms(time.Now()), l.Log.Ms(r.Created), l.Log.Ms(r.First)
		if err != nil {
			rec.Err = err.Error()
		}
		u := r.Usage
		rec.Input, rec.Cached, rec.Output, rec.USD = u.Input+u.CacheWrite, u.CacheRead, u.Output, model.USD(u)
		l.mu.Lock()
		l.tokens = rec.Input + rec.Cached + rec.Output
		if l.spent += rec.USD; l.spent > l.MaxUSD {
			l.Log.Write(rec)
			panic(fmt.Sprintf("spent $%.2f, past -maxusd", l.spent))
		}
		l.inFlight = false
		if l.next != nil {
			l.start(ctx)
		} else {
			l.State(false)
		}
		l.mu.Unlock()
		l.poke()    // frames held while acting
		go func() { // the record is complete when its lines have run
			wg.Wait()
			mu.Lock()
			l.Log.Write(rec)
			mu.Unlock()
		}()
	}()
}

// keepTicks is how many of the last ticks a rebuilt context keeps.
const keepTicks = 8

// recap opens a rebuilt context with what the dropped ticks held that still
// matters: memory, and open tasks with their notes. The lock is held.
func (l *Loop) recap() []string {
	r := []string{"context rebuilt: older ticks were dropped"}
	for _, m := range l.memory {
		r = append(r, "memory: "+m)
	}
	for _, t := range l.tasks {
		r = append(r, fmt.Sprintf("#%d open: %s", t.ID, t.Text))
		for _, n := range t.Notes {
			r = append(r, fmt.Sprintf("#%d note: %s", t.ID, n))
		}
	}
	return r
}

// runner runs reply lines one at a time, in order.
func (l *Loop) runner() {
	for ln := range l.lines {
		var err error
		if *ln.skip {
			err = fmt.Errorf("skipped")
		} else if c, perr := command.Parse(ln.cmd); perr != nil {
			err = perr
		} else {
			l.event("act", c.Verb)
			err = command.Run(c, l.Env)
		}
		ln.rec.Ran = l.Log.Ms(time.Now())
		switch {
		case err == nil:
			l.event("did", "did: "+ln.cmd)
		case *ln.skip:
			ln.rec.Err = "skipped"
		default:
			ln.rec.Err = err.Error()
			l.event("error", "error: "+ln.cmd+": "+err.Error())
		}
		if h := input.Held(); len(h) > 0 {
			l.event("did", "held: "+strings.Join(h, ", "))
		}
		l.mu.Lock()
		l.busy--
		l.mu.Unlock()
		l.poke() // frames held while acting
		ln.done()
	}
}

// memoryVerb runs the commands that change the loop's own state.
func (l *Loop) memoryVerb(c command.Cmd) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	idText := func() (int, string, error) {
		id, text, _ := strings.Cut(strings.TrimPrefix(c.Text, "#"), " ")
		n, err := strconv.Atoi(id)
		if err != nil || !slices.ContainsFunc(l.tasks, func(t Task) bool { return t.ID == n }) {
			return 0, "", fmt.Errorf("no open task %q", id)
		}
		return n, text, nil
	}
	switch c.Verb {
	case "stop":
		if l.skip != nil {
			*l.skip = true
		}
		go input.ReleaseAll()
	case "done":
		id, _, err := idText()
		if err != nil {
			return err
		}
		l.tasks = slices.DeleteFunc(l.tasks, func(t Task) bool { return t.ID == id })
	case "note":
		id, text, err := idText()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(l.tasks, func(t Task) bool { return t.ID == id })
		l.tasks[i].Notes = append(l.tasks[i].Notes, text)
		if n := len(l.tasks[i].Notes); n > 8 {
			l.tasks[i].Notes = l.tasks[i].Notes[n-8:]
		}
	case "memorize":
		l.memory = append(l.memory, c.Text)
	case "recall":
		var hits []string
		for _, s := range l.said {
			if strings.Contains(strings.ToLower(s), strings.ToLower(c.Text)) {
				hits = append(hits, s)
			}
		}
		go l.event("recall", "recall "+c.Text+":\n"+strings.Join(hits[max(0, len(hits)-10):], "\n"))
	}
	return nil
}
