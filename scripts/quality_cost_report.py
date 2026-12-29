#!/usr/bin/env python3
"""Report GoFlow run quality score vs recorded cost, to expose cost/quality ratio."""
import argparse, json, urllib.request

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base-url", default="http://127.0.0.1:8080")
    ap.add_argument("--limit", type=int, default=100)
    ap.add_argument("--min-score", type=float, default=0)
    args = ap.parse_args()
    url = args.base_url.rstrip("/") + "/api/runs?limit=" + str(args.limit)
    data = json.loads(urllib.request.urlopen(url, timeout=30).read().decode())
    rows = data.get("runs") or data.get("items") or []
    out = []
    for run in rows:
        q = run.get("quality") or {}
        try: score = float(q.get("score") or 0)
        except (TypeError, ValueError): score = 0
        cost = float(run.get("estimated_cost") or 0)
        if score < args.min_score or cost <= 0: continue
        out.append({"run_id": run.get("id"), "type": run.get("type"), "status": run.get("status"),
                    "title": run.get("title"), "quality_score": score, "cost_cny": round(cost, 4),
                    "score_per_cny": round(score / cost, 2) if cost else None,
                    "duration_ms": run.get("duration_ms")})
    out.sort(key=lambda r: (r["quality_score"], r["score_per_cny"] or 0), reverse=True)
    print(json.dumps({"count": len(out), "runs": out}, ensure_ascii=False, indent=2))

if __name__ == "__main__":
    main()
