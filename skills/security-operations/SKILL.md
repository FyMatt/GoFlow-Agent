---
name: security-operations
description: 日志审计、规则检测、威胁告警与事件溯源的只读优先流程，写文件仅用于报告交付。
version: 1.0.0
author: GoFlow
max_iterations: 10
tools:
  - name: external_tools/context_compress
    required: false
  - name: external_tools/render_report_docx
    required: false
  - name: log_audit_tools/audit_list_sources
  - name: log_audit_tools/audit_read_log
  - name: log_audit_tools/audit_query_events
  - name: log_audit_tools/audit_list_rules
  - name: log_audit_tools/audit_match_rules
  - name: log_audit_tools/audit_analyze_behavior
  - name: log_audit_tools/audit_emit_alert
  - name: log_audit_tools/audit_list_alerts
  - name: file_tools/read_file
  - name: file_tools/write_file
  - name: ssh_tools/ssh_run_command
  - name: host_tools/read_log_tail
  - name: host_tools/host_facts
---

# 安全运维（日志审计 / 告警 / 溯源）

## 使用顺序

1. 用 `log_audit_tools/audit_list_sources` 盘点日志与事件通道；
2. 用 `read_log_tail` 或 `query_windows_events` 取样本；
3. 用 `match_log_rules` 执行调用方给出的正则规则，记录规则名、严重度、行号与原文；
4. 对确认的命中项用 `emit_alert` 发出告警，记录 `alert_id` 与 `email` 投递状态（未配置 SMTP 时如实写 `not_configured`）；
5. 用日志、告警与事件构建时间线并提取 IOC，写入 `docs/secops-trace.md`；
6. 最终报告写入 `docs/secops-report.md`。

## 约束

- 只读取工作区内日志；不得读取凭据、私钥或无关用户数据。
- 每条结论必须引用真实的日志行号或告警 ID；无法确认的项明确标注。
- 写文件前先 `read_file` 判断是否存在：不存在直接 `write_file` 新建；存在则用读到的 sha256 作为 `expected_sha256` 覆盖。
- 不得编造事件、投递状态或 IOC。
