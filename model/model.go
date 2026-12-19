// Package model is the one context the model sees, over Mainplane's
// provider package: the instructions, then each tick's input and the reply to
// it. On OpenAI the provider keeps a WebSocket and sends only what is new,
// chained to the last response.
package model

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/mainplane-ai/mainplane/pkg/provider"
	"github.com/mainplane-ai/mainplane/pkg/statefile"
)

type Model struct {
	p    provider.Provider
	conn provider.Conn
	req  provider.Request
}

// New starts a context with instructions. params are the vendor's request
// fields, such as the service tier and reasoning effort.
func New(p provider.Provider, model string, params map[string]json.RawMessage, instructions string) *Model {
	m := &Model{p: p, req: provider.Request{Model: model, Key: "opendive-" + statefile.NewID(), Params: params}}
	m.add(statefile.System, "text/plain", []byte(instructions))
	// A record that is not System ends the instructions; the provider skips Start.
	m.add(statefile.Start, "", nil)
	return m
}

func (m *Model) add(kind statefile.Kind, typ string, body []byte) {
	h := statefile.Header{N: len(m.req.Context) + 1, Kind: kind, ID: statefile.NewID(), Time: time.Now().UTC(), Len: len(body), Type: typ}
	m.req.Context = append(m.req.Context, statefile.Record{Header: h, Body: body})
}

// Rebuild keeps the instructions, which stay a cached prefix, and the last
// keep ticks with each image replaced by a short text, so the model still
// sees its own recent replies. The next Send sends the context whole.
func (m *Model) Rebuild(keep int) {
	c := m.req.Context
	from, steps := 2, 0
	for i := len(c) - 1; i >= 2; i-- {
		if c[i].Kind == statefile.Step {
			if steps++; steps > keep {
				from = i + 1
				break
			}
		}
	}
	kept := slices.Clone(c[from:])
	m.req.Context = c[:2:2]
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
	// An empty reply is no assistant turn: the provider would merge the next
	// tick's input into this one and lose the chain. A newline keeps the turn.
	if !slices.ContainsFunc(out, func(r statefile.Record) bool { return r.Kind == statefile.Text }) {
		m.add(statefile.Text, "text/plain", []byte("\n"))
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

// USD is a reply's cost at GPT-6.1 Terra fast-tier prices per million
// tokens: $2 input, $0.10 cached, $2.50 cache write, $10 output.
func USD(u statefile.Usage) float64 {
	return (float64(u.Input)*2 + float64(u.CacheRead)*0.10 + float64(u.CacheWrite)*2.50 + float64(u.Output)*10) / 1e6
}
