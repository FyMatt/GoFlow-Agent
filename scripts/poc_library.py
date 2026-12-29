#!/usr/bin/env python3
"""SQLite-backed CVE PoC knowledge library with confidence and failure stats."""
from __future__ import annotations

import hashlib
import json
import os
import sqlite3
import sys
from datetime import datetime, timezone
from pathlib import Path


def db_path() -> Path:
    root = Path(os.environ.get("GOFLOW_DATA_ROOT") or Path.cwd())
    path = root / ".goflow" / "poc-library.sqlite3"
    path.parent.mkdir(parents=True, exist_ok=True)
    return path


def connect() -> sqlite3.Connection:
    conn = sqlite3.connect(db_path())
    conn.execute(
        """CREATE TABLE IF NOT EXISTS pocs (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        cve TEXT NOT NULL,
        product TEXT NOT NULL DEFAULT '',
        version TEXT NOT NULL DEFAULT '',
        poc_path TEXT NOT NULL,
        marker TEXT NOT NULL DEFAULT '',
        status TEXT NOT NULL,
        exploit_status TEXT NOT NULL,
        source TEXT NOT NULL DEFAULT '',
        evidence TEXT NOT NULL,
        evidence_sha256 TEXT NOT NULL,
        confidence REAL NOT NULL DEFAULT 0.6,
        success_count INTEGER NOT NULL DEFAULT 0,
        failure_count INTEGER NOT NULL DEFAULT 0,
        failure_reason TEXT NOT NULL DEFAULT '',
        negative_count INTEGER NOT NULL DEFAULT 0,
        last_verified_at TEXT NOT NULL,
        created_at TEXT NOT NULL,
        UNIQUE(cve, poc_path)
        )"""
    )
    # Migrate old schema in place.
    columns = {row[1] for row in conn.execute("PRAGMA table_info(pocs)")}
    for name, ddl in {
        "confidence": "REAL NOT NULL DEFAULT 0.6",
        "success_count": "INTEGER NOT NULL DEFAULT 0",
        "failure_count": "INTEGER NOT NULL DEFAULT 0",
        "failure_reason": "TEXT NOT NULL DEFAULT ''",
        "negative_count": "INTEGER NOT NULL DEFAULT 0",
        "last_verified_at": "TEXT NOT NULL DEFAULT ''",
    }.items():
        if name not in columns:
            conn.execute(f"ALTER TABLE pocs ADD COLUMN {name} {ddl}")
    conn.commit()
    return conn


def confidence_for(payload: dict) -> float:
    if payload.get("confidence") not in (None, ""):
        try:
            return max(0.0, min(1.0, float(payload["confidence"])))
        except (TypeError, ValueError):
            pass
    score = 0.55
    if str(payload.get("marker") or "").strip():
        score += 0.2
    if str(payload.get("exploit_status") or "").lower() == "confirmed":
        score += 0.15
    if len(str(payload.get("evidence") or "")) >= 40:
        score += 0.1
    return round(max(0.0, min(1.0, score)), 4)


