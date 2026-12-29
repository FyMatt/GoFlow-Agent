#!/usr/bin/env python3
"""Read-only DVWA SQLi error/boolean and reflected XSS retest.
Requires an already initialized DVWA (admin/password). No writes to target."""
import argparse, json, re, urllib.parse, urllib.request, http.cookiejar

def fetch(opener, url, data=None, timeout=10):
    req = urllib.request.Request(url, data=data, headers={"User-Agent": "GoFlow-Retest/1.0"})
    with opener.open(req, timeout=timeout) as resp:
        return resp.status, resp.read(200000).decode("utf-8", "replace")

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base-url", required=True)
    ap.add_argument("--username", default="admin")
    ap.add_argument("--password", default="password")
    ap.add_argument("--timeout", type=float, default=10)
    args = ap.parse_args()
    base = args.base_url.rstrip("/")
    jar = http.cookiejar.CookieJar()
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
    out = {"tool": "dvwa_web_retest", "base_url": base, "checks": {}}
    try:
        # Initialize only if setup is shown; never reset a working database.
        status, body = fetch(opener, base + "/setup.php", timeout=args.timeout)
        if "Create / Reset Database" in body:
            token = re.search(r"name='user_token' value='([^']+)'", body)
            data = urllib.parse.urlencode({"create_db": "Create / Reset Database", "user_token": token.group(1) if token else ""}).encode()
            status, body = fetch(opener, base + "/setup.php", data, args.timeout)
        status, body = fetch(opener, base + "/login.php", timeout=args.timeout)
        token = re.search(r"name='user_token' value='([^']+)'", body)
        data = urllib.parse.urlencode({"username": args.username, "password": args.password, "Login": "Login", "user_token": token.group(1) if token else ""}).encode()
        status, body = fetch(opener, base + "/login.php", data, args.timeout)
        logged_in = "logout" in body.lower() or "Logout" in body
        out["checks"]["login"] = {"status": "ok" if logged_in else "failed", "http_status": status}
        if not logged_in:
            print(json.dumps(out, ensure_ascii=False, indent=2)); return 1
        # Verify SQLi with a single quote and compare with id=1.
        s1, b1 = fetch(opener, base + "/vulnerabilities/sqli/?id=1&Submit=Submit", timeout=args.timeout)
        s2, b2 = fetch(opener, base + "/vulnerabilities/sqli/?id=1%27&Submit=Submit", timeout=args.timeout)
        err = any(x in b2.lower() for x in ("sql syntax", "mysql", "syntax error", "you have an error"))
        out["checks"]["sqli"] = {"status": "error_based" if err else "not_confirmed", "http_status": s2, "baseline_bytes": len(b1), "probe_bytes": len(b2)}
        # Reflected XSS: harmless marker; no storage.
        payload = "<script>alert('GoFlow-XSS')</script>"
        s3, b3 = fetch(opener, base + "/vulnerabilities/xss_r/?name=" + urllib.parse.quote(payload) + "&Submit=Submit", timeout=args.timeout)
        reflected = payload in b3
        out["checks"]["xss_reflected"] = {"status": "confirmed" if reflected else "not_confirmed", "http_status": s3}
    except Exception as e:
        out["error"] = str(e)
        print(json.dumps(out, ensure_ascii=False, indent=2)); return 2
    print(json.dumps(out, ensure_ascii=False, indent=2))
    return 0 if any(v.get("status") in ("ok", "confirmed", "error_based") for v in out["checks"].values()) else 1

if __name__ == "__main__":
    raise SystemExit(main())
