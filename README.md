# OpenDive

A live computer use loop in Go: the model watches the screen, hears you, and acts as it streams.
A reference implementation of a Skydive-like loop on public model APIs, not a product.

```
capture (frames, words, input) -> tick: decide -> one request or none -> each streamed line runs at once
```

macOS 26 for now. Needs Go 1.27, Xcode (swiftc), Screen Recording, Accessibility and Microphone for the terminal that runs it, and an OpenAI key.

```
go generate ./speech                   # builds the Swift speech shim
go build ./cmd/opendive
OPENAI_API_KEY=... ./opendive          # type an instruction and press Return
ctrl+opt+space                         # listen (or start with -listen)
./opendive ticks                       # per-stage timings of the last run
```

Where things are: `tick/decide.go` chooses what each tick sends, `tick/loop.go` runs the ticks,
`command/command.go` is the command language, `model/` talks to the model. Every run is logged to `~/.opendive/runs/`.

MIT license.
