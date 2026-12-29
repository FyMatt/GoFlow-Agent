package agent

import "testing"

func TestClassifyProviderInterruption(t *testing.T) {
	cases := map[string]string{
		"context length exceeded":          "context_length_exceeded",
		"Post https://api: unexpected EOF": "provider_connection_eof",
		"context deadline exceeded":        "provider_timeout",
		"429 too many requests":            "provider_rate_limited",
		"503 service unavailable":          "provider_unavailable",
		"boom":                             "provider_error",
	}
	for input, want := range cases {
		if got := classifyProviderInterruption(errString(input)); got != want {
			t.Fatalf("classify(%q)=%q want %q", input, got, want)
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }
