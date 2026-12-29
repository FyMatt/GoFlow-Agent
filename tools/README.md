# 内置工具目录

GoFlow 安装后会优先使用本目录中的工具，无需设置任何环境变量。运行一次安装脚本即可：

```powershell
powershell -ExecutionPolicy Bypass -File scripts\install-tools.ps1
```

## 目录约定

```
tools/
  nuclei.exe                # 漏洞模板扫描（ProjectDiscovery）
  nuclei-templates/         # 与 nuclei 匹配的模板集
  nmap/nmap.exe             # 可选：端口与服务扫描
  .installed.json           # 安装记录（版本、时间）
```

## 工具发现顺序

1. `GOFLOW_EXTERNAL_TOOLS=nuclei=...;nmap=...` 显式覆盖（可选）；
2. 系统 `PATH`；
3. 本目录（`tools/nuclei.exe`、`tools/nmap/nmap.exe`）；
4. `nuclei-templates`：`GOFLOW_NUCLEI_TEMPLATES` → 本目录 → 用户主目录。

## 安装选项

```powershell
# 只装 nuclei 与模板（默认）
powershell -ExecutionPolicy Bypass -File scripts\install-tools.ps1

# 额外安装 nmap / semgrep
powershell -ExecutionPolicy Bypass -File scripts\install-tools.ps1 -WithNmap -WithSemgrep

# 指定版本
powershell -ExecutionPolicy Bypass -File scripts\install-tools.ps1 -NucleiVersion 3.11.1 -TemplatesVersion 10.5.2

# 已存在时强制重装
powershell -ExecutionPolicy Bypass -File scripts\install-tools.ps1 -Force
```

安装完成后无需再配置，红队工作流的 `recon` 阶段会自动调用 nuclei；`list_external_tools` 会显示每个工具的可用状态与路径。

## 已验证

- nuclei 3.11.1：内置发现 + `profile=quick` 扫描，实测本地站点命中 10 条；
- nmap 7.92（`-WithNmap`）：内置发现 + `nmap_scan`，实测识别 127.0.0.1 的 5000/8080 开放端口；
- semgrep：脚本分支存在（`-WithSemgrep`，pip 安装），尚未实测。

## 扫描档位

`nuclei_scan` 支持 `profile`：`quick`（默认，精选模板）/ `standard`（misconfiguration 全目录）/ `deep`（追加 exposures）。
