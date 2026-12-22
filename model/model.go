// Package model is the one context the model sees, over Mainplane's
// provider package: the instructions, then each tick's input and the reply to
// it. On OpenAI the provider keeps a WebSocket and sends only what is new,
// chained to the last response.
package model

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mainplane-ai/mainplane/pkg/catalog"
	"github.com/mainplane-ai/mainplane/pkg/provider"
	"github.com/mainplane-ai/mainplane/pkg/statefile"
)

type Model struct {
	Cost catalog.Cost // USD per million tokens
	p    provider.Provider
	conn provider.Conn
	req  provider.Request
	head int // the records every context starts with: the instructions and the invented turns
}

// New starts a context with instructions. params are the vendor's request
// fields, such as the service tier and reasoning effort.
func New(p provider.Provider, model string, params map[string]json.RawMessage, cost catalog.Cost, instructions string) *Model {
	m := &Model{Cost: cost, p: p, req: provider.Request{Model: model, Key: "opendive-" + statefile.NewID(), Params: params}}
	m.add(statefile.System, "text/plain", []byte(instructions))
	// A record that is not System ends the instructions; the provider skips Start.
	m.add(statefile.Start, "", nil)
	// An invented exchange, then an empty turn, show the model that doing
	// nothing is an answer: without them gpt-6.1-terra acts on a first tick that
	// asks for nothing. The empty turn alone made it write garbage after later
	// empty replies. The model can repeat the invented words: keep them harmless.
	// Only a Socket provider keeps an empty turn (see Send).
	if p.Socket {
		for _, t := range [][2]string{{"tick +0.05s\ntyped: say hi", "say Hi."}, {"tick +0.30s\ndid: say Hi.", "\n"}} {
			m.add(statefile.System, "text/plain", []byte(t[0]))
			m.add(statefile.Text, "text/plain", []byte(t[1]))
			m.add(statefile.Step, "", nil)
		}
	}
	m.head = len(m.req.Context)
	return m
}

func (m *Model) add(kind statefile.Kind, typ string, body []byte) {
	h := statefile.Header{N: len(m.req.Context) + 1, Kind: kind, ID: statefile.NewID(), Time: time.Now().UTC(), Len: len(body), Type: typ}
	m.req.Context = append(m.req.Context, statefile.Record{Header: h, Body: body})
}

// Rebuild keeps the head, which stays a cached prefix, and the last
// keep ticks with each image replaced by a short text, so the model still
// sees its own recent replies. The next Send sends the context whole.
func (m *Model) Rebuild(keep int) {
	c := m.req.Context
	from, steps := m.head, 0
	for i := len(c) - 1; i >= m.head; i-- {
		if c[i].Kind == statefile.Step {
			if steps++; steps > keep {
				from = i + 1
				break
			}
		}
	}
	kept := slices.Clone(c[from:])
	m.req.Context = c[:m.head:m.head]
	for _, r := range kept {
		if r.Type == "image/jpeg" {
			m.add(statefile.System, "text/plain", []byte("(an older frame, dropped)"))
			continue
		}
		r.N = len(m.req.Context) + 1
		m.req.Context = append(m.req.Context, r)
	}
}

// Reply is how a reply went: when the provider created the response, when its
// first text came, and its usage.
type Reply struct {
	Created, First time.Time
	Usage          statefile.Usage
}

// Part is a piece of a request's input: text, or a JPEG.
type Part struct {
	Text string
	JPEG []byte
}

