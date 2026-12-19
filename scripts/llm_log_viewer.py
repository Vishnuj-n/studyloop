#!/usr/bin/env python3
"""Generate an interactive HTML viewer for StudyLoop LLM prompt logs.

Reads both:
  - <repo>/dev_data/logs/llm_prompt.log
  - %APPDATA%/Studyloop/logs/llm_prompt.log

Usage:
  python scripts/llm_log_viewer.py
  python scripts/llm_log_viewer.py --out dev_data/llm_log_viewer.html --open
  python scripts/llm_log_viewer.py --dev-log path/to/dev.log --appdata-log path/to/app.log
"""

from __future__ import annotations

import argparse
import json
import os
import re
import webbrowser
from datetime import datetime
from pathlib import Path
from typing import Any

PROMPT_BLOCK_RE = re.compile(
    r"--- PROMPT @ (?P<ts>[^\[]+?)\s*\[(?P<meta>[^\]]+)\]\s*---\r?\n(?P<body>.*?)\r?\n--- END PROMPT ---",
    re.DOTALL,
)
META_KV_RE = re.compile(r"([a-zA-Z0-9_]+):\s*([^|]+)")
PAGE_TAG_RE = re.compile(r"\[Page\s+(\d+)\]")
TOPIC_RE = re.compile(r"(?:Topic(?: Title)?|Chapter)\s*:\s*([^\r\n]{1,120})", re.IGNORECASE)


def detect_category(body: str) -> str:
    head = body[:600].lower()
    if "flashcard" in head and ("fsrs" in head or "spaced repetition" in head or "card" in head):
        return "Flashcards"
    if "high-yield academic study notes" in head or "structured study note" in head:
        return "Study Notes"
    if "multiple-choice" in head or "mcq" in head or "generate a quiz" in head or "quiz question" in head:
        return "Quiz"
    if "short-answer" in head or "examiner" in head or "oral exam" in head or "spoken explanation" in head:
        return "Examiner"
    if "socratic" in head:
        return "Socratic"
    if "diagnostic" in head or "sub_concepts" in head:
        return "Diagnostic"
    if "feynman" in head or "reflection" in head:
        return "Reflection"
    if "audio overview" in head or "podcast" in head:
        return "Audio Overview"
    return "Other"


def parse_meta(meta_str: str) -> dict[str, Any]:
    out: dict[str, Any] = {
        "model": "unknown",
        "max_input": 0,
        "est_tokens": 0,
        "chars": 0,
    }
    for key, val in META_KV_RE.findall(meta_str):
        k = key.strip().lower()
        v = val.strip()
        if k == "model":
            out["model"] = v
        elif k in ("max_input", "est_tokens", "chars"):
            try:
                out[k] = int(v)
            except ValueError:
                out[k] = 0
    return out


OUTCOME_LINE_RE = re.compile(
    r"(?P<tag>fsrs_cards_outcome|fsrs_cleanup_outcome|card_review_outcome)\s+(?P<kv>[^\r\n]+)"
)
KV_RE = re.compile(r"([a-zA-Z0-9_]+)=([^\s]+)")


def parse_outcome_entries(log_dir: Path, source_label: str) -> list[dict[str, Any]]:
    """Parse structured outcome lines emitted by Go backend into viewer entries with anomaly flags.
    # ponytail: parses existing text logs in-place; switch to JSONL only if regex parsing breaks.
    """
    entries: list[dict[str, Any]] = []
    if not log_dir.exists():
        return entries
    for log_file in sorted(log_dir.glob("*.log")):
        text = log_file.read_text(encoding="utf-8", errors="replace")
        for idx, m in enumerate(OUTCOME_LINE_RE.finditer(text)):
            tag = m.group("tag")
            kv = dict(KV_RE.findall(m.group("kv")))
            anomaly = ""
            if tag == "fsrs_cards_outcome":
                gen = int(kv.get("generated", "0") or 0)
                ins = int(kv.get("inserted", "0") or 0)
                reu = int(kv.get("reused", "0") or 0)
                if gen > 0 and ins == 0 and reu == 0:
                    anomaly = f"TOKEN WASTE: generated={gen} inserted=0 reused=0"
            elif tag == "fsrs_cleanup_outcome":
                deleted = int(kv.get("deleted", "0") or 0)
                remaining = int(kv.get("remaining_in_topic", "0") or 0)
                if deleted > 0 and remaining == 0 and kv.get("pages", "") not in ("", "0-0"):
                    anomaly = f"CHECK OVER-DELETION: deleted={deleted} remaining_in_topic=0"
            elif tag == "card_review_outcome":
                if kv.get("rating") == "1" and kv.get("kept_pending", "").lower() == "false":
                    anomaly = "DROPPED LAPSE: rating=Again kept_pending=false"
            entries.append(
                {
                    "id": f"{source_label}-outcome-{log_file.name}-{idx}",
                    "source": source_label,
                    "ts": "",
                    "date": "",
                    "model": "outcome",
                    "max_input": 0,
                    "est_tokens": 0,
                    "chars": 0,
                    "category": f"Outcome:{tag}",
                    "topic": kv.get("topicID", "") or kv.get("taskID", ""),
                    "page_range": f"p.{kv['pages']}" if kv.get("pages") else "",
                    "page_count": 0,
                    "anomaly": anomaly,
                    "body": m.group(0),
                }
            )
    return entries


