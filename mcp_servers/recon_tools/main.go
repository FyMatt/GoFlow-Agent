package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"sort"
	"strings"
	"time"
)

type tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	Kind        string          `json:"kind"`
}

func builtinTools() []tool {
	return []tool{
		{
			Name: "http_probe", Kind: "network",
			Description: "对授权目标发起一次受控 GET 请求，返回状态码、响应头、Cookie、标题、内容长度与正文片段。必须传 allowed_hosts 与 authorized_scope=true。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","minLength":1},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"timeout_ms":{"type":"integer","minimum":100,"maximum":30000,"default":8000},"max_bytes":{"type":"integer","minimum":256,"maximum":262144,"default":8192}},"required":["url","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "enumerate_paths", Kind: "network",
			Description: "按给定路径列表对授权目标做低频端点枚举，返回每个路径的状态码、长度、内容类型、跳转与标题。路径最多 200 条，串行请求。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"base_url":{"type":"string","minLength":1},"paths":{"type":"array","minItems":1,"maxItems":200,"items":{"type":"string","minLength":1,"maxLength":256}},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"timeout_ms":{"type":"integer","minimum":100,"maximum":15000,"default":5000},"max_bytes":{"type":"integer","minimum":256,"maximum":65536,"default":4096}},"required":["base_url","paths","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "extract_surface", Kind: "network",
			Description: "抓取授权目标页面并抽取攻击面：链接、表单、参数、脚本、响应头、Cookie、服务端与框架指纹。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","minLength":1},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"timeout_ms":{"type":"integer","minimum":100,"maximum":30000,"default":8000},"max_bytes":{"type":"integer","minimum":1024,"maximum":524288,"default":262144}},"required":["url","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
	}
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := serve(ctx, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "recon MCP stream failed")
		os.Exit(1)
	}
}

func serve(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	encoder := json.NewEncoder(out)
	for scanner.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		resp := map[string]any{"jsonrpc": "2.0"}
		if json.Unmarshal(scanner.Bytes(), &req) != nil {
			resp["id"] = nil
			resp["error"] = map[string]any{"code": -32700, "message": "invalid JSON"}
		} else {
			if len(req.ID) == 0 {
				continue
			}
			resp["id"] = req.ID
			switch req.Method {
			case "tools/list":
				resp["result"] = map[string]any{"tools": builtinTools()}
			case "tools/call":
				resp["result"] = callTool(ctx, req.Params)
			default:
				resp["error"] = map[string]any{"code": -32601, "message": "method not found"}
			}
		}
		if err := encoder.Encode(resp); err != nil {
			return errors.New("write response failed")
		}
	}
	return scanner.Err()
}

func callTool(ctx context.Context, params json.RawMessage) map[string]any {
	var input struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &input); err != nil || len(params) > 1<<20 {
		return fail("invalid recon tool request")
	}
	if input.Arguments == nil {
		input.Arguments = json.RawMessage(`{}`)
	}
	result, err := handle(ctx, input.Name, input.Arguments)
	if err != nil {
		return fail(err.Error())
	}
	return map[string]any{"content": result, "is_error": false}
}

func fail(message string) map[string]any {
	return map[string]any{"content": message, "is_error": true}
}

func handle(ctx context.Context, name string, arguments json.RawMessage) (string, error) {
	switch name {
	case "http_probe":
		var input probeInput
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		observation, err := probe(ctx, input, input.URL)
		if err != nil {
			return "", err
		}
		return toJSON(observation)
	case "enumerate_paths":
		var input enumerateInput
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		results, err := enumerate(ctx, input)
		if err != nil {
			return "", err
		}
		return toJSON(map[string]any{"base_url": input.BaseURL, "requested": len(input.Paths), "results": results})
	case "extract_surface":
		var input surfaceInput
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		surface, err := extractSurface(ctx, input)
		if err != nil {
			return "", err
		}
		return toJSON(surface)
	default:
		return "", fmt.Errorf("unknown recon tool: %s", name)
	}
}

type probeInput struct {
	URL          string   `json:"url"`
	AllowedHosts []string `json:"allowed_hosts"`
	Authorized   bool     `json:"authorized_scope"`
	TimeoutMS    int      `json:"timeout_ms"`
	MaxBytes     int      `json:"max_bytes"`
}

