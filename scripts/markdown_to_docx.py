#!/usr/bin/env python3
"""Deterministic Markdown -> styled DOCX for GoFlow deliverables."""
from __future__ import annotations

import re
import sys
from pathlib import Path

from docx import Document
from docx.enum.table import WD_TABLE_ALIGNMENT
from docx.enum.text import WD_ALIGN_PARAGRAPH, WD_BREAK
from docx.oxml import OxmlElement
from docx.oxml.ns import qn
from docx.shared import Cm, Pt, RGBColor

NAVY = "0F2A4A"
FONT = "Microsoft YaHei"
MONO = "Consolas"


def east(run, font=FONT):
    run.font.name = font
    run._element.get_or_add_rPr().rFonts.set(qn("w:eastAsia"), font)


def shade(par, fill="F4F7FB"):
    p_pr = par._p.get_or_add_pPr()
    shd = OxmlElement("w:shd")
    shd.set(qn("w:val"), "clear")
    shd.set(qn("w:fill"), fill)
    p_pr.append(shd)


def shade_cell(cell, fill):
    tc_pr = cell._tc.get_or_add_tcPr()
    shd = OxmlElement("w:shd")
    shd.set(qn("w:val"), "clear")
    shd.set(qn("w:fill"), fill)
    tc_pr.append(shd)


def add_table(doc, rows):
    if not rows:
        return
    width = max(len(r) for r in rows)
    table = doc.add_table(rows=1, cols=width)
    table.style = "Table Grid"
    table.alignment = WD_TABLE_ALIGNMENT.CENTER
    for i in range(width):
        cell = table.rows[0].cells[i]
        cell.text = rows[0][i] if i < len(rows[0]) else ""
        shade_cell(cell, NAVY)
        for p in cell.paragraphs:
            for r in p.runs:
                r.bold = True
                r.font.size = Pt(9)
                r.font.color.rgb = RGBColor.from_string("FFFFFF")
                east(r)
    for row in rows[1:]:
        cells = table.add_row().cells
        for i in range(width):
            cells[i].text = row[i] if i < len(row) else ""
            for p in cells[i].paragraphs:
                p.paragraph_format.space_after = Pt(0)
                for r in p.runs:
                    r.font.size = Pt(9)
                    east(r)
    doc.add_paragraph().paragraph_format.space_after = Pt(0)


def add_toc_field(doc):
    par = doc.add_paragraph()
    run = par.add_run()
    fld = OxmlElement("w:fldSimple")
    fld.set(qn("w:instr"), 'TOC \\o "1-2" \\h \\z \\u')
    r = OxmlElement("w:r")
    t = OxmlElement("w:t")
    t.text = "右键更新目录"
    r.append(t)
    fld.append(r)
    run._r.addnext(fld)


def parse_table(lines, i):
    rows = []
    while i < len(lines) and lines[i].strip().startswith("|"):
        raw = lines[i].strip().strip("|")
        cells = [c.strip() for c in raw.split("|")]
        if not all(re.fullmatch(r":?-{3,}:?", c) for c in cells if c):
            rows.append(cells)
        i += 1
    return rows, i


