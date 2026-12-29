package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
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
			Name: "serial_list_ports", Kind: "read",
			Description: "列出本机串口（Windows 为 COM 口）及其设备路径。Console 线接入后先用这个工具确认端口，例如 COM3。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		},
		{
			Name: "serial_open", Kind: "exec",
			Description: "按串口参数打开一个会话并保持。默认 9600-8-N-1。打开后可用 write_port / read_port / expect_port，最后必须 close_port。同一端口重复打开会复用已有会话。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"port":{"type":"string","pattern":"^(COM[0-9]{1,3}|/dev/tty[A-Za-z0-9._-]+)$"},"baud_rate":{"type":"integer","minimum":300,"maximum":4000000,"default":9600},"data_bits":{"type":"integer","enum":[5,6,7,8],"default":8},"stop_bits":{"type":"integer","enum":[1,2],"default":1},"parity":{"type":"string","enum":["none","odd","even","mark","space"],"default":"none"},"timeout_ms":{"type":"integer","minimum":50,"maximum":30000,"default":1000}},"required":["port"],"additionalProperties":false}`),
		},
		{
			Name: "serial_write", Kind: "exec",
			Description: "向已打开会话写入文本命令。默认追加 CRLF，可用 newline=false 关闭；delay_ms 可在写入后等待设备回显。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"port":{"type":"string"},"data":{"type":"string","minLength":1,"maxLength":8192},"newline":{"type":"boolean","default":true},"delay_ms":{"type":"integer","minimum":0,"maximum":10000,"default":0}},"required":["port","data"],"additionalProperties":false}`),
		},
		{
			Name: "serial_read", Kind: "read",
			Description: "从会话读取最多 max_bytes 字节，直到超时。返回原始文本（非法字节以转义形式给出）。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"port":{"type":"string"},"timeout_ms":{"type":"integer","minimum":50,"maximum":60000,"default":2000},"max_bytes":{"type":"integer","minimum":1,"maximum":65536,"default":8192}},"required":["port"],"additionalProperties":false}`),
		},
		{
			Name: "serial_expect", Kind: "read",
			Description: "读取直到匹配正则或超时，返回匹配结果与到目前为止的缓冲内容，适合等待设备登录提示或命令回显。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"port":{"type":"string"},"pattern":{"type":"string","minLength":1,"maxLength":512},"timeout_ms":{"type":"integer","minimum":50,"maximum":120000,"default":5000},"max_bytes":{"type":"integer","minimum":1,"maximum":65536,"default":32768}},"required":["port","pattern"],"additionalProperties":false}`),
		},
		{
			Name: "serial_close", Kind: "exec",
			Description: "关闭串口会话并释放句柄。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"port":{"type":"string"}},"required":["port"],"additionalProperties":false}`),
		},
		{
			Name: "serial_sessions", Kind: "read",
			Description: "列出当前打开的串口会话及其参数。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		},
	}
}

func main() {
	manager := newSessionManager()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := serve(ctx, os.Stdin, os.Stdout, manager); err != nil {
		fmt.Fprintln(os.Stderr, "serial MCP stream failed")
		os.Exit(1)
	}
}

func serve(ctx context.Context, in io.Reader, out io.Writer, manager *sessionManager) error {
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
				resp["result"] = callTool(ctx, req.Params, manager)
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

func callTool(ctx context.Context, params json.RawMessage, manager *sessionManager) map[string]any {
	var input struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(params)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || len(params) > 1<<20 {
		return errorResult("invalid serial tool request")
	}
	if _, ok := toolsByName()[input.Name]; !ok {
		return errorResult("unknown serial tool: " + input.Name)
	}
	result, err := manager.handle(ctx, input.Name, input.Arguments)
	if err != nil {
		return errorResult(err.Error())
	}
	return map[string]any{"content": result, "is_error": false}
}

func errorResult(message string) map[string]any {
	return map[string]any{"content": message, "is_error": true}
}

func toolsByName() map[string]tool {
	byName := make(map[string]tool, 8)
	for _, item := range builtinTools() {
		byName[item.Name] = item
	}
	return byName
}

// sessionManager serializes access to every open serial port.
type sessionManager struct {
	mu       sync.Mutex
	sessions map[string]serialSession
}

func newSessionManager() *sessionManager {
	return &sessionManager{sessions: make(map[string]serialSession)}
}
