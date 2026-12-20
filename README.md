# OpenDive

A live computer use loop in Go: the model watches the screen, hears you, and acts as it streams.
A reference implementation of a Skydive-like loop on public model APIs, not a product.

```
tick machine:    every period (-tick, 250 ms): record frames, words, typed lines -> process -> processed tick (maybe empty)
request machine: whenever no request is in flight: send all ready processed ticks in one request
                 -> each streamed line of the reply runs at once
```

macOS 26 for now. Needs Go 1.27, Xcode (swiftc), Screen Recording, Accessibility and Microphone for the terminal that runs it, and an OpenAI key.

```
go generate ./speech                   # builds the Swift speech shim
go build ./cmd/opendive
OPENAI_API_KEY=... ./opendive          # type an instruction in the terminal and press Return
ctrl+space                             # or type it in the field over the mark (or click the mark, or ctrl+opt+return)
ctrl+opt+space                         # listen (or start with -listen); cmd+d in the field, or its mic button
escape escape                          # within a second: stop all tasks (or the stop button)
ctrl+c                                 # in its terminal: quit (or Quit in the OD menu bar item, or right-click the mark)
./opendive ticks                       # per-stage timings of the last run
```

Where things are: `tick/loop.go` runs the two machines, `tick/process.go` turns each period into what the model gets,
`command/command.go` is the command language, `model/` talks to the model. Every run is logged to `~/.opendive/runs/`.

The shortcuts follow Skydive. While OpenDive runs it takes Control+Space with an event tap, ahead of Skydive's own launcher and the macOS input source switch; they get it back when it quits.

The two numbers over the mark at the top of the screen are the run's cost so far and the last request's latency (sent to its first command line).

The model sees "context left N of M tokens" (-cap, 32000) in each message. At 0, or when it writes newcontext, the context starts fresh: older ticks drop out, and its memory, tasks and notes are kept. search QUERY finds earlier lines.

MIT license.
