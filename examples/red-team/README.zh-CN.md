# 红队 PoC 与复测流程（中文）

本目录提供只读、可复测的最小 PoC 脚本，仅用于已授权靶场。

## 复测流程

1. 确认目标在授权范围内；
2. 先做 nmap / nuclei / HTTP 指纹侦察；
3. 用 `cve_lookup` 将产品版本映射到 CVE 模板；
4. 用对应 PoC 独立复现，不把扫描器命中当作唯一证据；
5. 保存 stdout JSON、请求/响应摘要与时间；
6. 报告区分：已确认 / 疑似 / 未命中 / 工具失败；
7. 只读或无害验证，不删除、不持久化、不横向移动。

## 脚本

- `pocs/cve_2021_41773_retest.py`：Apache 2.4.49 路径穿越只读复测；
- `pocs/cve_2017_12615_retest.py`：Tomcat 8.5.19 PUT JSP 复测（仅授权靶场）
- `pocs/dvwa_web_retest.py`：DVWA 登录后 SQLi/XSS 只读复测。

## 运行

```powershell
python examples/red-team/pocs/cve_2021_41773_retest.py --base-url http://192.168.253.142:8081
python examples/red-team/pocs/dvwa_web_retest.py --base-url http://192.168.253.142:8083
```

退出码：0=验证通过，1=未通过/未确认，2=参数或连接错误。输出 JSON 便于 GoFlow 与人工复测。