def parse_log_file(path: Path, source_label: str) -> list[dict[str, Any]]:
    if not path.exists():
        return []
    text = path.read_text(encoding="utf-8", errors="replace")
    entries: list[dict[str, Any]] = []
    for idx, match in enumerate(PROMPT_BLOCK_RE.finditer(text)):
        ts = match.group("ts").strip()
        meta = parse_meta(match.group("meta"))
        body = match.group("body")
        pages = sorted({int(p) for p in PAGE_TAG_RE.findall(body)})
        topic_m = TOPIC_RE.search(body)
        topic = topic_m.group(1).strip() if topic_m else ""
        if pages:
            page_range = f"p.{pages[0]}–{pages[-1]}" if pages[0] != pages[-1] else f"p.{pages[0]}"
        else:
            page_range = ""
        entries.append(
            {
                "id": f"{source_label}-{idx}",
                "source": source_label,
                "ts": ts,
                "date": ts[:10],
                "model": meta["model"],
                "max_input": meta["max_input"],
                "est_tokens": meta["est_tokens"],
                "chars": meta["chars"] or len(body),
                "category": detect_category(body),
                "topic": topic,
                "page_range": page_range,
                "page_count": len(pages),
                "body": body,
            }
        )
    return entries


HTML_TEMPLATE = """<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>StudyLoop LLM Prompt Log Viewer</title>
<style>
  :root {
    --bg: #0f172a;
    --panel: #111827;
    --card: #1e293b;
    --border: #334155;
    --text: #e2e8f0;
    --muted: #94a3b8;
    --accent: #38bdf8;
    --appdata: #a78bfa;
    --devdata: #34d399;
    --warn: #fbbf24;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    font-family: ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, sans-serif;
    background: var(--bg);
    color: var(--text);
  }
  header {
    padding: 18px 24px;
    border-bottom: 1px solid var(--border);
    background: var(--panel);
    position: sticky;
    top: 0;
    z-index: 20;
  }
  h1 { margin: 0 0 6px; font-size: 18px; font-weight: 700; }
  .subtitle { color: var(--muted); font-size: 12px; }
  .stats {
    display: flex;
    flex-wrap: wrap;
    gap: 10px;
    margin-top: 12px;
  }
  .stat {
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 8px 12px;
    font-size: 12px;
  }
  .stat b { color: var(--accent); font-size: 14px; display: block; }
  .controls {
    display: grid;
    grid-template-columns: 2fr repeat(5, 1fr);
    gap: 10px;
    margin-top: 14px;
  }
  @media (max-width: 1000px) {
    .controls { grid-template-columns: repeat(2, 1fr); }
  }
  input, select, button {
    background: var(--card);
    color: var(--text);
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 8px 10px;
    font-size: 13px;
  }
  input:focus, select:focus { outline: 1px solid var(--accent); }
  button { cursor: pointer; }
  button:hover { border-color: var(--accent); }
  main { padding: 18px 24px 40px; max-width: 1400px; margin: 0 auto; }
  .toolbar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-bottom: 12px;
    font-size: 13px;
    color: var(--muted);
  }
  .entry {
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 10px;
    margin-bottom: 10px;
    overflow: hidden;
  }
  .entry-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding: 10px 14px;
    cursor: pointer;
    user-select: none;
  }
  .entry-head:hover { background: rgba(56, 189, 248, 0.06); }
  .badge {
    font-size: 11px;
    font-weight: 600;
    padding: 2px 8px;
    border-radius: 999px;
    border: 1px solid transparent;
  }
  .badge-appdata { background: rgba(167, 139, 250, 0.16); color: var(--appdata); border-color: rgba(167, 139, 250, 0.35); }
  .badge-devdata { background: rgba(52, 211, 153, 0.16); color: var(--devdata); border-color: rgba(52, 211, 153, 0.35); }
  .badge-cat { background: rgba(56, 189, 248, 0.14); color: var(--accent); border-color: rgba(56, 189, 248, 0.3); }
  .badge-page { background: rgba(251, 191, 36, 0.14); color: var(--warn); border-color: rgba(251, 191, 36, 0.3); }
  .badge-anomaly { background: rgba(239, 68, 68, 0.18); color: #fca5a5; border-color: rgba(239, 68, 68, 0.55); }
  .entry.anomaly { border-color: rgba(239, 68, 68, 0.65); }
  .ts { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; color: var(--text); }
  .meta-right { margin-left: auto; font-size: 12px; color: var(--muted); font-family: ui-monospace, monospace; }
  .topic-line { width: 100%; font-size: 12px; color: var(--muted); margin-top: 2px; }
  .entry-body {
    display: none;
    border-top: 1px solid var(--border);
    padding: 12px 14px;
    background: #0b1120;
  }
  .entry.open .entry-body { display: block; }
  .body-actions { display: flex; justify-content: flex-end; gap: 8px; margin-bottom: 8px; }
  pre {
    margin: 0;
    white-space: pre-wrap;
    word-break: break-word;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 12px;
    line-height: 1.5;
    max-height: 520px;
    overflow: auto;
    color: #cbd5e1;
  }
  .pagination {
    display: flex;
    gap: 8px;
    justify-content: center;
    align-items: center;
    margin-top: 18px;
  }
</style>
</head>
<body>
<header>
  <h1>StudyLoop LLM Prompt Log Viewer</h1>
  <div class="subtitle">Generated __GENERATED_AT__ · Sources: __SOURCES_LABEL__</div>
  <div class="stats" id="stats"></div>
  <div class="controls">
    <input id="q" type="search" placeholder="Search prompt text, topic, model, page..." />
    <select id="sourceFilter">
      <option value="">All sources</option>
    </select>
    <select id="catFilter">
      <option value="">All categories</option>
    </select>
    <select id="modelFilter">
      <option value="">All models</option>
    </select>
    <select id="dateFilter">
      <option value="">All dates</option>
    </select>
    <select id="sortBy">
      <option value="ts_desc">Newest first</option>
      <option value="ts_asc">Oldest first</option>
      <option value="tokens_desc">Most tokens</option>
      <option value="chars_desc">Longest prompt</option>
      <option value="cat_asc">Category A–Z</option>
    </select>
  </div>
</header>
<main>
  <div class="toolbar">
    <span id="countLabel"></span>
    <div>
      <button id="expandAllBtn" type="button">Expand page</button>
      <button id="collapseAllBtn" type="button">Collapse all</button>
      <button id="resetBtn" type="button">Reset filters</button>
    </div>
  </div>
  <div id="list"></div>
  <div class="pagination" id="pagination"></div>
</main>
<script>
const ENTRIES = __DATA_JSON__;
const PAGE_SIZE = 40;
let currentPage = 1;
let filtered = [];

const $ = (id) => document.getElementById(id);

function uniqueSorted(arr) {
  return [...new Set(arr.filter(Boolean))].sort();
}

function fillSelect(sel, values, labelAll) {
  sel.innerHTML = `<option value="">${labelAll}</option>` +
    values.map(v => `<option value="${escapeHtml(v)}">${escapeHtml(v)}</option>`).join('');
}

function escapeHtml(s) {
  return String(s).replace(/[&<>"']/g, c => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
  }[c]));
}

function initFilters() {
  fillSelect($('sourceFilter'), uniqueSorted(ENTRIES.map(e => e.source)), 'All sources');
  fillSelect($('catFilter'), uniqueSorted(ENTRIES.map(e => e.category)), 'All categories');
  fillSelect($('modelFilter'), uniqueSorted(ENTRIES.map(e => e.model)), 'All models');
  fillSelect($('dateFilter'), uniqueSorted(ENTRIES.map(e => e.date)).reverse(), 'All dates');
}

function renderStats(rows) {
  const totalTok = rows.reduce((a, b) => a + (b.est_tokens || 0), 0);
  const bySrc = {};
  const byCat = {};
  for (const r of rows) {
    bySrc[r.source] = (bySrc[r.source] || 0) + 1;
    byCat[r.category] = (byCat[r.category] || 0) + 1;
  }
  const srcSummary = Object.entries(bySrc).map(([k, v]) => `${k}: ${v}`).join(' · ') || 'none';
  $('stats').innerHTML = `
    <div class="stat"><b>${rows.length}</b>Showing prompts</div>
    <div class="stat"><b>${totalTok.toLocaleString()}</b>Est. input tokens</div>
    <div class="stat"><b>${byCat['Flashcards'] || 0}</b>Flashcard prompts</div>
    <div class="stat"><b>${byCat['Study Notes'] || 0}</b>Study Note prompts</div>
    <div class="stat"><b>${byCat['Quiz'] || 0}</b>Quiz prompts</div>
    <div class="stat"><b>${rows.filter(r => r.anomaly).length}</b>Anomalies</div>
    <div class="stat"><b>${escapeHtml(srcSummary)}</b>By source</div>
  `;
}

function applyFilters() {
  const q = $('q').value.trim().toLowerCase();
  const src = $('sourceFilter').value;
  const cat = $('catFilter').value;
  const model = $('modelFilter').value;
  const date = $('dateFilter').value;
  const sort = $('sortBy').value;

  filtered = ENTRIES.filter(e => {
    if (src && e.source !== src) return false;
    if (cat && e.category !== cat) return false;
    if (model && e.model !== model) return false;
    if (date && e.date !== date) return false;
    if (q) {
      const hay = `${e.ts} ${e.source} ${e.category} ${e.model} ${e.topic} ${e.page_range} ${e.body}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });

  filtered.sort((a, b) => {
    switch (sort) {
      case 'ts_asc': return a.ts.localeCompare(b.ts);
      case 'tokens_desc': return (b.est_tokens || 0) - (a.est_tokens || 0);
      case 'chars_desc': return (b.chars || 0) - (a.chars || 0);
      case 'cat_asc': return a.category.localeCompare(b.category) || b.ts.localeCompare(a.ts);
      default: return b.ts.localeCompare(a.ts);
    }
  });

  currentPage = 1;
  render();
}

function render() {
  renderStats(filtered);
  const totalPages = Math.max(1, Math.ceil(filtered.length / PAGE_SIZE));
  if (currentPage > totalPages) currentPage = totalPages;
  const start = (currentPage - 1) * PAGE_SIZE;
  const pageRows = filtered.slice(start, start + PAGE_SIZE);

  $('countLabel').textContent = `Showing ${filtered.length ? start + 1 : 0}–${start + pageRows.length} of ${filtered.length} prompts (total loaded: ${ENTRIES.length})`;

  $('list').innerHTML = pageRows.map(e => {
    const srcCls = e.source === 'AppData' ? 'badge-appdata' : 'badge-devdata';
    const pageBadge = e.page_range ? `<span class="badge badge-page">${escapeHtml(e.page_range)}</span>` : '';
    const anomalyBadge = e.anomaly ? `<span class="badge badge-anomaly">${escapeHtml(e.anomaly)}</span>` : '';
    const topicLine = e.topic ? `<div class="topic-line">${escapeHtml(e.topic)}</div>` : '';
    return `
      <div class="entry ${e.anomaly ? 'anomaly' : ''}" data-id="${escapeHtml(e.id)}">
        <div class="entry-head">
          <span class="ts">${escapeHtml(e.ts)}</span>
          <span class="badge ${srcCls}">${escapeHtml(e.source)}</span>
          <span class="badge badge-cat">${escapeHtml(e.category)}</span>
          ${pageBadge}
          ${anomalyBadge}
          <span class="meta-right">${escapeHtml(e.model)} · ${e.est_tokens} tok · ${e.chars.toLocaleString()} ch</span>
          ${topicLine}
        </div>
        <div class="entry-body">
          <div class="body-actions">
            <button type="button" class="copy-btn">Copy prompt</button>
          </div>
          <pre>${escapeHtml(e.body)}</pre>
        </div>
      </div>
    `;
  }).join('') || '<p style="color:var(--muted)">No prompts match the current filters.</p>';

  $('list').querySelectorAll('.entry-head').forEach(head => {
    head.addEventListener('click', () => head.parentElement.classList.toggle('open'));
  });
  $('list').querySelectorAll('.copy-btn').forEach(btn => {
    btn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const text = btn.closest('.entry-body').querySelector('pre').textContent;
      navigator.clipboard.writeText(text).then(() => {
        const orig = btn.textContent;
        btn.textContent = 'Copied!';
        setTimeout(() => btn.textContent = orig, 1200);
      });
    });
  });

  $('pagination').innerHTML = totalPages <= 1 ? '' : `
    <button id="prevPage" ${currentPage <= 1 ? 'disabled' : ''}>Prev</button>
    <span style="color:var(--muted);font-size:13px">Page ${currentPage} / ${totalPages}</span>
    <button id="nextPage" ${currentPage >= totalPages ? 'disabled' : ''}>Next</button>
  `;
  const prev = $('prevPage'), next = $('nextPage');
  if (prev) prev.onclick = () => { currentPage--; render(); window.scrollTo(0, 0); };
  if (next) next.onclick = () => { currentPage++; render(); window.scrollTo(0, 0); };
}

['q', 'sourceFilter', 'catFilter', 'modelFilter', 'dateFilter', 'sortBy'].forEach(id => {
  $(id).addEventListener(id === 'q' ? 'input' : 'change', applyFilters);
});
$('expandAllBtn').onclick = () => $('list').querySelectorAll('.entry').forEach(el => el.classList.add('open'));
$('collapseAllBtn').onclick = () => $('list').querySelectorAll('.entry').forEach(el => el.classList.remove('open'));
$('resetBtn').onclick = () => {
  $('q').value = '';
  $('sourceFilter').value = '';
  $('catFilter').value = '';
  $('modelFilter').value = '';
  $('dateFilter').value = '';
  $('sortBy').value = 'ts_desc';
  applyFilters();
};

initFilters();
applyFilters();
</script>
</body>
</html>
"""


