package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// serialSession is one open serial port.
type serialSession interface {
	Info() map[string]any
	Write(data []byte) error
	Read(timeout time.Duration, maxBytes int) ([]byte, error)
	Close() error
}

type serialConfig struct {
	Port      string `json:"port"`
	BaudRate  int    `json:"baud_rate"`
	DataBits  int    `json:"data_bits"`
	StopBits  int    `json:"stop_bits"`
	Parity    string `json:"parity"`
	TimeoutMS int    `json:"timeout_ms"`
}

func (m *sessionManager) handle(ctx context.Context, name string, arguments json.RawMessage) (string, error) {
	if len(arguments) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	switch name {
	case "serial_list_ports":
		ports, err := listSerialPorts()
		if err != nil {
			return "", err
		}
		return jsonText(map[string]any{"ports": ports})
	case "serial_sessions":
		m.mu.Lock()
		defer m.mu.Unlock()
		sessions := make([]map[string]any, 0, len(m.sessions))
		for _, session := range m.sessions {
			sessions = append(sessions, session.Info())
		}
		return jsonText(map[string]any{"sessions": sessions})
	case "serial_open":
		var input serialConfig
		if err := strictDecode(arguments, &input); err != nil {
			return "", fmt.Errorf("invalid open_port arguments: %w", err)
		}
		config, err := normalizeSerialConfig(input)
		if err != nil {
			return "", err
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if existing, ok := m.sessions[config.Port]; ok {
			return jsonText(map[string]any{"status": "reused", "session": existing.Info()})
		}
		session, err := openSerialSession(config)
		if err != nil {
			return "", err
		}
		m.sessions[config.Port] = session
		return jsonText(map[string]any{"status": "opened", "session": session.Info()})
	case "serial_write":
		var input struct {
			Port    string `json:"port"`
			Data    string `json:"data"`
			Newline *bool  `json:"newline"`
			DelayMS int    `json:"delay_ms"`
		}
		if err := strictDecode(arguments, &input); err != nil {
			return "", fmt.Errorf("invalid write_port arguments: %w", err)
		}
		port := strings.ToUpper(strings.TrimSpace(input.Port))
		if port == "" {
			return "", fmt.Errorf("port is required")
		}
		if strings.TrimSpace(input.Data) == "" || len(input.Data) > 8192 {
			return "", fmt.Errorf("data must be 1..8192 characters")
		}
		session, err := m.session(port)
		if err != nil {
			return "", err
		}
		payload := input.Data
		if input.Newline == nil || *input.Newline {
			payload += "\r\n"
		}
		if input.DelayMS < 0 || input.DelayMS > 10000 {
			return "", fmt.Errorf("delay_ms must be between 0 and 10000")
		}
		started := time.Now()
		if err := session.Write([]byte(payload)); err != nil {
			return "", err
		}
		if input.DelayMS > 0 {
			time.Sleep(time.Duration(input.DelayMS) * time.Millisecond)
		}
		return jsonText(map[string]any{"status": "written", "port": port, "bytes": len(payload), "duration_ms": time.Since(started).Milliseconds()})
	case "serial_read":
		var input struct {
			Port      string `json:"port"`
			TimeoutMS int    `json:"timeout_ms"`
			MaxBytes  int    `json:"max_bytes"`
		}
		if err := strictDecode(arguments, &input); err != nil {
			return "", fmt.Errorf("invalid read_port arguments: %w", err)
		}
		session, err := m.session(strings.ToUpper(strings.TrimSpace(input.Port)))
		if err != nil {
			return "", err
		}
		timeout, maxBytes, err := normalizeReadOptions(input.TimeoutMS, input.MaxBytes, 2000, 8192)
		if err != nil {
			return "", err
		}
		started := time.Now()
		data, err := session.Read(timeout, maxBytes)
		if err != nil {
			return "", err
		}
		return jsonText(map[string]any{"port": strings.ToUpper(input.Port), "bytes": len(data), "text": printableText(data), "duration_ms": time.Since(started).Milliseconds()})
	case "serial_expect":
		var input struct {
			Port      string `json:"port"`
			Pattern   string `json:"pattern"`
			TimeoutMS int    `json:"timeout_ms"`
			MaxBytes  int    `json:"max_bytes"`
		}
		if err := strictDecode(arguments, &input); err != nil {
			return "", fmt.Errorf("invalid expect_port arguments: %w", err)
		}
		pattern, err := regexp.Compile(input.Pattern)
		if err != nil {
			return "", fmt.Errorf("pattern is not a valid regular expression: %w", err)
		}
		session, err := m.session(strings.ToUpper(strings.TrimSpace(input.Port)))
		if err != nil {
			return "", err
		}
		timeout, maxBytes, err := normalizeReadOptions(input.TimeoutMS, input.MaxBytes, 5000, 32768)
		if err != nil {
			return "", err
		}
		deadline := time.Now().Add(timeout)
		var buffer []byte
		matched := false
		for time.Now().Before(deadline) && len(buffer) < maxBytes {
			remaining := time.Until(deadline)
			chunk, readErr := session.Read(remaining, maxBytes-len(buffer))
			if readErr != nil {
				return "", readErr
			}
			buffer = append(buffer, chunk...)
			if pattern.Match(buffer) {
				matched = true
				break
			}
			if len(chunk) == 0 {
				break
			}
		}
		text := printableText(buffer)
		result := map[string]any{"port": strings.ToUpper(input.Port), "matched": matched, "bytes": len(buffer), "text": text}
		if match := pattern.FindString(text); match != "" {
			result["match"] = match
		}
		return jsonText(result)
	case "serial_close":
		var input struct {
			Port string `json:"port"`
		}
		if err := strictDecode(arguments, &input); err != nil {
			return "", fmt.Errorf("invalid close_port arguments: %w", err)
		}
		port := strings.ToUpper(strings.TrimSpace(input.Port))
		m.mu.Lock()
		session, ok := m.sessions[port]
		if ok {
			delete(m.sessions, port)
		}
		m.mu.Unlock()
		if !ok {
			return jsonText(map[string]any{"status": "not_open", "port": port})
		}
		if err := session.Close(); err != nil {
			return "", err
		}
		return jsonText(map[string]any{"status": "closed", "port": port})
	default:
		return "", fmt.Errorf("unknown serial tool: %s", name)
	}
}

func (m *sessionManager) session(port string) (serialSession, error) {
	if port == "" {
		return nil, fmt.Errorf("port is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.sessions[port]
	if !ok {
		return nil, fmt.Errorf("serial port %s is not open; call open_port first", port)
	}
	return session, nil
}

func strictDecode(data json.RawMessage, target any) error {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func normalizeSerialConfig(input serialConfig) (serialConfig, error) {
	port := strings.ToUpper(strings.TrimSpace(input.Port))
	if !validSerialPortName(port) {
		return serialConfig{}, fmt.Errorf("port must look like COM3 or /dev/ttyUSB0")
	}
	config := serialConfig{Port: port, BaudRate: input.BaudRate, DataBits: input.DataBits, StopBits: input.StopBits, Parity: strings.ToLower(strings.TrimSpace(input.Parity)), TimeoutMS: input.TimeoutMS}
	if config.BaudRate == 0 {
		config.BaudRate = 9600
	}
	if config.BaudRate < 300 || config.BaudRate > 4000000 {
		return serialConfig{}, fmt.Errorf("baud_rate must be between 300 and 4000000")
	}
	if config.DataBits == 0 {
		config.DataBits = 8
	}
	if config.DataBits < 5 || config.DataBits > 8 {
		return serialConfig{}, fmt.Errorf("data_bits must be between 5 and 8")
	}
	if config.StopBits == 0 {
		config.StopBits = 1
	}
	if config.StopBits != 1 && config.StopBits != 2 {
		return serialConfig{}, fmt.Errorf("stop_bits must be 1 or 2")
	}
	if config.Parity == "" {
		config.Parity = "none"
	}
	switch config.Parity {
	case "none", "odd", "even", "mark", "space":
	default:
		return serialConfig{}, fmt.Errorf("parity must be none, odd, even, mark or space")
	}
	if config.TimeoutMS == 0 {
		config.TimeoutMS = 1000
	}
	if config.TimeoutMS < 50 || config.TimeoutMS > 30000 {
		return serialConfig{}, fmt.Errorf("timeout_ms must be between 50 and 30000")
	}
	return config, nil
}

func normalizeReadOptions(timeoutMS, maxBytes, defaultTimeout, maximumBytes int) (time.Duration, int, error) {
	if timeoutMS == 0 {
		timeoutMS = defaultTimeout
	}
	if timeoutMS < 50 || timeoutMS > 120000 {
		return 0, 0, fmt.Errorf("timeout_ms must be between 50 and 120000")
	}
	if maxBytes == 0 {
		maxBytes = maximumBytes
	}
	if maxBytes < 1 || maxBytes > 65536 {
		return 0, 0, fmt.Errorf("max_bytes must be between 1 and 65536")
	}
	return time.Duration(timeoutMS) * time.Millisecond, maxBytes, nil
}

func validSerialPortName(port string) bool {
	upper := strings.ToUpper(port)
	if strings.HasPrefix(upper, "COM") && len(upper) <= 6 {
		suffix := strings.TrimPrefix(upper, "COM")
		if suffix == "" {
			return false
		}
		for _, char := range suffix {
			if char < '0' || char > '9' {
				return false
			}
		}
		return true
	}
	return strings.HasPrefix(port, "/dev/tty")
}

func printableText(data []byte) string {
	var builder strings.Builder
	builder.Grow(len(data))
	for _, char := range data {
		switch {
		case char == '\r' || char == '\n' || char == '\t' || (char >= 0x20 && char < 0x7f):
			builder.WriteByte(char)
		case char >= 0x20:
			builder.WriteRune('·')
		default:
			builder.WriteString(fmt.Sprintf("\\x%02x", char))
		}
	}
	return builder.String()
}

func jsonText(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

var _ = context.Background
