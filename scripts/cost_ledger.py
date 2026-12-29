#!/usr/bin/env python3
"""Aggregate GoFlow run cost/token usage, including failed/retried runs."""
from __future__ import annotations

import json
import sys
import urllib.request
from pathlib import Path


def get(base: str, path: str) -> dict:
    with urllib.request.urlopen(base + path, timeout=60) as response:
        return json.loads(response.read().decode("utf-8") or "{}")


def main() -> int:
    base = sys.argv[1].rstrip("/") if len(sys.argv) > 1 else "http://127.0.0.1:8080"
    out = Path(sys.argv[2]) if len(sys.argv) > 2 else Path(".goflow/cost-ledger.json")
    runs = get(base, "/api/runs?limit=100").get("runs", [])
    rows = []
    totals = {k: 0 for k in (
        "cost", "gross_prompt_tokens", "net_prompt_tokens", "saved_tokens",
        "cached_tokens", "output_tokens",
    )}
    for summary in runs:
        rid = summary.get("id") or summary.get("run_id")
        if not rid:
            continue
        try:
            run = get(base, f"/api/workflow-runs/{rid}")
        except Exception:
            continue
        row = {
            "run_id": rid,
            "status": run.get("status", ""),
            "cost": float(run.get("budget_estimated_total_cost") or 0),
            "gross_prompt_tokens": int(run.get("budget_gross_prompt_tokens") or 0),
            "net_prompt_tokens": int(run.get("budget_net_prompt_tokens") or 0),
            "saved_tokens": int(run.get("budget_saved_tokens") or 0),
            "cached_tokens": int(run.get("budget_cached_tokens") or 0),
            "output_tokens": int(run.get("budget_output_tokens") or 0),
        }
        rows.append(row)
        for key in totals:
            totals[key] += row[key]
    payload = {"runs": rows, "totals": totals, "run_count": len(rows)}
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8")
    print(json.dumps({"out": str(out), "run_count": len(rows), "totals": totals}, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
