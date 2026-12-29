package agent

import (
	"strings"
)

// classifyProviderInterruption turns transport errors into stable, operator-facing
// codes. The raw provider error stays in the message; the code makes the resume
// decision explainable without treating every interruption as a context overflow.
func classifyProviderInterruption(err error) string {
	if err == nil {
		return "provider_error"
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "context length"), strings.Contains(message, "maximum context"), strings.Contains(message, "prompt is too long"):
		return "context_length_exceeded"
	case strings.Contains(message, "unexpected eof"), strings.Contains(message, "connection reset"), strings.Contains(message, "broken pipe"):
		return "provider_connection_eof"
	case strings.Contains(message, "deadline exceeded"), strings.Contains(message, "timeout"):
		return "provider_timeout"
	case strings.Contains(message, "429"), strings.Contains(message, "rate limit"), strings.Contains(message, "too many requests"):
		return "provider_rate_limited"
	case strings.Contains(message, "503"), strings.Contains(message, "service unavailable"):
		return "provider_unavailable"
	default:
		return "provider_error"
	}
}
