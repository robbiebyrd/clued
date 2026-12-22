// Package adapters lists the agents the dispatcher serves.
package adapters

import (
	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
)

// Default returns the adapters by agent name.
func Default() map[string]agenthook.Adapter {
	out := map[string]agenthook.Adapter{}
	for _, a := range []agenthook.Adapter{claudecode.New(), codex.New()} {
		out[a.Agent()] = a
	}
	return out
}
