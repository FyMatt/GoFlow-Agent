# Installs the optional external security tools into <root>\tools so a fresh
# GoFlow installation works without any environment variables.
param(
    [string]$Root = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path,
    [string]$NucleiVersion = "3.11.1",
    [string]$TemplatesVersion = "10.5.2",
    [switch]$SkipTemplates,
    [switch]$WithNmap,
    [switch]$WithSemgrep,
    [switch]$Force
)

$ErrorActionPreference = "Stop"
try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch {}
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$toolsDir = Join-Path $Root "tools"
New-Item -ItemType Directory -Force -Path $toolsDir | Out-Null
$tempRoot = Join-Path ([System.IO.Path]::GetTempPath()) ("goflow-tools-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $tempRoot | Out-Null

function Download([string]$Url, [string]$Destination) {
    Write-Host "下载 $Url"
    $progress = $ProgressPreference
    $ProgressPreference = "SilentlyContinue"
    try {
        Invoke-WebRequest -Uri $Url -OutFile $Destination -UseBasicParsing -MaximumRedirection 5
    } finally {
        $ProgressPreference = $progress
    }
}

function Expand-Zip([string]$Zip, [string]$Destination) {
    New-Item -ItemType Directory -Force -Path $Destination | Out-Null
    Expand-Archive -LiteralPath $Zip -DestinationPath $Destination -Force
}

function Find-Executable([string]$Directory, [string]$Name) {
    return Get-ChildItem -Path $Directory -Recurse -Filter $Name -File -ErrorAction SilentlyContinue |
        Select-Object -First 1
}

$installed = @{ installed_at = (Get-Date).ToString("o") }

# nuclei
$nucleiTarget = Join-Path $toolsDir "nuclei.exe"
if ($Force -or -not (Test-Path $nucleiTarget)) {
    $zip = Join-Path $tempRoot "nuclei.zip"
    Download "https://github.com/projectdiscovery/nuclei/releases/download/v$NucleiVersion/nuclei_${NucleiVersion}_windows_amd64.zip" $zip
    $expanded = Join-Path $tempRoot "nuclei"
    Expand-Zip $zip $expanded
    $binary = Find-Executable $expanded "nuclei.exe"
    if (-not $binary) { throw "nuclei.exe 未在压缩包中找到" }
    Copy-Item -LiteralPath $binary.FullName -Destination $nucleiTarget -Force
    $installed["nuclei"] = $NucleiVersion
    Write-Host "已安装 nuclei $NucleiVersion"
} else {
    Write-Host "nuclei 已存在，跳过（-Force 可重装）"
}

# nuclei templates
$templatesTarget = Join-Path $toolsDir "nuclei-templates"
if (-not $SkipTemplates) {
    if ($Force -or -not (Test-Path (Join-Path $templatesTarget "http"))) {
        $zip = Join-Path $tempRoot "nuclei-templates.zip"
        Download "https://github.com/projectdiscovery/nuclei-templates/archive/refs/tags/v$TemplatesVersion.zip" $zip
        $expanded = Join-Path $tempRoot "templates"
        Expand-Zip $zip $expanded
        $inner = Get-ChildItem -Path $expanded -Directory | Select-Object -First 1
        if (-not $inner) { throw "模板压缩包结构不符合预期" }
        if (Test-Path $templatesTarget) { Remove-Item -Recurse -Force $templatesTarget }
        Move-Item -LiteralPath $inner.FullName -Destination $templatesTarget
        $installed["nuclei_templates"] = $TemplatesVersion
        Write-Host "已安装 nuclei-templates v$TemplatesVersion"
    } else {
        Write-Host "nuclei-templates 已存在，跳过（-Force 可重装）"
    }
}

# nmap
if ($WithNmap) {
    $nmapTarget = Join-Path $toolsDir "nmap"
    if ($Force -or -not (Test-Path (Join-Path $nmapTarget "nmap.exe"))) {
        $zip = Join-Path $tempRoot "nmap.zip"
        Download "https://nmap.org/dist/nmap-7.92-win32.zip" $zip
        $expanded = Join-Path $tempRoot "nmap"
        Expand-Zip $zip $expanded
        $binary = Find-Executable $expanded "nmap.exe"
        if (-not $binary) { throw "nmap.exe 未在压缩包中找到" }
        New-Item -ItemType Directory -Force -Path $nmapTarget | Out-Null
        Copy-Item -Path (Join-Path $binary.Directory.FullName "*") -Destination $nmapTarget -Recurse -Force
        $installed["nmap"] = "7.92"
        Write-Host "已安装 nmap 7.92 到 tools\\nmap"
    } else {
        Write-Host "nmap 已存在，跳过"
    }
}

# semgrep (python package)
if ($WithSemgrep) {
    $python = Get-Command python -ErrorAction SilentlyContinue
    if (-not $python) {
        Write-Warning "未找到 python，跳过 semgrep 安装"
    } else {
        Write-Host "使用 pip 安装 semgrep"
        & $python.Source -m pip install --upgrade semgrep
        $installed["semgrep"] = "pip"
    }
}

$installed | ConvertTo-Json -Depth 4 | Set-Content -Path (Join-Path $toolsDir ".installed.json") -Encoding UTF8
Remove-Item -Recurse -Force $tempRoot -ErrorAction SilentlyContinue
Write-Host ""
Write-Host "完成。GoFlow 会自动发现 tools 目录，无需设置环境变量。"
Write-Host "验证：启动 GoFlow 后调用 list_external_tools，或在 red-team 工作流的 recon 阶段查看 nuclei 结果。"