def build(src: Path, out: Path, title: str | None, subtitle: str | None):
    text = src.read_text(encoding="utf-8")
    lines = text.splitlines()
    doc = Document()
    section = doc.sections[0]
    section.page_width, section.page_height = Cm(21), Cm(29.7)
    section.top_margin = Cm(1.9); section.bottom_margin = Cm(1.7)
    section.left_margin = Cm(2.1); section.right_margin = Cm(1.9)
    header = section.header.paragraphs[0]
    header.text = title or src.stem
    header.alignment = WD_ALIGN_PARAGRAPH.RIGHT
    for r in header.runs:
        r.font.size = Pt(8.5); r.font.color.rgb = RGBColor.from_string("64748B"); east(r)
    footer = section.footer.paragraphs[0]
    footer.alignment = WD_ALIGN_PARAGRAPH.CENTER
    footer.add_run("第 ").font.size = Pt(8.5)
    fld = OxmlElement("w:fldSimple"); fld.set(qn("w:instr"), "PAGE")
    r = OxmlElement("w:r"); t = OxmlElement("w:t"); t.text = "1"; r.append(t); fld.append(r)
    footer._p.append(fld)
    footer.add_run(" 页").font.size = Pt(8.5)

    styles = doc.styles
    normal = styles["Normal"]
    normal.font.name = FONT; normal.font.size = Pt(10.5)
    normal.paragraph_format.line_spacing = 1.4; normal.paragraph_format.space_after = Pt(5)
    normal.element.rPr.rFonts.set(qn("w:eastAsia"), FONT)
    for name, size in [("Heading 1", 15), ("Heading 2", 12.5), ("Heading 3", 11)]:
        st = styles[name]; st.font.name = FONT; st.font.size = Pt(size)
        st.font.bold = True; st.font.color.rgb = RGBColor.from_string(NAVY)
        st.paragraph_format.keep_with_next = True

    title_text = title or (lines[0].lstrip("# ").strip() if lines and lines[0].startswith("#") else src.stem)
    par = doc.add_paragraph(); par.paragraph_format.space_before = Pt(120)
    run = par.add_run(title_text); run.bold = True; run.font.size = Pt(30)
    run.font.color.rgb = RGBColor.from_string(NAVY); east(run)
    if subtitle:
        p2 = doc.add_paragraph(); r2 = p2.add_run(subtitle)
        r2.font.size = Pt(13); r2.font.color.rgb = RGBColor.from_string("4B647D"); east(r2)
    doc.add_paragraph().add_run().add_break(WD_BREAK.PAGE)

    h = doc.add_paragraph(); rh = h.add_run("目录"); rh.bold = True; rh.font.size = Pt(19)
    rh.font.color.rgb = RGBColor.from_string(NAVY); east(rh)
    add_toc_field(doc)
    doc.add_paragraph().add_run().add_break(WD_BREAK.PAGE)

    in_code = False
    code_buf = []
    i = 0
    while i < len(lines):
        line = lines[i]
        stripped = line.strip()
        if stripped.startswith("```"):
            if in_code:
                for code_line in code_buf:
                    p = doc.add_paragraph(); p.paragraph_format.space_after = Pt(0); p.paragraph_format.line_spacing = 1.0
                    rr = p.add_run(code_line if code_line else " "); rr.font.name = MONO; rr.font.size = Pt(8)
                    shade(p)
                code_buf = []; in_code = False
            else:
                in_code = True
            i += 1; continue
        if in_code:
            code_buf.append(line); i += 1; continue
        if stripped.startswith("|") and "---" not in stripped:
            rows, i = parse_table(lines, i)
            add_table(doc, rows); continue
        if stripped.startswith("#"):
            level = len(stripped) - len(stripped.lstrip("#"))
            heading = stripped.lstrip("#").strip()
            if heading:
                doc.add_heading(heading, level=min(3, max(1, level)))
            i += 1; continue
        if stripped.startswith(("- ", "* ")):
            p = doc.add_paragraph(style="List Bullet")
            run = p.add_run(stripped[2:]); run.font.size = Pt(10.5); east(run)
            i += 1; continue
        if stripped:
            p = doc.add_paragraph(); run = p.add_run(stripped)
            run.font.size = Pt(10.5); east(run)
        i += 1
    out.parent.mkdir(parents=True, exist_ok=True)
    try:
        settings = doc.settings.element
        update = OxmlElement("w:updateFields")
        update.set(qn("w:val"), "true")
        settings.append(update)
    except Exception:
        pass
    doc.save(str(out))
    print(f"wrote {out} bytes={out.stat().st_size}")


if __name__ == "__main__":
    if len(sys.argv) < 3:
        print("usage: markdown_to_docx.py input.md output.docx [title] [subtitle]")
        raise SystemExit(2)
    build(Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3] if len(sys.argv) > 3 else None, sys.argv[4] if len(sys.argv) > 4 else None)
