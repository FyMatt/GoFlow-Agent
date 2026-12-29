package agent

import (
	"fmt"

	"github.com/FyMatt/GoFlow-Agent/internal/config"
	"github.com/FyMatt/GoFlow-Agent/internal/interfaces"
	"github.com/FyMatt/GoFlow-Agent/internal/llm"
)

// ReloadProviders replaces provider clients and reattaches each runner to the
// client for its configured provider. Existing sessions, tools, and skills are
// preserved; this is a provider-only hot reload.
func (r *Runtime) ReloadProviders(cfg *config.Config) error {
	if r == nil || cfg == nil {
		return fmt.Errorf("runtime and config are required")
	}
	registry, err := llm.NewRegistryWithPolicy(cfg.LLM, cfg.Providers, cfg.Workspace.LocalOnly)
	if err != nil {
		return err
	}
	clients := make(map[string]interfaces.LLMClient, len(r.clients))
	for _, name := range registry.Names() {
		client, err := registry.Client(name)
		if err != nil {
			return fmt.Errorf("provider %s: %w", name, err)
		}
		clients[name] = client
	}
	if len(clients) == 0 {
		return fmt.Errorf("reload produced no provider clients")
	}
	// Publish replacement runners instead of mutating runner.profile in place:
	// an in-flight stage keeps its stable profile/client snapshot, while the
	// next request sees the newly loaded provider model. Updating only llm
	// here used to leave every agent pinned to the previous model name after
	// setup saved a new provider model.
	r.pluginMu.Lock()
	defer r.pluginMu.Unlock()
	nextRunners := make(map[string]*AgentRunner, len(r.runners))
	for id, runner := range r.runners {
		profile := runner.profile
		if fresh, ok := cfg.Agents[id]; ok {
			profile = fresh
		}
		client, ok := clients[profile.Provider]
		if !ok {
			return fmt.Errorf("agent %s provider %s missing after reload", id, profile.Provider)
		}
		nextRunners[id] = &AgentRunner{
			id:           id,
			profile:      profile,
			llm:          client,
			executor:     runner.executor,
			fallbackUsed: runner.fallbackUsed,
		}
	}
	r.runners = nextRunners
	r.clients = clients
	r.cfg = cfg
	return nil
}
