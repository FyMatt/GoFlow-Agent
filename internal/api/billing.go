package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/FyMatt/GoFlow-Agent/internal/config"
)

type providerBalanceInfo struct {
	Currency        string `json:"currency"`
	TotalBalance    string `json:"total_balance"`
	GrantedBalance  string `json:"granted_balance"`
	ToppedUpBalance string `json:"topped_up_balance"`
}

type providerBalance struct {
	Available   bool                  `json:"available"`
	Provider    string                `json:"provider,omitempty"`
	Model       string                `json:"model,omitempty"`
	IsAvailable bool                  `json:"is_available"`
	Balances    []providerBalanceInfo `json:"balances,omitempty"`
	FetchedAt   string                `json:"fetched_at,omitempty"`
	Error       string                `json:"error,omitempty"`
}

// handleUsageBilling reports the provider account balance so operators can
// compare the recorded per-run cost with the real account balance. It only
// returns balance figures, never credentials.
func (s *Server) handleUsageBilling(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	if s == nil || s.runtime == nil {
		writeJSON(w, providerBalance{Available: false, Error: "runtime is not available"})
		return
	}
	provider, ok := s.runtime.Provider("primary")
	if !ok {
		for _, name := range s.runtime.ProviderNames() {
			if candidate, found := s.runtime.Provider(name); found {
				provider = candidate
				ok = true
				break
			}
		}
	}
	if !ok {
		writeJSON(w, providerBalance{Available: false, Error: "no provider configured"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	balance := fetchProviderBalance(ctx, s.runtime.RuntimeHome(), provider, http.DefaultClient)
	writeJSON(w, balance)
}

func fetchProviderBalance(ctx context.Context, dataRoot string, provider config.LLMConfig, client *http.Client) providerBalance {
	base := strings.TrimSpace(provider.BaseURL)
	if base == "" || !strings.Contains(strings.ToLower(base), "deepseek") {
		return providerBalance{Available: false, Provider: provider.Provider, Model: provider.Model, Error: "provider balance endpoint is not supported"}
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return providerBalance{Available: false, Provider: provider.Provider, Model: provider.Model, Error: "invalid provider base URL"}
	}
	apiKey := strings.TrimSpace(provider.APIKey)
	if strings.HasPrefix(apiKey, "secret://") {
		resolved, resolveErr := config.ResolveSecretReference(dataRoot, apiKey)
		if resolveErr != nil {
			return providerBalance{Available: false, Provider: provider.Provider, Model: provider.Model, Error: "provider api key is not available"}
		}
		apiKey = strings.TrimSpace(resolved)
	}
	if apiKey == "" {
		return providerBalance{Available: false, Provider: provider.Provider, Model: provider.Model, Error: "provider api key is not available"}
	}
	endpoint := parsed.Scheme + "://" + parsed.Host + "/user/balance"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return providerBalance{Available: false, Provider: provider.Provider, Model: provider.Model, Error: "could not build balance request"}
	}
	request.Header.Set("Authorization", "Bearer "+apiKey)
	request.Header.Set("Accept", "application/json")
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return providerBalance{Available: false, Provider: provider.Provider, Model: provider.Model, Error: "provider balance request failed"}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return providerBalance{Available: false, Provider: provider.Provider, Model: provider.Model, Error: fmt.Sprintf("provider balance endpoint returned HTTP %d", response.StatusCode)}
	}
	var payload struct {
		IsAvailable  bool                  `json:"is_available"`
		BalanceInfos []providerBalanceInfo `json:"balance_infos"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return providerBalance{Available: false, Provider: provider.Provider, Model: provider.Model, Error: "provider balance response was not valid JSON"}
	}
	return providerBalance{
		Available:   true,
		Provider:    provider.Provider,
		Model:       provider.Model,
		IsAvailable: payload.IsAvailable,
		Balances:    payload.BalanceInfos,
		FetchedAt:   time.Now().UTC().Format(time.RFC3339),
	}
}
