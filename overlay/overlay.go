// Package overlay draws over the screen through a click-through window: the
// model's drawings (ink, which the capture keeps so the model sees them) and
// the HUD (intent cursor, caption, status, thinking ring; left out of capture).
package overlay

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Color [4]float64 // RGBA, 0-1; zero is unset

// Style is a drawing's options. Text is a label's style.
type Style struct {
	Color, Fill Color
	Width       float64
	ID, Text    string
}

// Shape is one drawing in screen points. N is its numbers as the command
// gives them (X,Y pairs, or X,Y,R for circle and arc), Angles an arc's start
// and end in degrees.
type Shape struct {
	Kind   string
	N      []float64
	Angles []float64
	Text   string
	At     time.Time // when it was drawn: a pen stroke grows from then
	Style
}

var colors = map[string]Color{
	"red": {1, .23, .19, 1}, "orange": {1, .58, 0, 1}, "yellow": {1, .8, 0, 1}, "green": {.2, .78, .35, 1},
	"blue": {0, .48, 1, 1}, "purple": {.69, .32, .87, 1}, "pink": {1, .18, .33, 1}, "white": {1, 1, 1, 1},
	"black": {0, 0, 0, 1}, "gray": {.56, .56, .58, 1}, "grey": {.56, .56, .58, 1},
}

// ParseColor reads a color name or #RRGGBB[AA].
func ParseColor(s string) (Color, bool) {
	if c, ok := colors[strings.ToLower(s)]; ok {
		return c, true
	}
	if !strings.HasPrefix(s, "#") || len(s) != 7 && len(s) != 9 {
		return Color{}, false
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return Color{}, false
	}
	if len(s) == 7 {
		v = v<<8 | 0xff
	}
	return Color{float64(v>>24) / 255, float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255}, true
}

// defaults are each kind's style when the command sets none.
var defaults = map[string]Style{
	"marker":  {Color: Color{1, .8, 0, .35}, Width: 18},
	"label":   {Color: colors["black"]},
	"platter": {Fill: Color{1, 1, 1, .85}},
	"write":   {Color: colors["red"]},
	"pen":     {Color: colors["red"], Width: 3},
}

type Overlay struct {
	mu     sync.Mutex
	shapes []Shape
	n      int // shapes made, for ids
}

// Draw adds a shape, or replaces the one with its id. An eraser removes the
// ink (pen and marker strokes) its path passes over.
func (o *Overlay) Draw(s Shape) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if s.Kind == "eraser" {
		o.shapes = slices.DeleteFunc(o.shapes, func(x Shape) bool { return (x.Kind == "pen" || x.Kind == "marker") && near(x.N, s.N, 20) })
		o.show()
		return nil
	}
	d, ok := defaults[s.Kind]
	if !ok {
		d = Style{Color: colors["red"], Width: 3}
	}
	if s.Color == (Color{}) {
		s.Color = d.Color
	}
	if s.Fill == (Color{}) {
		s.Fill = d.Fill
	}
	if s.Width == 0 {
		s.Width = d.Width
	}
	s.At = time.Now()
	if s.ID == "" {
		o.n++
		s.ID = fmt.Sprintf("_%d", o.n)
	}
	if i := slices.IndexFunc(o.shapes, func(x Shape) bool { return x.ID == s.ID }); i >= 0 {
		o.shapes[i] = s
	} else {
		o.shapes = append(o.shapes, s)
	}
	o.show()
	return nil
}

// Clear removes the drawing with id, or all drawings when id is empty.
func (o *Overlay) Clear(id string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.shapes = slices.DeleteFunc(o.shapes, func(x Shape) bool { return id == "" || x.ID == id })
	o.show()
}

// Select moves or copies by dx,dy, or deletes, the drawings wholly inside the
// box x1,y1,x2,y2 (a circle or arc by its center). It returns how many it took.
func (o *Overlay) Select(box [4]float64, op string, dx, dy float64) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	pts := func(s Shape) int { // how many numbers are points
		if s.Kind == "circle" || s.Kind == "arc" {
			return 2
		}
		return len(s.N)
	}
	in := func(s Shape) bool {
		for i := 0; i+1 < pts(s); i += 2 {
			if s.N[i] < min(box[0], box[2]) || s.N[i] > max(box[0], box[2]) || s.N[i+1] < min(box[1], box[3]) || s.N[i+1] > max(box[1], box[3]) {
				return false
			}
		}
		return true
	}
	var out []Shape
	took := 0
	for _, s := range o.shapes {
		if !in(s) {
			out = append(out, s)
			continue
		}
		took++
		m := s
		m.N = slices.Clone(s.N)
		for i := 0; i+1 < pts(s); i += 2 {
			m.N[i], m.N[i+1] = m.N[i]+dx, m.N[i+1]+dy
		}
		switch op {
		case "move":
			out = append(out, m)
		case "copy":
			o.n++
			m.ID = fmt.Sprintf("_%d", o.n)
			out = append(out, s, m)
		}
	}
	o.shapes = out
	o.show()
	return took
}

// near reports whether any point of a passes within d of any point of b.
func near(a, b []float64, d float64) bool {
	for i := 0; i+1 < len(a); i += 2 {
		for j := 0; j+1 < len(b); j += 2 {
			if math.Hypot(a[i]-b[j], a[i+1]-b[j+1]) < d {
				return true
			}
		}
	}
	return false
}