type enumerateInput struct {
	BaseURL      string   `json:"base_url"`
	Paths        []string `json:"paths"`
	AllowedHosts []string `json:"allowed_hosts"`
	Authorized   bool     `json:"authorized_scope"`
	TimeoutMS    int      `json:"timeout_ms"`
	MaxBytes     int      `json:"max_bytes"`
}

type surfaceInput struct {
	URL          string   `json:"url"`
	AllowedHosts []string `json:"allowed_hosts"`
	Authorized   bool     `json:"authorized_scope"`
	TimeoutMS    int      `json:"timeout_ms"`
	MaxBytes     int      `json:"max_bytes"`
}

type observation struct {
	URL         string              `json:"url"`
	Status      int                 `json:"status"`
	ContentType string              `json:"content_type"`
	Length      int                 `json:"length"`
	Title       string              `json:"title,omitempty"`
	Location    string              `json:"location,omitempty"`
	Server      string              `json:"server,omitempty"`
	Headers     map[string][]string `json:"headers,omitempty"`
	Cookies     []string            `json:"cookies,omitempty"`
	Snippet     string              `json:"snippet,omitempty"`
	Error       string              `json:"error,omitempty"`
}

func newClient(timeoutMS int) *http.Client {
	timeout := time.Duration(timeoutMS) * time.Millisecond
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 8 * time.Second
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: false, MinVersion: tls.VersionTLS12},
		DisableKeepAlives:     true,
		MaxIdleConns:          1,
		IdleConnTimeout:       5 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: timeout,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	}
	return &http.Client{Timeout: timeout, Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

func validateTarget(raw string, allowed []string, authorized bool) (*url.URL, error) {
	if !authorized {
		return nil, fmt.Errorf("authorized_scope must be true before any request")
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("target URL is invalid")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("target URL must use http or https")
	}
	host := strings.ToLower(parsed.Hostname())
	allowedSet := make(map[string]bool, len(allowed))
	for _, item := range allowed {
		allowedSet[strings.ToLower(strings.TrimSpace(item))] = true
	}
	if len(allowedSet) == 0 || (!allowedSet[host] && !allowedSet[strings.ToLower(parsed.Host)]) {
		return nil, fmt.Errorf("host %q is not in allowed_hosts", host)
	}
	return parsed, nil
}

func probe(ctx context.Context, input probeInput, target string) (observation, error) {
	parsed, err := validateTarget(target, input.AllowedHosts, input.Authorized)
	if err != nil {
		return observation{}, err
	}
	maxBytes := input.MaxBytes
	if maxBytes <= 0 || maxBytes > 262144 {
		maxBytes = 8192
	}
	client := newClient(input.TimeoutMS)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return observation{}, err
	}
	request.Header.Set("User-Agent", "GoFlow-Recon/1.0 (authorized)")
	response, err := client.Do(request)
	if err != nil {
		return observation{URL: parsed.String(), Error: err.Error()}, nil
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, int64(maxBytes)))
	result := observation{
		URL:         parsed.String(),
		Status:      response.StatusCode,
		ContentType: response.Header.Get("Content-Type"),
		Length:      len(body),
		Location:    response.Header.Get("Location"),
		Server:      response.Header.Get("Server"),
		Headers:     response.Header,
		Cookies:     cookieSummaries(response),
	}
	if strings.Contains(strings.ToLower(result.ContentType), "html") {
		result.Title = extractTitle(string(body))
		result.Snippet = snippet(string(body), 400)
	}
	return result, nil
}

func enumerate(ctx context.Context, input enumerateInput) ([]observation, error) {
	base, err := validateTarget(input.BaseURL, input.AllowedHosts, input.Authorized)
	if err != nil {
		return nil, err
	}
	if len(input.Paths) > 200 {
		input.Paths = input.Paths[:200]
	}
	results := make([]observation, 0, len(input.Paths))
	for _, path := range input.Paths {
		trimmed := strings.TrimSpace(path)
		if trimmed == "" {
			continue
		}
		relative, err := url.Parse(trimmed)
		if err != nil {
			results = append(results, observation{URL: trimmed, Error: "invalid path"})
			continue
		}
		target := base.ResolveReference(relative).String()
		observation, err := probe(ctx, probeInput{
			URL: target, AllowedHosts: input.AllowedHosts, Authorized: input.Authorized,
			TimeoutMS: input.TimeoutMS, MaxBytes: input.MaxBytes,
		}, target)
		if err != nil {
			observation = observationFromError(target, err)
		}
		results = append(results, observation)
	}
	return results, nil
}

