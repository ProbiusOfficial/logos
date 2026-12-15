#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Logos sample plugin: render timeline / text into a Markdown list summary.

Reads one JSON-RPC request line from stdin and writes one JSON-RPC response
line to stdout. Only the Python standard library is used.
"""
import json
import sys
import time


def respond(obj):
    data = json.dumps(obj, ensure_ascii=False).encode("utf-8")
    sys.stdout.buffer.write(data + b"\n")
    sys.stdout.buffer.flush()


def read_request():
    raw = sys.stdin.buffer.read()
    text = raw.decode("utf-8", errors="replace")
    for line in text.splitlines():
        line = line.strip()
        if line:
            return json.loads(line)
    raise ValueError("empty request")


def fmt_time(value):
    try:
        num = float(value)
    except (TypeError, ValueError):
        return str(value)
    if num > 1e11:
        num = num / 1000.0
    try:
        return time.strftime("%H:%M:%S", time.localtime(num))
    except (OverflowError, OSError, ValueError):
        return str(value)


def render_item(item):
    if isinstance(item, dict):
        parts = []
        if item.get("ts") is not None:
            parts.append("**%s**" % fmt_time(item.get("ts")))
        actor = item.get("actor")
        if actor:
            parts.append("`%s`" % actor)
        action = item.get("action")
        if action:
            parts.append("**%s**" % action)
        head = " · ".join(parts)
        summary = item.get("summary")
        if summary is None:
            summary = item.get("text") or ""
        summary = " ".join(str(summary).split())
        if len(summary) > 240:
            summary = summary[:237] + "..."
        if head and summary:
            line = "- %s — %s" % (head, summary)
        elif head:
            line = "- %s" % head
        else:
            line = "- %s" % summary
        if "ok" in item:
            line += " [OK]" if item.get("ok") else " [ERR]"
        return line
    return "- %s" % " ".join(str(item).split())


def export_markdown(args):
    timeline = args.get("timeline")
    lines = []
    count = 0
    if isinstance(timeline, list) and timeline:
        for item in timeline:
            lines.append(render_item(item))
            count += 1
    else:
        text = args.get("text")
        if text is None:
            text = ""
        if not isinstance(text, str):
            text = str(text)
        for raw in text.splitlines():
            line = " ".join(raw.split())
            if line:
                lines.append("- %s" % line)
                count += 1
    title = args.get("title") or "时间线摘要"
    md_lines = ["# %s" % title, ""]
    if lines:
        md_lines.extend(lines)
    else:
        md_lines.append("- （无数据）")
    return "\n".join(md_lines) + "\n", count


def handle(req):
    req_id = req.get("id", 1)
    envelope = req.get("params") or {}
    action = envelope.get("action") or ""
    args = envelope.get("params") or {}
    if action != "export":
        return {
            "jsonrpc": "2.0",
            "id": req_id,
            "result": {"ok": False, "error": "unsupported action: %s" % action},
        }
    markdown, count = export_markdown(args)
    return {
        "jsonrpc": "2.0",
        "id": req_id,
        "result": {
            "ok": True,
            "output": "已导出 %d 条记录" % count,
            "data": {"markdown": markdown, "count": count},
        },
    }


def main():
    try:
        req = read_request()
        resp = handle(req)
    except Exception as exc:  # keep the protocol intact even on bad input
        resp = {
            "jsonrpc": "2.0",
            "id": 1,
            "result": {"ok": False, "error": str(exc)},
        }
    respond(resp)


if __name__ == "__main__":
    main()