def main() -> int:
    payload = json.load(sys.stdin)
    action = str(payload.get("action") or "search").lower()
    conn = connect()
    now = datetime.now(timezone.utc).isoformat()
    try:
        if action == "record":
            if str(payload.get("status", "")).lower() != "confirmed" or str(payload.get("exploit_status", "")).lower() != "confirmed":
                print(json.dumps({"error": "only PoC-confirmed and exploit-confirmed results can be recorded"}))
                return 2
            cve = str(payload.get("cve") or "").upper().strip()
            poc_path = str(payload.get("poc_path") or "").strip()
            evidence = str(payload.get("evidence") or "").strip()
            if not cve or not poc_path or not evidence:
                print(json.dumps({"error": "cve, poc_path and evidence are required"}))
                return 2
            digest = hashlib.sha256(evidence.encode()).hexdigest()
            confidence = confidence_for(payload)
            conn.execute(
                """INSERT INTO pocs(cve, product, version, poc_path, marker, status, exploit_status, source, evidence, evidence_sha256, confidence, success_count, failure_count, failure_reason, last_verified_at, created_at)
                VALUES(?,?,?,?,?,?,?,?,?,?,?,1,0,'',?,?)
                ON CONFLICT(cve, poc_path) DO UPDATE SET
                product=excluded.product, version=excluded.version, marker=excluded.marker,
                status=excluded.status, exploit_status=excluded.exploit_status, source=excluded.source,
                evidence=excluded.evidence, evidence_sha256=excluded.evidence_sha256,
                confidence=excluded.confidence, success_count=pocs.success_count+1,
                last_verified_at=excluded.last_verified_at, created_at=excluded.created_at""",
                (cve, str(payload.get("product") or ""), str(payload.get("version") or ""), poc_path,
                 str(payload.get("marker") or ""), "confirmed", "confirmed", str(payload.get("source") or ""),
                 evidence, digest, confidence, now, now),
            )
            conn.commit()
            print(json.dumps({"tool": "poc_library", "action": "record", "status": "ok", "db": str(db_path()), "cve": cve, "confidence": confidence, "evidence_sha256": digest}))
            return 0

        if action == "failure":
            cve = str(payload.get("cve") or "").upper().strip()
            reason = str(payload.get("failure_reason") or payload.get("evidence") or "not_confirmed").strip()
            if not cve:
                print(json.dumps({"error": "cve is required for failure"}))
                return 2
            conn.execute(
                """INSERT INTO pocs(cve, product, version, poc_path, marker, status, exploit_status, source, evidence, evidence_sha256, confidence, success_count, failure_count, failure_reason, last_verified_at, created_at)
                VALUES(?,?,?,?, '', 'not_confirmed', 'not_confirmed', ?, ?, ?, 0.0, 0, 1, ?, ?, ?)
                ON CONFLICT(cve, poc_path) DO UPDATE SET
                failure_count=pocs.failure_count+1, failure_reason=excluded.failure_reason,
                last_verified_at=excluded.last_verified_at""",
                (cve, str(payload.get("product") or ""), str(payload.get("version") or ""),
                 str(payload.get("poc_path") or "failure-sample"), str(payload.get("source") or ""),
                 reason, hashlib.sha256(reason.encode()).hexdigest(), reason, now, now),
            )
            conn.commit()
            print(json.dumps({"tool": "poc_library", "action": "failure", "status": "ok", "cve": cve, "failure_reason": reason}))
            return 0

        if action == "negative":
            cve = str(payload.get("cve") or "").upper().strip()
            reason = str(payload.get("failure_reason") or payload.get("evidence") or "negative control matched unexpectedly").strip()
            if not cve:
                print(json.dumps({"error": "cve is required for negative"}))
                return 2
            conn.execute(
                """INSERT INTO pocs(cve, product, version, poc_path, marker, status, exploit_status, source, evidence, evidence_sha256, confidence, success_count, failure_count, failure_reason, negative_count, last_verified_at, created_at)
                VALUES(?,?,?,?, '', 'not_confirmed', 'not_confirmed', ?, ?, ?, 0.0, 0, 0, ?, 1, ?, ?)
                ON CONFLICT(cve, poc_path) DO UPDATE SET
                negative_count=pocs.negative_count+1, failure_reason=excluded.failure_reason,
                last_verified_at=excluded.last_verified_at""",
                (cve, str(payload.get("product") or ""), str(payload.get("version") or ""),
                 str(payload.get("poc_path") or "negative-sample"), str(payload.get("source") or ""),
                 reason, hashlib.sha256(reason.encode()).hexdigest(), reason, now, now),
            )
            conn.commit()
            print(json.dumps({"tool": "poc_library", "action": "negative", "status": "ok", "cve": cve, "negative_reason": reason}))
            return 0

        sql = "SELECT cve, product, version, poc_path, marker, status, exploit_status, source, confidence, success_count, failure_count, failure_reason, negative_count, last_verified_at FROM pocs"
        clauses, params = [], []
        if payload.get("cve"):
            clauses.append("cve LIKE ?")
            params.append(f"%{str(payload['cve']).upper()}%")
        if payload.get("product"):
            clauses.append("LOWER(product) LIKE ?")
            params.append(f"%{str(payload['product']).lower()}%")
        if clauses:
            sql += " WHERE " + " AND ".join(clauses)
        sql += " ORDER BY confidence DESC, success_count DESC, last_verified_at DESC LIMIT ?"
        params.append(max(1, min(100, int(payload.get("limit") or 20))))
        rows = conn.execute(sql, params).fetchall()
        keys = ["cve", "product", "version", "poc_path", "marker", "status", "exploit_status", "source", "confidence", "success_count", "failure_count", "failure_reason", "negative_count", "last_verified_at"]
        entries = [dict(zip(keys, row)) for row in rows]
        from datetime import datetime as _dt, timezone as _tz
        ttl_days = int(os.environ.get("GOFLOW_POC_TTL_DAYS", "180") or "180")
        now_dt = _dt.now(_tz.utc)
        for entry in entries:
            try:
                verified = _dt.fromisoformat(str(entry.get("last_verified_at") or "").replace("Z", "+00:00"))
                age = (now_dt - verified).days
                entry["stale"] = age > ttl_days
                entry["age_days"] = age
                entry["effective_confidence"] = round(max(0.0, float(entry.get("confidence") or 0.0) - (0.2 if entry["stale"] else 0.0)), 4)
            except Exception:
                entry["stale"] = True
                entry["age_days"] = None
        stats = conn.execute("SELECT COUNT(*), SUM(success_count), SUM(failure_count), SUM(negative_count), AVG(confidence) FROM pocs").fetchone()
        print(json.dumps({"tool": "poc_library", "action": action, "db": str(db_path()), "count": len(entries), "stats": {"entries": stats[0], "successes": stats[1] or 0, "failures": stats[2] or 0, "negatives": stats[3] or 0, "avg_confidence": round(stats[4] or 0, 4)}, "entries": entries}, ensure_ascii=False))
        return 0
    finally:
        conn.close()


if __name__ == "__main__":
    raise SystemExit(main())
