// Command bench runs the fixture trials against opendive and prints each
// trial and the medians. Start the fixture first (python3 bench/fixture/server.py)
// and open http://127.0.0.1:8765 in a browser tab on this machine.
//
//	go run ./bench [-n 16] [-tasks button,appear,form,correct] -- <opendive flags>
//
// Latency is from the instruction (with -voice, the end of saying it) to the
// first mouse down; for appear, from the GO circle shown to the first mouse
// down. Typed tasks use the server's
// receive time of the down, since the page's clock drifts from the Mac's
// (performance.timeOrigin is fixed at page load; 362 ms seen after days).
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

var fixture = flag.String("fixture", "http://127.0.0.1:8765", "the fixture server")

var voice = flag.Bool("voice", false, "speak each instruction into -sayto (that device must be the default input; without -voice pass -listen=false after --)")
var sayto = flag.String("sayto", loopback, "the audio device speech plays to: a loopback, never the speakers")

var fruit = strings.Fields("Apple Banana Cherry Grape Kiwi Lemon Mango Melon Orange Peach Pear Plum")

type event struct {
	Type, Label, What string
	Seq               int
	T                 float64
	TSrv              float64 `json:"t_srv"`
	Correct           *bool
}

func main() {
	n := flag.Int("n", 16, "trials of each task")
	tasks := flag.String("tasks", "button,appear,form,correct", "tasks to run, in order")
	flag.Parse()
	od := exec.Command("./opendive", flag.Args()...)
	in, err := od.StdinPipe()
	check(err)
	od.Stderr = os.Stderr
	check(od.Start())
	defer od.Process.Kill()
	time.Sleep(3 * time.Second)
	lat := map[string][]float64{}
	ok := map[string]int{}
	for _, task := range strings.Split(*tasks, ",") {
		for i := range *n {
			l, good := trial(task, in)
			fmt.Printf("%-8s %2d %-4s %s\n", task, i, map[bool]string{true: "ok", false: "FAIL"}[good], ms(l))
			if l > 0 {
				lat[task] = append(lat[task], l)
			}
			if good {
				ok[task]++
			}
		}
	}
	post("idle", map[string]any{"text": "Done"})
	fmt.Printf("\n%-8s %5s %6s %6s %6s\n", "task", "ok", "p50", "p90", "min")
	for _, task := range strings.Split(*tasks, ",") {
		l := lat[task]
		slices.Sort(l)
		if len(l) == 0 {
			l = []float64{0}
		}
		fmt.Printf("%-8s %2d/%-2d %6s %6s %6s\n", task, ok[task], *n, ms(l[len(l)/2]), ms(l[len(l)*9/10]), ms(l[0]))
	}
}

// trial runs one task and returns its latency in seconds (0 if no down) and
// whether it was done right.
func trial(task string, in io.Writer) (float64, bool) {
	post("idle", map[string]any{"text": "Ready"})
	time.Sleep(1200 * time.Millisecond)
	var p map[string]any
	var say []string
	switch task {
	case "button":
		t := fruit[rand.Intn(len(fruit))]
		p, say = map[string]any{"seed": rand.Intn(1e6), "target": t}, []string{"Click the " + t + " button."}
	case "form":
		p, say = map[string]any{"value": "Ada Lovelace"}, []string{"Type Ada Lovelace in the Name field and click Submit."}
	case "appear":
		p, say = map[string]any{"delay": 3000 + rand.Intn(3000), "x": 100 + rand.Intn(800), "y": 100 + rand.Intn(420)}, []string{"Click the red GO circle as soon as it appears."}
	case "correct":
		ab := rand.Perm(len(fruit))
		a, b := fruit[ab[0]], fruit[ab[1]]
		p, say = map[string]any{"seed": rand.Intn(1e6), "target": b, "first": a}, []string{"Click the " + a + " button.", "No, wait, click the " + b + " button instead."}
	default:
		panic("no task " + task)
	}
	name := task
	if task == "correct" {
		name = "button"
	}
	seq := post(name, p)
	time.Sleep(1200 * time.Millisecond)
	sent := now()
	if *voice {
		check(speak(*sayto, strings.Join(say, " ")))
		sent = now()
	} else {
		fmt.Fprintln(in, say[0])
		if len(say) > 1 {
			time.Sleep(500 * time.Millisecond)
			fmt.Fprintln(in, say[1])
		}
	}
	wait := map[bool]time.Duration{true: 15 * time.Second, false: 8 * time.Second}[task == "appear"]
	var ev []event
	for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if ev = events(seq); done(task, p, ev) {
			break
		}
	}
	time.Sleep(time.Second) // a wrong second click shows up here
	ev = events(seq)
	good := done(task, p, ev)
	if task == "form" {
		good = slices.ContainsFunc(ev, func(e event) bool { return e.Type == "submit" && e.Correct != nil && *e.Correct })
	}
	i := slices.IndexFunc(ev, func(e event) bool { return e.Type == "down" })
	if i < 0 {
		return 0, good
	}
	if task == "appear" {
		j := slices.IndexFunc(ev, func(e event) bool { return e.Type == "shown" && e.What == "go" })
		if j < 0 {
			return 0, good
		}
		return ev[i].T - ev[j].T, good
	}
	return ev[i].TSrv - sent, good
}

// done says the trial is over: the right click or the submit.
func done(task string, p map[string]any, ev []event) bool {
	return slices.ContainsFunc(ev, func(e event) bool {
		switch task {
		case "form":
			return e.Type == "submit"
		case "correct":
			return e.Type == "click" && e.Label == p["target"]
		}
		return e.Type == "click" && e.Correct != nil && *e.Correct
	})
}

func post(task string, p map[string]any) int {
	b, _ := json.Marshal(map[string]any{"task": task, "params": p, "run": "bench"})
	r, err := http.Post(*fixture+"/task", "application/json", bytes.NewReader(b))
	check(err)
	defer r.Body.Close()
	var v struct{ Seq int }
	check(json.NewDecoder(r.Body).Decode(&v))
	return v.Seq
}

func events(seq int) []event {
	r, err := http.Get(fmt.Sprintf("%s/events?since=%d", *fixture, seq))
	check(err)
	defer r.Body.Close()
	var ev []event
	check(json.NewDecoder(r.Body).Decode(&ev))
	return slices.DeleteFunc(ev, func(e event) bool { return e.Seq != seq })
}

func now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func ms(s float64) string {
	if s == 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f", s*1000)
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