// Send adds the parts in order, then streams the reply and calls line with
// each complete line as it arrives.
func (m *Model) Send(ctx context.Context, parts []Part, line func(string)) (Reply, error) {
	for _, p := range parts {
		if p.JPEG != nil {
			m.add(statefile.System, "image/jpeg", p.JPEG)
		} else {
			m.add(statefile.System, "text/plain", []byte(p.Text))
		}
	}
	var r Reply
	var buf strings.Builder
	m.req.Created = func() { r.Created = time.Now() }
	m.req.Delta = func(s string) {
		if r.First.IsZero() {
			r.First = time.Now()
		}
		buf.WriteString(s)
		for {
			l, rest, ok := strings.Cut(buf.String(), "\n")
			if !ok {
				break
			}
			buf.Reset()
			buf.WriteString(rest)
			if l = strings.TrimSpace(l); l != "" {
				line(l)
			}
		}
	}
	var out []statefile.Record
	h, err := m.p.Step(ctx, &m.conn, m.req, func(rec statefile.Record) { out = append(out, rec) })
	if l := strings.TrimSpace(buf.String()); l != "" {
		line(l)
	}
	// claude-code streams no text: its lines come with the whole reply.
	streamed := !r.First.IsZero()
	for _, rec := range out {
		if !streamed && rec.Kind == statefile.Text {
			r.First = time.Now()
			for _, l := range strings.Split(string(rec.Body), "\n") {
				if l = strings.TrimSpace(l); l != "" {
					line(l)
				}
			}
		}
	}
	// An empty reply is no assistant turn: on OpenAI's socket the provider
	// would merge the next tick's input into this one and lose the chain. A
	// newline keeps the turn. Other vendors take the whole context each time,
	// and Anthropic refuses a blank text. Claude Code drops a turn of thinking
	// alone from its transcript, so the next request could not resume there and
	// would fail: such a turn is dropped here too.
	if !slices.ContainsFunc(out, func(r statefile.Record) bool { return r.Kind == statefile.Text }) {
		if m.p.Socket {
			m.add(statefile.Text, "text/plain", []byte("\n"))
		} else if m.p.Envelope.Name() == "claude-code" {
			out = nil
		}
	}
	for _, rec := range out {
		rec.N = len(m.req.Context) + 1
		m.req.Context = append(m.req.Context, rec)
	}
	m.add(statefile.Step, "", nil)
	if err != nil {
		return r, err
	}
	r.Usage = *h.Usage
	return r, nil
}

// USD is a reply's cost at the preset's prices.
func (m *Model) USD(u statefile.Usage) float64 {
	c := m.Cost
	return (float64(u.Input)*c.Input + float64(u.CacheRead)*c.CacheRead + float64(u.CacheWrite)*c.CacheWrite + float64(u.Output)*c.Output) / 1e6
}

// own are the models OpenDive offers that the catalog does not have.
var own = map[string]catalog.Preset{
	"google/gemini-4-hydrogen": {
		Name: "Gemini 4 Hydrogen", Provider: "google", Model: "gemini-4-hydrogen",
		Params:   map[string]json.RawMessage{},
		Cost:     catalog.Cost{Input: 1.5, Output: 7.5, CacheRead: 0.075},
		Settings: []catalog.Setting{{Name: "effort", Values: []catalog.Value{{Name: "low", Params: map[string]json.RawMessage{"generationConfig": json.RawMessage(`{"thinkingConfig":{"thinkingLevel":"low"}}`)}}}}},
	},
}

// Open finds id, a preset of the Mainplane catalog such as
// "anthropic/claude-haiku-5-5" or one of own, and builds its provider: a
// subscription with its login in logins/<provider>, any other with
// key(provider).
func Open(ctx context.Context, id string, key func(provider string) string, logins string) (provider.Provider, catalog.Preset, error) {
	var p provider.Provider
	cat, err := catalog.Fetch(ctx)
	if err != nil {
		return p, catalog.Preset{}, err
	}
	pr, ok := own[id]
	if !ok {
		pr, ok = cat.Presets[id]
	}
	if !ok {
		return p, pr, fmt.Errorf("model %s is not in the catalog %s; models: %s", id, catalog.URL, strings.Join(cat.Groups[catalog.SelfHosted], " "))
	}
	c := cat.Providers[pr.Provider]
	cfg := provider.Config{URL: c.URL, Region: os.Getenv("AWS_REGION"), Dir: filepath.Join(logins, pr.Provider)}
	if _, login := provider.Logins[c.Shape]; login {
		if _, err := os.Stat(cfg.Dir); err != nil {
			return p, pr, fmt.Errorf("no %s login: run opendive login %s", pr.Provider, pr.Provider)
		}
	} else if cfg.Key = key(pr.Provider); cfg.Key == "" {
		return p, pr, fmt.Errorf("no %s key: run opendive setkey %s < FILE, or pass -key FILE", pr.Provider, pr.Provider)
	}
	p = provider.Shapes[c.Shape](cfg)
	p.Session = cmp.Or(c.Session, p.Session)
	return p, pr, nil
}

// Login signs in to the subscription of provider id into logins/<id>, the
// way the Mainplane harness does: show tells the user what to open, and paste
// gets what they paste back.
func Login(ctx context.Context, id, logins string, show func(provider.Prompt), paste <-chan string) error {
	cat, err := catalog.Fetch(ctx)
	if err != nil {
		return err
	}
	login, ok := provider.Logins[cat.Providers[id].Shape]
	if !ok {
		return fmt.Errorf("%s has no login; logins: %s", id, strings.Join(slices.Sorted(maps.Keys(provider.Logins)), " "))
	}
	dir := filepath.Join(logins, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return login(ctx, dir, show, paste)
}
