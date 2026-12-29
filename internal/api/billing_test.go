package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/FyMatt/GoFlow-Agent/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestFetchProviderBalanceReadsDeepSeekBalance(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/user/balance" {
			t.Fatalf("unexpected path %s", request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer test-key" {
			t.Fatalf("unexpected authorization header %q", request.Header.Get("Authorization"))
		}
		body := `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"11.49","granted_balance":"0.00","topped_up_balance":"11.49"}]}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Content-Type": []string{"application/json"}},
		}, nil
	})}
	balance := fetchProviderBalance(context.Background(), t.TempDir(), config.LLMConfig{
		Provider: "openai-compatible",
		BaseURL:  "https://api.deepseek.com/v1",
		APIKey:   "test-key",
		Model:    "deepseek-flash",
	}, client)
	if !balance.Available || !balance.IsAvailable || len(balance.Balances) != 1 {
		t.Fatalf("expected available balance, got %#v", balance)
	}
	if balance.Balances[0].TotalBalance != "11.49" || balance.Balances[0].Currency != "CNY" {
		t.Fatalf("unexpected balance payload %#v", balance.Balances[0])
	}
}

func TestFetchProviderBalanceRejectsNonDeepSeekProvider(t *testing.T) {
	balance := fetchProviderBalance(context.Background(), t.TempDir(), config.LLMConfig{
		Provider: "openai-compatible",
		BaseURL:  "https://api.openai.com/v1",
		APIKey:   "test-key",
	}, http.DefaultClient)
	if balance.Available {
		t.Fatalf("non-DeepSeek provider should not report a balance: %#v", balance)
	}
}
