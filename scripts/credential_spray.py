#!/usr/bin/env python3
"""Authorized, rate-limited HTTP credential sprayer for weak-password validation."""
from __future__ import annotations

import json
import random
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

DEFAULT_USERS = ["admin", "administrator", "test", "guest", "user"]
DEFAULT_PASSWORDS = ["admin", "admin123", "password", "123456", "12345678", "root", "test", "guest"]
USER_AGENTS = [
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36",
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/17.0 Safari/605.1.15",
    "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/124.0 Safari/537.36",
]


def main() -> int:
    payload = json.load(sys.stdin)
    url = str(payload.get("url") or "").strip()
    if not url.startswith(("http://", "https://")):
        print(json.dumps({"error": "url must be http(s)"})); return 2
    if not payload.get("authorized_scope"):
        print(json.dumps({"error": "authorized_scope must be true"})); return 2
    host = urllib.parse.urlsplit(url).hostname or ""
    allowed = [str(x).split(":")[0].lower() for x in payload.get("allowed_hosts") or []]
    if host.lower() not in allowed:
        print(json.dumps({"error": f"host {host} is not in allowed_hosts"})); return 2
    method = str(payload.get("method") or "POST").upper()
    user_field = str(payload.get("username_field") or "username")
    pass_field = str(payload.get("password_field") or "password")
    users = [str(x) for x in (payload.get("usernames") or DEFAULT_USERS)][:10]
    passwords = [str(x) for x in (payload.get("passwords") or DEFAULT_PASSWORDS)][:20]
    max_attempts = max(1, min(40, int(payload.get("max_attempts") or 20)))
    delay_ms = max(150, min(5000, int(payload.get("delay_ms") or 800)))
    success_text = str(payload.get("success_contains") or "").lower()
    failure_text = str(payload.get("failure_contains") or "").lower()
    lockout_text = str(payload.get("lockout_contains") or "locked").lower()
    attempts = 0
    success = None
    lockout = False
    observations = []
    for user in users:
        for password in passwords:
            if attempts >= max_attempts or success or lockout:
                break
            attempts += 1
            data = {user_field: user, pass_field: password}
            try:
                if method == "GET":
                    target = url + (("&" if "?" in url else "?") + urllib.parse.urlencode(data))
                    req = urllib.request.Request(target, headers={"User-Agent": random.choice(USER_AGENTS)})
                else:
                    req = urllib.request.Request(
                        url,
                        data=urllib.parse.urlencode(data).encode(),
                        headers={"Content-Type": "application/x-www-form-urlencoded", "User-Agent": random.choice(USER_AGENTS)},
                        method="POST",
                    )
                with urllib.request.urlopen(req, timeout=10) as response:
                    body = response.read(8000).decode("utf-8", errors="replace")
                    status = response.status
            except urllib.error.HTTPError as exc:
                body = exc.read(8000).decode("utf-8", errors="replace")
                status = exc.code
            except Exception as exc:
                observations.append({"username": user, "status": 0, "error": str(exc)[:160]})
                time.sleep((delay_ms + random.randint(0, 250)) / 1000)
                continue
            low = body.lower()
            if lockout_text and lockout_text in low:
                lockout = True
                observations.append({"username": user, "status": status, "result": "lockout_detected"})
                break
            matched = (success_text and success_text in low) or (not success_text and status in (200, 302, 303))
            failed = bool(failure_text and failure_text in low)
            if matched and not failed:
                success = {"username": user, "password": password, "status": status}
                break
            observations.append({"username": user, "status": status, "result": "failed"})
            time.sleep((delay_ms + random.randint(0, 250)) / 1000)
    print(json.dumps({
        "tool": "credential_spray",
        "url": url,
        "attempts": attempts,
        "max_attempts": max_attempts,
        "success": success,
        "lockout_detected": lockout,
        "observations": observations[-10:],
        "note": "Authorized weak-credential validation only; stop on lockout and keep attempts low.",
    }, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
