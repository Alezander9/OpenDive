//go:build ignore

// Command gen writes catalog.json: the models of the README's table, with the
// fields OpenDive reads, from the published catalog.
package main

import (
	"context"
	"encoding/json"
	"log"
	"os"

	"github.com/mainplane-ai/mainplane/pkg/catalog"
)

func main() {
	all, err := catalog.Fetch(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	ids := []string{"openai/gpt-6.1-terra", "anthropic/claude-haiku-5-5", "chatgpt/gpt-6.1-terra", "claude-code/claude-haiku-5-5", "minimax/MiniMax-M3.1-Flash", "deepseek/deepseek-flash"}
	c := catalog.Catalog{
		Version:   all.Version,
		Providers: map[string]catalog.Provider{"google": all.Providers["google"]}, // of a model in own
		Presets:   map[string]catalog.Preset{},
		Groups:    map[string][]string{catalog.SelfHosted: ids},
	}
	for _, id := range ids {
		p, ok := all.Presets[id]
		if !ok {
			log.Fatal("not in the catalog: ", id)
		}
		c.Presets[id] = catalog.Preset{Name: p.Name, Provider: p.Provider, Model: p.Model, Params: p.Params, Cost: p.Cost, Settings: p.Settings}
		c.Providers[p.Provider] = all.Providers[p.Provider]
	}
	b, err := json.Marshal(c)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("catalog.json", append(b, '\n'), 0o644); err != nil {
		log.Fatal(err)
	}
}
