#!/usr/bin/env python3
"""Persist fake tasks across bridge processes and simulate a lost add response."""
import argparse
import json
import os
from pathlib import Path
import sys

db = Path(os.environ["FAKE_DB"])
data = json.loads(db.read_text())
if sys.argv[1:] == ["snapshot", "--json", "--ensemble", "demo"]:
    print(json.dumps(data))
else:
    assert sys.argv[1:3] == ["task", "add"]
    parser = argparse.ArgumentParser(allow_abbrev=False)
    parser.add_argument("--ensemble", required=True, choices=["demo"])
    parser.add_argument("--key", required=True)
    parser.add_argument("--after", type=int, action="append", default=[])
    parser.add_argument("--parent", type=int)
    parser.add_argument("--accept", action="append", required=True)
    parser.add_argument("title")
    args = parser.parse_args(sys.argv[3:])
    tasks = data["tasks"]
    assert not any(t["key"] == args.key for t in tasks)
    tasks.append(dict(id=10 + len(tasks), key=args.key, title=args.title, state="open",
                      acceptance=args.accept, dependencies=args.after, parent=args.parent))
    db.write_text(json.dumps(data))
    if os.getenv("LOSE_RESPONSE"):
        sys.exit(1)