type surface struct {
	URL             string              `json:"url"`
	Status          int                 `json:"status"`
	Server          string              `json:"server,omitempty"`
	PoweredBy       string              `json:"powered_by,omitempty"`
	Title           string              `json:"title,omitempty"`
	Generator       string              `json:"generator,omitempty"`
	Frameworks      []string            `json:"frameworks,omitempty"`
	Links           []string            `json:"links,omitempty"`
	Forms           []formSurface       `json:"forms,omitempty"`
	Parameters      []string            `json:"parameters,omitempty"`
	Scripts         []string            `json:"scripts,omitempty"`
	Cookies         []string            `json:"cookies,omitempty"`
	Headers         map[string][]string `json:"headers,omitempty"`
	SecuritySignals []string            `json:"security_signals,omitempty"`
}

type formSurface struct {
	Action string   `json:"action"`
	Method string   `json:"method"`
	Inputs []string `json:"inputs,omitempty"`
}

var (
	linkPattern   = regexp.MustCompile(`(?i)href\s*=\s*["']([^"']+)["']`)
	scriptPattern = regexp.MustCompile(`(?i)src\s*=\s*["']([^"']+)["']`)
	formPattern   = regexp.MustCompile(`(?is)<form\b([^>]*)>(.*?)</form>`)
	attrPattern   = regexp.MustCompile(`(?is)([a-zA-Z-]+)\s*=\s*["']([^"']*)["']`)
	inputPattern  = regexp.MustCompile(`(?is)<(?:input|select|textarea)\b([^>]*)>`)
	namePattern   = regexp.MustCompile(`(?is)name\s*=\s*["']([^"']+)["']`)
	generatorMeta = regexp.MustCompile(`(?i)<meta[^>]+name=["']generator["'][^>]+content=["']([^"']+)["']`)
)

func extractSurface(ctx context.Context, input surfaceInput) (surface, error) {
	parsed, err := validateTarget(input.URL, input.AllowedHosts, input.Authorized)
	if err != nil {
		return surface{}, err
	}
	maxBytes := input.MaxBytes
	if maxBytes <= 0 || maxBytes > 524288 {
		maxBytes = 262144
	}
	client := newClient(input.TimeoutMS)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return surface{}, err
	}
	request.Header.Set("User-Agent", "GoFlow-Recon/1.0 (authorized)")
	response, err := client.Do(request)
	if err != nil {
		return surface{}, err
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, int64(maxBytes)))
	text := string(body)
	result := surface{
		URL:       parsed.String(),
		Status:    response.StatusCode,
		Server:    response.Header.Get("Server"),
		PoweredBy: response.Header.Get("X-Powered-By"),
		Title:     extractTitle(text),
		Generator: firstMatch(generatorMeta, text),
		Cookies:   cookieSummaries(response),
		Headers:   response.Header,
		Links:     uniqueMatches(linkPattern, text, 200),
		Scripts:   uniqueMatches(scriptPattern, text, 100),
	}
	formMatches := formPattern.FindAllStringSubmatch(text, -1)
	for _, match := range formMatches {
		attrs := match[1]
		form := formSurface{
			Action: attrValue(attrs, "action"),
			Method: strings.ToUpper(strings.TrimSpace(attrValue(attrs, "method"))),
		}
		if form.Method == "" {
			form.Method = "GET"
		}
		for _, inputMatch := range inputPattern.FindAllStringSubmatch(match[2], -1) {
			if name := attrValue(inputMatch[1], "name"); name != "" {
				form.Inputs = append(form.Inputs, name)
			}
		}
		result.Forms = append(result.Forms, form)
	}
	paramSet := map[string]bool{}
	for _, link := range result.Links {
		parsedLink, err := url.Parse(link)
		if err != nil {
			continue
		}
		for key := range parsedLink.Query() {
			paramSet[key] = true
		}
	}
	for _, form := range result.Forms {
		for _, name := range form.Inputs {
			paramSet[name] = true
		}
	}
	for key := range paramSet {
		result.Parameters = append(result.Parameters, key)
	}
	sort.Strings(result.Parameters)
	result.Frameworks = fingerprintFrameworks(text, response.Header)
	result.SecuritySignals = securityHeaderSignals(response.Header)
	return result, nil
}

