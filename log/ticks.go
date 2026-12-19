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

// stages are the spans of a request, each from one recorded time to the
// next, starting at the newest tick it carries.
var stages = []struct {
	name, bar string
	span      func(t Tick, r Request) (float64, float64)
}{
	{"record", "R", func(t Tick, r Request) (float64, float64) { return t.Start, t.End }},
	{"process", "p", func(t Tick, r Request) (float64, float64) { return t.End, t.Done }},
	{"queue", ".", func(t Tick, r Request) (float64, float64) { return t.Done, r.Sent }},
	{"created", "c", func(t Tick, r Request) (float64, float64) { return r.Sent, r.Created }},
	{"first", "f", func(t Tick, r Request) (float64, float64) { return max(r.Sent, r.Created), r.First }},
	{"line", "l", func(t Tick, r Request) (float64, float64) { return r.First, first(r).Done }},
	{"run", "r", func(t Tick, r Request) (float64, float64) { return first(r).Done, first(r).Ran }},
	{"rest", "-", func(t Tick, r Request) (float64, float64) {
		return max(first(r).Ran, r.First, r.Created, r.Sent), r.End
	}},
}

func first(r Request) Line {
	if len(r.Lines) == 0 {
		return Line{}
	}
	return *r.Lines[0]
}

// span is a stage's length in ms, or -1 when either end did not happen.
func span(a, b float64) float64 {
	if a == 0 || b == 0 || b < a {
		return -1
	}
	return b - a
}

// Ticks prints one row per request of a run (the newest when path is
// empty): the ticks it carried, a text waterfall of its stages from its
// newest tick, then a summary. follow keeps reading as the run appends.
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
	ticks := map[int]Tick{}
	var reqs []Request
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
		var k struct{ Kind string }
		json.Unmarshal(line, &k)
		switch k.Kind {
		case "tick":
			var t Tick
			json.Unmarshal(line, &t)
			ticks[t.N] = t
		case "request":
			var q Request
			json.Unmarshal(line, &q)
			reqs = append(reqs, q)
			fmt.Fprintln(w, row(ticks, q))
		}
		line = nil
	}
	summary(w, ticks, reqs)
	return nil
}

func legend() string {
	var s []string
	for _, st := range stages {
		s = append(s, st.bar+" "+st.name)
	}
	return strings.Join(s, ", ")
}

func newest(ticks map[int]Tick, r Request) Tick {
	if len(r.Ticks) == 0 {
		return Tick{}
	}
	return ticks[slices.Max(r.Ticks)]
}

func row(ticks map[int]Tick, r Request) string {
	t := newest(ticks, r)
	var ms, bar strings.Builder
	for _, st := range stages {
		d := span(st.span(t, r))
		if d < 0 {
			continue
		}
		fmt.Fprintf(&ms, " %s %.0f", st.name, d)
		bar.WriteString(strings.Repeat(st.bar, int(math.Round(d/25))))
	}
	lines := make([]string, len(r.Lines))
	for i, l := range r.Lines {
		lines[i] = l.Text
	}
	s := fmt.Sprintf("#%-4d %2d ticks %s |%s| %s", r.N, len(r.Ticks), bar.String(), ms.String(), strings.Join(lines, "; "))
	if r.Err != "" {
		s += " ERROR " + r.Err
	}
	return s
}

func pct(d []float64) string {
	if len(d) == 0 {
		return "-"
	}
	slices.Sort(d)
	return fmt.Sprintf("%6.0f %6.0f", d[len(d)/2], d[len(d)*9/10])
}

func summary(w io.Writer, ticks map[int]Tick, reqs []Request) {
	if len(reqs) == 0 {
		fmt.Fprintln(w, "no requests")
		return
	}
	usd, sent := 0.0, 0
	var batch, wait []float64
	for _, r := range reqs {
		usd += r.USD
		sent += len(r.Ticks)
		batch = append(batch, float64(len(r.Ticks)))
		for _, n := range r.Ticks {
			wait = append(wait, span(ticks[n].Done, r.Sent))
		}
	}
	secs := (reqs[len(reqs)-1].End - reqs[0].Sent) / 1000
	fmt.Fprintf(w, "\n%d requests, %.2f/s over %.0f s; %d ticks, %d sent (%.0f%%); $%.4f\n",
		len(reqs), float64(len(reqs))/max(secs, 1), secs, len(ticks), sent, 100*float64(sent)/float64(max(len(ticks), 1)), usd)
	fmt.Fprintf(w, "%-8s %6s %6s %6s\n", "stage", "n", "p50", "p90")
	fmt.Fprintf(w, "%-8s %6d %s\n", "batch", len(batch), pct(batch))
	fmt.Fprintf(w, "%-8s %6d %s   (every sent tick, processed -> sent)\n", "tickwait", len(wait), pct(wait))
	for _, st := range stages {
		var d []float64
		for _, r := range reqs {
			if x := span(st.span(newest(ticks, r), r)); x >= 0 {
				d = append(d, x)
			}
		}
		if len(d) > 0 {
			fmt.Fprintf(w, "%-8s %6d %s\n", st.name, len(d), pct(d))
		}
	}
}
