#!/usr/bin/env python3
"""Build Windows amd64 GoFlow release archives.

The script intentionally uses only the Python standard library so it can run in
local shells and GitHub Actions without extra packaging dependencies.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import shutil
import subprocess
import tarfile
import zipfile
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
DEFAULT_TARGETS = [
    ("windows", "amd64"),
    ("linux", "amd64"),
]
GO_PROJECTS = [
    ("goflow", "./cmd/goflow"),
    ("goflow-install", "./cmd/goflow-install"),
    ("file_tools", "./mcp_servers/file_tools"),
    ("command_tools", "./mcp_servers/command_tools"),
    ("skill_runner", "./mcp_servers/skill_runner"),
    ("web_tools", "./mcp_servers/web_tools"),
    ("network_tools", "./mcp_servers/network_tools"),
    ("office_tools", "./mcp_servers/office_tools"),
    ("host_tools", "./mcp_servers/host_tools"),
    ("ssh_tools", "./mcp_servers/ssh_tools"),
    ("notification_tools", "./mcp_servers/notification_tools"),
    ("serial_tools", "./mcp_servers/serial_tools"),
    ("log_audit_tools", "./mcp_servers/log_audit_tools"),
    ("recon_tools", "./mcp_servers/recon_tools"),
    ("external_tools", "./mcp_servers/external_tools"),
]
COMMON_DIRS = ["configs", "skills", "docs", "kits", "templates", "workflows", "examples", "tools/nuclei-templates"]
COMMON_FILES = [
    ".env.example",
    "LICENSE",
    "README.md",
    "README.zh-CN.md",
    "mcp_servers/python_notes.py",
    "scripts/install-tools.ps1",
    "scripts/markdown_to_docx.py",
    "scripts/credential_spray.py",
    "scripts/waf_bypass_probe.py",
    "scripts/captcha_analyze.py",
    "scripts/readonly_db_probe.py",
    "scripts/poc_library.py",
    "tools/README.md",
    "mcp_servers/notification_tools/README.md",
    "mcp_servers/notification_tools/README.zh-CN.md",
]


def parse_target(value: str) -> tuple[str, str]:
    parts = value.split("/")
    if len(parts) != 2 or not parts[0] or not parts[1]:
        raise argparse.ArgumentTypeError("target must use GOOS/GOARCH, for example windows/amd64")
    target = (parts[0], parts[1])
    if target not in DEFAULT_TARGETS:
        raise argparse.ArgumentTypeError("supported release target is windows/amd64")
    return target


def run(command: list[str], env: dict[str, str]) -> None:
    print("+", " ".join(command))
    subprocess.run(command, cwd=ROOT, env=env, check=True)


def binary_name(name: str, goos: str) -> str:
    if goos == "windows":
        return f"{name}.exe"
    return name


def build_go_binary(name: str, package: str, version: str, goos: str, goarch: str, out_dir: Path) -> None:
    env = os.environ.copy()
    env.update({"CGO_ENABLED": "0", "GOOS": goos, "GOARCH": goarch})
    # Release builds must not depend on a user-owned, potentially read-only
    # global Go build cache. Keep generated cache data outside the archive.
    cache_dir = Path(os.environ.get("GOFLOW_RELEASE_GOCACHE", str(ROOT / ".artifacts" / "release-gocache")))
    cache_dir.mkdir(parents=True, exist_ok=True)
    env["GOCACHE"] = str(cache_dir)
    module_cache_dir = Path(
        os.environ.get("GOFLOW_RELEASE_GOMODCACHE", str(ROOT / ".artifacts" / "release-modcache"))
    )
    module_cache_dir.mkdir(parents=True, exist_ok=True)
    env["GOMODCACHE"] = str(module_cache_dir)
    output = out_dir / binary_name(name, goos)
    ldflags = "-s -w"
    if name == "goflow":
        ldflags += f" -X github.com/FyMatt/GoFlow-Agent/internal/version.Version={version}"
    run(
        [
            "go",
            "build",
            "-trimpath",
            "-ldflags",
            ldflags,
            "-o",
            str(output),
            package,
        ],
        env,
    )


def copy_common_assets(stage_dir: Path) -> None:
    for dirname in COMMON_DIRS:
        src = ROOT / dirname
        if src.exists():
            shutil.copytree(src, stage_dir / dirname, ignore=shutil.ignore_patterns("__pycache__"))
    for filename in COMMON_FILES:
        src = ROOT / filename
        if src.exists():
            dst = stage_dir / filename
            dst.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(src, dst)


def write_launchers(stage_dir: Path, goos: str) -> None:
    if goos == "windows":
        script = stage_dir / "run-goflow.cmd"
        script.write_text(
            """@echo off
