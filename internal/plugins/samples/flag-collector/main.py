#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Logos sample plugin: collect flag{...} / CTF{...} tokens from text.

Reads one JSON-RPC request line from stdin and writes one JSON-RPC response
line to stdout. Only the Python standard library is used.
"""
import json
import re
import sys

FLAG_RE = re.compile(r"(?:flag|ctf)\{[^}\r\n]*\}", re.IGNORECASE)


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


def handle(req):
    req_id = req.get("id", 1)
    envelope = req.get("params") or {}
    action = envelope.get("action") or ""
    args = envelope.get("params") or {}
    if action != "scan":
        return {
            "jsonrpc": "2.0",
            "id": req_id,
            "result": {"ok": False, "error": "unsupported action: %s" % action},
        }
    text = args.get("text")
    if text is None:
        text = ""
    if not isinstance(text, str):
        text = str(text)
    flags = []
    seen = set()
    for match in FLAG_RE.findall(text):
        if match not in seen:
            seen.add(match)
            flags.append(match)
    if flags:
        output = "发现 %d 个 Flag：%s" % (len(flags), ", ".join(flags))
    else:
        output = "未发现 Flag"
    return {
        "jsonrpc": "2.0",
        "id": req_id,
        "result": {"ok": True, "output": output, "data": {"flags": flags}},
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
