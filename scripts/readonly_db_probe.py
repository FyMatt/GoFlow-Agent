#!/usr/bin/env python3
"""Read-only DB probe for authorized post-exploitation evidence.
Supports SQLite and MySQL (pymysql). Only SELECT/SHOW/DESCRIBE/PRAGMA/EXPLAIN.
"""
import argparse, json, re, sqlite3

WRITE_WORDS = re.compile(r"\b(insert|update|delete|drop|alter|create|replace|grant|revoke|truncate|load_file|outfile)\b", re.I)
SENSITIVE = re.compile(r"(pass|secret|token|key|salt|hash)", re.I)

def redact(value, column):
    if value is None:
        return None
    if SENSITIVE.search(str(column or "")):
        text = str(value)
        return text[:6] + "...[masked]" if len(text) > 6 else "[masked]"
    return value

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--driver", choices=["mysql", "sqlite"], default="mysql")
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=3306)
    ap.add_argument("--user", default="")
    ap.add_argument("--password", default="")
    ap.add_argument("--database", required=True)
    ap.add_argument("--query", required=True)
    ap.add_argument("--max-rows", type=int, default=20)
    ap.add_argument("--timeout", type=float, default=10)
    a = ap.parse_args()
    q = a.query.strip().rstrip(";").strip()
    if not q or WRITE_WORDS.search(q) or ";" in q:
        print(json.dumps({"status": "blocked", "error": "only single read-only statement allowed"}))
        return 2
    if not re.match(r"^(select|show|describe|desc|pragma|explain)\b", q, re.I):
        print(json.dumps({"status": "blocked", "error": "query must start with SELECT/SHOW/DESCRIBE/PRAGMA/EXPLAIN"}))
        return 2
    max_rows = max(1, min(a.max_rows, 50))
    try:
        if a.driver == "sqlite":
            conn = sqlite3.connect(f"file:{a.database}?mode=ro", uri=True, timeout=a.timeout)
            cur = conn.cursor()
        else:
            import pymysql
            conn = pymysql.connect(host=a.host, port=a.port, user=a.user, password=a.password,
                                   database=a.database, connect_timeout=a.timeout,
                                   read_timeout=a.timeout, charset="utf8mb4")
            cur = conn.cursor()
        cur.execute(q)
        columns = [d[0] for d in (cur.description or [])]
        rows = []
        for row in cur.fetchmany(max_rows):
            rows.append([redact(v, columns[i] if i < len(columns) else "") for i, v in enumerate(row)])
        count = None
        if q.lower().startswith("select") and "count(" not in q.lower():
            try:
                cur.execute("SELECT COUNT(*) FROM (" + q + ") AS goflow_count")
                count = int(cur.fetchone()[0])
            except Exception:
                count = None
        print(json.dumps({"status": "ok", "columns": columns, "row_count": count,
                          "returned": len(rows), "rows": rows, "masked": True}, ensure_ascii=False))
        return 0
    except Exception as e:
        print(json.dumps({"status": "error", "error": str(e)}, ensure_ascii=False))
        return 1

if __name__ == "__main__":
    raise SystemExit(main())
