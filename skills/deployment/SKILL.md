---
name: deployment
description: 将已授权工作区部署到目标主机，执行容器启动、health check、证据写入和失败回滚。
version: 1.0.0
author: GoFlow
tools:
  - name: external_tools/deploy_container
  - name: file_tools/write_file
  - name: file_tools/read_file
  - name: file_tools/list_tree
  - name: command_tools/run_command
  - name: ssh_tools/ssh_exec_direct
  - name: ssh_tools/ssh_upload
params:
  - name: request
    type: string
    description: 部署目标、主机、端口、镜像和目录。
    required: true
activation:
  keywords: ["部署", "deploy", "发布", "容器部署"]
mode: fix
output_kind: evidence
---
执行要求：优先使用 ssh_tools/ssh_upload 上传工作区，使用 ssh_tools/ssh_exec_direct 执行 docker compose/systemd/health check；也可使用 deploy_container。记录 host、container、port、health、URL 和原始失败日志；失败不得写成成功；写 docs/deploy-evidence.md 并读回。不要声称缺少 SSH 工具，因为本技能已声明 ssh_exec_direct 与 ssh_upload。
