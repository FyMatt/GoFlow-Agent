# 红队 PoC 与复测流程

本目录提供**只读、可复测**的最小 PoC 脚本。脚本只用于已授权靶场，禁止对真实业务目标直接运行。

## 复测流程

1. 确认目标在授权范围：`--base-url` 必须是靶场/授权主机；
2. 先运行侦察：nmap、nuclei、HTTP fingerprint；
3. 用 `cve_lookup` 把产品和版本映射到 CVE template IDs；
4. 用本目录对应 PoC 做独立复现，不依赖扫描器命中作为唯一证据；
5. 保存 stdout JSON、请求/响应摘要、时间；失败也要记录；
6. 在报告中区分：已确认 / 疑似 / 未命中 / 工具失败；
7. 只做只读或无害写入，不删除、不持久化、不横向移动。

## 脚本

- `pocs/cve_2021_41773_retest.py`：Apache 2.4.49 路径穿越，读取 `/etc/passwd` 头部判断。
- `pocs/cve_2017_12615_retest.py`：Tomcat 8.5.19 PUT JSP 复测（仅授权靶场）
- `pocs/dvwa_web_retest.py`：DVWA 登录后 SQLi 错误/布尔检测、XSS 反射检测；只读，不写入。

## 运行示例

```powershell
python examples/red-team/pocs/cve_2021_41773_retest.py --base-url http://192.168.253.142:8081
python examples/red-team/pocs/dvwa_web_retest.py --base-url http://192.168.253.142:8083
```

脚本退出码：0=验证通过，1=未通过/未确认，2=参数或连接错误。输出 JSON 便于 GoFlow 和人工复测。