setlocal
chcp 65001 >nul
set "ROOT=%~dp0"
if exist "%ROOT%.env" (
  for /f "usebackq eol=# tokens=1,* delims==" %%A in ("%ROOT%.env") do set "%%A=%%B"
)
if "%GOFLOW_API_KEY%"=="" (
  echo [GoFlow] GOFLOW_API_KEY is not set. Put GOFLOW_API_KEY=your-key in "%ROOT%.env" or the environment.
)
if "%GOFLOW_DATA_ROOT%"=="" set "GOFLOW_DATA_ROOT=%LOCALAPPDATA%\\GoFlow\\data"
set "GOFLOW_FILE_TOOLS_CMD=%ROOT%bin\\file_tools.exe"
set "GOFLOW_COMMAND_TOOLS_CMD=%ROOT%bin\\command_tools.exe"
set "GOFLOW_SKILL_RUNNER_CMD=%ROOT%bin\\skill_runner.exe"
set "GOFLOW_WEB_TOOLS_CMD=%ROOT%bin\\web_tools.exe"
set "GOFLOW_NETWORK_TOOLS_CMD=%ROOT%bin\\network_tools.exe"
set "GOFLOW_OFFICE_TOOLS_CMD=%ROOT%bin\\office_tools.exe"
set "GOFLOW_HOST_TOOLS_CMD=%ROOT%bin\\host_tools.exe"
set "GOFLOW_SSH_TOOLS_CMD=%ROOT%bin\\ssh_tools.exe"
set "GOFLOW_NOTIFICATION_TOOLS_CMD=%ROOT%bin\\notification_tools.exe"
set "GOFLOW_SERIAL_TOOLS_CMD=%ROOT%bin\\serial_tools.exe"
set "GOFLOW_LOG_AUDIT_TOOLS_CMD=%ROOT%bin\\log_audit_tools.exe"
set "GOFLOW_RECON_TOOLS_CMD=%ROOT%bin\\recon_tools.exe"
set "GOFLOW_EXTERNAL_TOOLS_CMD=%ROOT%bin\\external_tools.exe"
if "%GOFLOW_PYTHON_CMD%"=="" set "GOFLOW_PYTHON_CMD=python"
set "GOFLOW_PYTHON_NOTES_PATH=%ROOT%mcp_servers\\python_notes.py"
if "%~1"=="" (
  set "WORKSPACE=%CD%\\workspace"
) else (
  set "WORKSPACE=%~1"
)
echo Starting GoFlow Web Studio at http://127.0.0.1:8080/console
"%ROOT%bin\\goflow.exe" --config "%ROOT%configs\\goflow.binary.yaml" --workspace "%WORKSPACE%" --http :8080
""",
            encoding="utf-8",
            newline="\r\n",
        )
        return

    script = stage_dir / "run-goflow.sh"
    script.write_text(
        """#!/usr/bin/env sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
if [ -f "$ROOT/.env" ]; then
  set -a
  . "$ROOT/.env"
  set +a
fi
if [ -z "${GOFLOW_API_KEY:-}" ]; then
  echo "[GoFlow] GOFLOW_API_KEY is not set. Put GOFLOW_API_KEY=your-key in $ROOT/.env or the environment." >&2
