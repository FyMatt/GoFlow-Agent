#!/usr/bin/env python3
"""Authorized CAPTCHA analysis: text OCR (optional) and slider gap estimation."""
from __future__ import annotations

import json
import sys
from pathlib import Path

try:
    import cv2
except Exception as exc:  # pragma: no cover
    print(json.dumps({"error": f"opencv unavailable: {exc}"})); raise SystemExit(2)


def text_ocr(path: Path) -> dict:
    try:
        import pytesseract
    except Exception:
        return {"type": "text", "status": "needs_ocr_engine", "engine": "tesseract/pytesseract", "hint": "install tesseract + pytesseract or use an OCR API"}
    image = cv2.imread(str(path))
    if image is None:
        return {"type": "text", "status": "error", "error": "image_decode_failed"}
    gray = cv2.cvtColor(image, cv2.COLOR_BGR2GRAY)
    gray = cv2.resize(gray, None, fx=2.0, fy=2.0, interpolation=cv2.INTER_CUBIC)
    _, thresh = cv2.threshold(gray, 0, 255, cv2.THRESH_BINARY + cv2.THRESH_OTSU)
    text = pytesseract.image_to_string(thresh, config="--psm 7").strip()
    return {"type": "text", "status": "ok", "text": text, "engine": "pytesseract"}


def slider_analysis(path: Path) -> dict:
    image = cv2.imread(str(path))
    if image is None:
        return {"type": "slider", "status": "error", "error": "image_decode_failed"}
    gray = cv2.cvtColor(image, cv2.COLOR_BGR2GRAY)
    edges = cv2.Canny(gray, 60, 180)
    contours, _ = cv2.findContours(edges, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    candidates = []
    h, w = gray.shape[:2]
    for contour in contours:
        x, y, cw, ch = cv2.boundingRect(contour)
        if 12 <= cw <= max(20, w // 2) and 12 <= ch <= max(20, h // 2):
            candidates.append({"x": x, "y": y, "w": cw, "h": ch, "area": cw * ch})
    candidates.sort(key=lambda item: item["x"])
    if not candidates:
        return {"type": "slider", "status": "analyze_only", "offset": None, "confidence": 0.0}
    # The slider gap is usually the right-most significant contour after the piece.
    gap = candidates[-1]
    return {"type": "slider", "status": "analyze_only", "offset": gap["x"], "gap": gap, "candidates": candidates[-5:], "confidence": 0.35}


def main() -> int:
    payload = json.load(sys.stdin)
    path = Path(str(payload.get("path") or ""))
    if not path.exists():
        print(json.dumps({"error": "image path not found"})); return 2
    kind = str(payload.get("type") or "auto").lower()
    if kind == "auto":
        text = text_ocr(path)
        kind = "text" if text.get("status") == "ok" else "slider"
    result = text_ocr(path) if kind == "text" else slider_analysis(path)
    result["path"] = str(path)
    result["note"] = "Authorized CAPTCHA analysis only; browser drag/submit must be implemented by an adaptive script."
    print(json.dumps(result, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
