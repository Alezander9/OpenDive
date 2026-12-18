package log

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// stages are the spans of a tick, each from one recorded time to the next.
var stages = []struct {
	name, bar string
	span      func(t Tick) (float64, float64)
}{
	{"wait", ".", func(t Tick) (float64, float64) { return t.Change, t.Collect }},
	{"decide", "d", func(t Tick) (float64, float64) { return t.Collect, t.Decide }},
	{"encode", "e", func(t Tick) (float64, float64) { return t.Decide, t.Encode }},
	{"send", "s", func(t Tick) (float64, float64) { return t.Encode, t.Sent }},
	{"created", "c", func(t Tick) (float64, float64) { return t.Sent, t.Created }},
	{"first", "f", func(t Tick) (float64, float64) { return max(t.Sent, t.Created), t.First }},
	{"line", "l", func(t Tick) (float64, float64) { return t.First, first(t).Done }},
	{"run", "r", func(t Tick) (float64, float64) { return first(t).Done, first(t).Ran }},
	{"rest", "-", func(t Tick) (float64, float64) { return max(first(t).Ran, t.First, t.Created, t.Sent), t.End }},
}

func first(t Tick) Line {
	if len(t.Lines) == 0 {
		return Line{}
	}
	return *t.Lines[0]
}

// span is a stage's length in ms, or -1 when either end did not happen.
func span(a, b float64) float64 {
	if a == 0 || b == 0 || b < a {
		return -1
	}
	return b - a
}

// Ticks prints one row per tick of a run (the newest when path is empty), a
// text waterfall of its stages, then a summary. follow keeps reading as the
// run appends.
func Ticks(w io.Writer, dir, path string, follow bool) error {
	if path == "" {
		runs, _ := filepath.Glob(filepath.Join(dir, "runs", "*.jsonl"))
		if len(runs) == 0 {
			return fmt.Errorf("no runs in %s", dir)
		}
		path = slices.Max(runs)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fmt.Fprintf(w, "%s\none bar character = 25 ms: %s\n", path, legend())
	var ticks []Tick
	r := bufio.NewReader(f)
	var line []byte // a line can arrive in parts while the run writes it
	for {
		b, err := r.ReadBytes('\n')
		line = append(line, b...)
		if err == io.EOF && follow {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		var t Tick
		err = json.Unmarshal(line, &t)
		line = nil
		if err != nil || t.Kind != "tick" {
			continue
		}
		ticks = append(ticks, t)
		fmt.Fprintln(w, row(t))
	}
	summary(w, ticks)
	return nil
}

func legend() string {
	var s []string
	for _, st := range stages {
		s = append(s, st.bar+" "+st.name)
	}
	return strings.Join(s, ", ")
}

func row(t Tick) string {
	var ms, bar strings.Builder
	for _, st := range stages {
		d := span(st.span(t))
		if d < 0 {
			continue
		}
		fmt.Fprintf(&ms, " %s %.0f", st.name, d)
		bar.WriteString(strings.Repeat(st.bar, int(math.Round(d/25))))
	}
	lines := make([]string, len(t.Lines))
	for i, l := range t.Lines {
		lines[i] = l.Text
	}
	s := fmt.Sprintf("#%-4d +%-3d %s |%s| %s", t.N, t.Empty, bar.String(), ms.String(), strings.Join(lines, "; "))
	if t.Err != "" {
		s += " ERROR " + t.Err
	}
	return s
}

func summary(w io.Writer, ticks []Tick) {
	if len(ticks) == 0 {
		fmt.Fprintln(w, "no ticks")
		return
	}
	empty, usd := 0, 0.0
	for _, t := range ticks {
		empty += t.Empty
		usd += t.USD
	}
	secs := (ticks[len(ticks)-1].End - ticks[0].Collect) / 1000
	fmt.Fprintf(w, "\n%d ticks with a request, %.2f/s over %.0f s; %d empty ticks (%.0f%%); $%.4f\n",
		len(ticks), float64(len(ticks))/max(secs, 1), secs, empty, 100*float64(empty)/float64(empty+len(ticks)), usd)
	fmt.Fprintf(w, "%-8s %6s %6s %6s\n", "stage", "n", "p50", "p90")
	for _, st := range stages {
		var d []float64
		for _, t := range ticks {
			if x := span(st.span(t)); x >= 0 {
				d = append(d, x)
			}
		}
		if len(d) == 0 {
			continue
		}
		slices.Sort(d)
		fmt.Fprintf(w, "%-8s %6d %6.0f %6.0f\n", st.name, len(d), d[len(d)/2], d[len(d)*9/10])
	}
}