def main() -> int:
    repo_root = Path(__file__).resolve().parent.parent
    default_dev_log = repo_root / "dev_data" / "logs" / "llm_prompt.log"
    appdata_dir = os.environ.get("APPDATA")
    default_appdata_log = (
        Path(appdata_dir) / "Studyloop" / "logs" / "llm_prompt.log"
        if appdata_dir
        else Path.home() / "AppData" / "Roaming" / "Studyloop" / "logs" / "llm_prompt.log"
    )
    default_out = repo_root / "dev_data" / "llm_log_viewer.html"

    parser = argparse.ArgumentParser(description="Build an interactive HTML viewer for StudyLoop LLM prompt logs.")
    parser.add_argument("--dev-log", type=Path, default=default_dev_log, help="Path to dev_data llm_prompt.log")
    parser.add_argument("--appdata-log", type=Path, default=default_appdata_log, help="Path to AppData llm_prompt.log")
    parser.add_argument("--out", type=Path, default=default_out, help="Output HTML file path")
    parser.add_argument("--open", action="store_true", help="Open the generated HTML file in the default browser")
    args = parser.parse_args()

    entries = (
        parse_log_file(args.dev_log, "dev_data")
        + parse_log_file(args.appdata_log, "AppData")
        + parse_outcome_entries(args.dev_log.parent, "dev_data")
        + parse_outcome_entries(args.appdata_log.parent, "AppData")
    )
    entries.sort(key=lambda e: (1 if e.get("anomaly") else 0, e["ts"]), reverse=True)

    sources_label = f"dev_data ({args.dev_log}), AppData ({args.appdata_log})"
    data_json = json.dumps(entries, ensure_ascii=False).replace("</script>", "<\\/script>")
    html = (
        HTML_TEMPLATE.replace("__GENERATED_AT__", datetime.now().strftime("%Y-%m-%d %H:%M:%S"))
        .replace("__SOURCES_LABEL__", sources_label)
        .replace("__DATA_JSON__", data_json)
    )

    args.out.parent.mkdir(parents=True, exist_ok=True)
    args.out.write_text(html, encoding="utf-8")
    print(f"Wrote {len(entries)} prompts to {args.out}")
    print(f"  dev_data: {sum(1 for e in entries if e['source'] == 'dev_data')} ({args.dev_log})")
    print(f"  AppData:  {sum(1 for e in entries if e['source'] == 'AppData')} ({args.appdata_log})")

    if args.open:
        webbrowser.open(args.out.resolve().as_uri())
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