func extractTitle(text string) string {
	start := strings.Index(strings.ToLower(text), "<title")
	if start < 0 {
		return ""
	}
	end := strings.Index(strings.ToLower(text[start:]), "</title>")
	if end < 0 {
		return ""
	}
	segment := text[start+len("<title") : start+end]
	if close := strings.Index(segment, ">"); close >= 0 {
		segment = segment[close+1:]
	}
	return strings.TrimSpace(strings.Join(strings.Fields(segment), " "))
}

func snippet(text string, limit int) string {
	cleaned := strings.Join(strings.Fields(text), " ")
	if len(cleaned) <= limit {
		return cleaned
	}
	return cleaned[:limit]
}

func cookieSummaries(response *http.Response) []string {
	cookies := response.Cookies()
	items := make([]string, 0, len(cookies))
	for _, cookie := range cookies {
		flags := make([]string, 0, 4)
		if cookie.HttpOnly {
			flags = append(flags, "HttpOnly")
		}
		if cookie.Secure {
			flags = append(flags, "Secure")
		}
		if cookie.SameSite != http.SameSiteDefaultMode {
			flags = append(flags, "SameSite="+sameSiteName(cookie.SameSite))
		}
		items = append(items, fmt.Sprintf("%s=%s flags=[%s] path=%s", cookie.Name, "…", strings.Join(flags, ","), cookie.Path))
	}
	return items
}

func sameSiteName(mode http.SameSite) string {
	switch mode {
	case http.SameSiteLaxMode:
		return "Lax"
	case http.SameSiteStrictMode:
		return "Strict"
	case http.SameSiteNoneMode:
		return "None"
	default:
		return "Default"
	}
}

func securityHeaderSignals(headers http.Header) []string {
	signals := make([]string, 0, 6)
	for _, name := range []string{"Content-Security-Policy", "X-Frame-Options", "X-Content-Type-Options", "Referrer-Policy", "Strict-Transport-Security", "Permissions-Policy"} {
		if strings.TrimSpace(headers.Get(name)) == "" {
			signals = append(signals, "missing "+name)
		}
	}
	return signals
}

func fingerprintFrameworks(text string, headers http.Header) []string {
	hints := map[string]string{
		"flask":      "Python/Flask",
		"django":     "Python/Django",
		"express":    "Node.js/Express",
		"wp-content": "WordPress",
		"react":      "React",
		"vue":        "Vue",
	}
	lower := strings.ToLower(text)
	found := make([]string, 0, 4)
	for needle, label := range hints {
		if strings.Contains(lower, needle) {
			found = append(found, label)
		}
	}
	if server := strings.ToLower(headers.Get("Server")); strings.Contains(server, "werkzeug") || strings.Contains(server, "python") {
		found = append(found, "Werkzeug/Python")
	}
	sort.Strings(found)
	return uniqueStrings(found)
}

func uniqueMatches(pattern *regexp.Regexp, text string, limit int) []string {
	items := make([]string, 0, limit)
	seen := map[string]bool{}
	for _, match := range pattern.FindAllStringSubmatch(text, -1) {
		if len(match) < 2 {
			continue
		}
		value := strings.TrimSpace(match[1])
		if value == "" || strings.HasPrefix(value, "javascript:") || strings.HasPrefix(value, "#") || seen[value] {
			continue
		}
		seen[value] = true
		items = append(items, value)
		if len(items) >= limit {
			break
		}
	}
	return items
}

func attrValue(attrs, name string) string {
	for _, match := range attrPattern.FindAllStringSubmatch(attrs, -1) {
		if strings.EqualFold(match[1], name) {
			return strings.TrimSpace(match[2])
		}
	}
	return ""
}

func firstMatch(pattern *regexp.Regexp, text string) string {
	match := pattern.FindStringSubmatch(text)
	if len(match) < 2 {
		return ""
	}
	return strings.TrimSpace(match[1])
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

func observationFromError(target string, err error) observation {
	return observation{URL: target, Error: err.Error()}
}

func decode(data json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func toJSON(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