fi
export GOFLOW_DATA_ROOT="${GOFLOW_DATA_ROOT:-${XDG_DATA_HOME:-$HOME/.local/share}/goflow}"
export GOFLOW_FILE_TOOLS_CMD="$ROOT/bin/file_tools"
export GOFLOW_COMMAND_TOOLS_CMD="$ROOT/bin/command_tools"
export GOFLOW_SKILL_RUNNER_CMD="$ROOT/bin/skill_runner"
export GOFLOW_WEB_TOOLS_CMD="$ROOT/bin/web_tools"
export GOFLOW_NETWORK_TOOLS_CMD="$ROOT/bin/network_tools"
export GOFLOW_OFFICE_TOOLS_CMD="$ROOT/bin/office_tools"
export GOFLOW_HOST_TOOLS_CMD="$ROOT/bin/host_tools"
export GOFLOW_SSH_TOOLS_CMD="$ROOT/bin/ssh_tools"
export GOFLOW_NOTIFICATION_TOOLS_CMD="$ROOT/bin/notification_tools"
export GOFLOW_SERIAL_TOOLS_CMD="$ROOT/bin/serial_tools"
export GOFLOW_LOG_AUDIT_TOOLS_CMD="$ROOT/bin/log_audit_tools"
export GOFLOW_RECON_TOOLS_CMD="$ROOT/bin/recon_tools"
export GOFLOW_EXTERNAL_TOOLS_CMD="$ROOT/bin/external_tools"
export GOFLOW_PYTHON_CMD="${GOFLOW_PYTHON_CMD:-python3}"
export GOFLOW_PYTHON_NOTES_PATH="$ROOT/mcp_servers/python_notes.py"
WORKSPACE="${1:-$PWD/workspace}"
echo "Starting GoFlow Web Studio at http://127.0.0.1:8080/console"
exec "$ROOT/bin/goflow" --config "$ROOT/configs/goflow.binary.yaml" --workspace "$WORKSPACE" --http :8080
""",
        encoding="utf-8",
    )
    script.chmod(0o755)


def archive_target(stage_dir: Path, archive_base: Path, goos: str) -> Path:
    if goos == "windows":
        archive_path = archive_base.parent / f"{archive_base.name}.zip"
        with zipfile.ZipFile(archive_path, "w", compression=zipfile.ZIP_DEFLATED) as archive:
            for path in sorted(stage_dir.rglob("*")):
                archive.write(path, path.relative_to(stage_dir.parent))
        return archive_path

    archive_path = archive_base.parent / f"{archive_base.name}.tar.gz"
    with tarfile.open(archive_path, "w:gz") as archive:
        for path in sorted(stage_dir.rglob("*")):
            arcname = str(path.relative_to(stage_dir.parent))
            info = archive.gettarinfo(str(path), arcname=arcname)
            # Windows checkouts do not preserve POSIX executable bits. Set
            # deterministic modes so the Linux archive runs after extraction.
            if path.is_dir():
                info.mode = 0o755
            elif path.parent.name == "bin" or path.suffix == ".sh":
                info.mode = 0o755
            else:
                info.mode = 0o644
            if path.is_file():
                with path.open("rb") as handle:
                    archive.addfile(info, handle)
            else:
                archive.addfile(info)
    return archive_path


def write_install_manifest(stage_dir: Path, version: str) -> None:
    """Record the release baseline used to preserve user-modified files.

    The updater compares files in the previous installation with this baseline.
    Unmodified shipped files may be replaced by a newer release; modified or
    user-created files are kept. The manifest itself is excluded from hashes.
    """
    manifest_name = ".goflow-install-manifest.json"
    files: dict[str, str] = {}
    for path in sorted(stage_dir.rglob("*")):
        if not path.is_file() or path.name == manifest_name:
            continue
        relative = path.relative_to(stage_dir).as_posix()
        files[relative] = hashlib.sha256(path.read_bytes()).hexdigest()
    manifest = {"schema": 1, "version": version.lstrip("v"), "files": files}
    (stage_dir / manifest_name).write_text(
        json.dumps(manifest, ensure_ascii=False, sort_keys=True, indent=2) + "\n",
        encoding="utf-8",
    )


def display_path(path: Path) -> Path:
    try:
        return path.relative_to(ROOT)
    except ValueError:
        return path


def build_target(version: str, goos: str, goarch: str, dist_dir: Path) -> Path:
    package_name = f"goflow-agent_{version}_{goos}_{goarch}"
    stage_dir = dist_dir / package_name
    if stage_dir.exists():
        shutil.rmtree(stage_dir)
    (stage_dir / "bin").mkdir(parents=True)

    for name, package in GO_PROJECTS:
        build_go_binary(name, package, version, goos, goarch, stage_dir / "bin")
    copy_common_assets(stage_dir)
    write_install_manifest(stage_dir, version)
    archive = archive_target(stage_dir, dist_dir / package_name, goos)
    print(f"created {display_path(archive)}")
    return archive


def write_checksums(archives: list[Path], dist_dir: Path) -> Path:
    checksum_path = dist_dir / "SHA256SUMS"
    lines = []
    for archive in sorted(archives):
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        lines.append(f"{digest}  {archive.name}")
    checksum_path.write_text("\n".join(lines) + "\n", encoding="utf-8")
    print(f"created {display_path(checksum_path)}")
    return checksum_path


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", default=os.environ.get("GOFLOW_VERSION", "dev"))
    parser.add_argument("--dist", default="dist")
    parser.add_argument("--target", action="append", type=parse_target, help="GOOS/GOARCH target; may be repeated")
    parser.add_argument("--clean", action="store_true", help="remove the dist directory before building")
    args = parser.parse_args()

    dist_dir = (ROOT / args.dist).resolve()
    if args.clean and dist_dir.exists():
        shutil.rmtree(dist_dir)
    dist_dir.mkdir(parents=True, exist_ok=True)

    targets = args.target or DEFAULT_TARGETS
    archives = []
    for goos, goarch in targets:
        archives.append(build_target(args.version, goos, goarch, dist_dir))
    write_checksums(archives, dist_dir)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
