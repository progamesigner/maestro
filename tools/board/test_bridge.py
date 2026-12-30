from datetime import date, timedelta
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest.mock import patch

import bridge


HERE = Path(__file__).resolve().parent


def card(deps="[]", extra="", age=0):
    return f"""---
tags: [board-item]
project:board:state: todo
project:board:owner: 未指派
project:board:action: "--to=player $(false)"
project:board:checked: {date.today() - timedelta(days=age)}
project:board:dependencies: {deps}
project:board:acceptance: ["--ensemble=other", "tests pass"]
project:board:auto_to: player
{extra}
---
[[ignored]]
"""


class BridgeTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.db = self.root / "db"
        self.db.write_text(json.dumps(dict(v=2, ensemble=dict(id="demo"), tasks=[])))
        self.note = self.root / "a.md"
        self.note.write_text(card())

    def run_cli(self, *cards, apply=False, mode="import", fail=False, endpoint=None, **env):
        source = ["--root", self.root]
        if endpoint:
            source = ["--muninn"]
            env.update(BOARD_MCP_URL=endpoint, BOARD_MCP_HEADERS='{"X-Test":"ok"}')
        command = [sys.executable, "-B", HERE / "bridge.py", mode, "--ensemble", "demo",
                   "--baton", HERE / "fake_baton.py", *source]
        for name in cards:
            command.extend(["--card", name])
        if apply:
            command.append("--apply")
        result = subprocess.run(command, env=dict(os.environ, FAKE_DB=str(self.db), **env),
                                capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 2 if fail else 0, result.stderr)
        return [json.loads(line) for line in result.stdout.splitlines()]

    def tasks(self):
        return json.loads(self.db.read_text())["tasks"]

    def update_task(self, **fields):
        data = json.loads(self.db.read_text())
        data["tasks"][0].update(fields)
        self.db.write_text(json.dumps(data))

    def test_restart_after_commit_before_response(self):
        (self.root / "group.md").write_text(card(age=7))
        (self.root / "b.md").write_text(card('["[[Agents/board/a.md|A]]"]',
                                             'project:board:parent: "[[group]]"'))
        names = ("b.md", "group.md", "a.md")
        preview = self.run_cli(*names)
        self.assertEqual(preview[-1]["after"], ["a.md"])
        self.assertFalse(self.tasks())
        self.run_cli(*names, apply=True, fail=True, LOSE_RESPONSE="yes")
        self.assertEqual(len(self.tasks()), 1)
        self.run_cli(*names, apply=True)
        self.run_cli(*names, apply=True)
        tasks = self.tasks()
        self.assertEqual(len(tasks), 3)
        ids = {task["key"]: task["id"] for task in tasks}
        self.assertEqual(tasks[-1]["parent"], ids[bridge.key("group.md")])
        self.assertEqual(tasks[-1]["dependencies"], [ids[bridge.key("a.md")]])
        self.assertEqual(tasks[-1]["title"], "--to=player $(false)")
        self.assertEqual(tasks[-1]["acceptance"], ["--ensemble=other", "tests pass"])
        self.update_task(title="different")
        self.run_cli(*names, apply=True, fail=True)

    def test_preflight(self):
        for text in [card(age=8), card(age=-1), card('["[[outside]]"]'),
                     card(extra="project:board:state: todo"), card().replace("todo", "waiting"),
                     card().replace("未指派", "person"), card().replace("dependencies", "other"),
                     card().replace("acceptance", "other"), card('["[[b]]"]')]:
            (self.root / "b.md").write_text(text)
            self.run_cli("a.md", "b.md", apply=True, fail=True)
            self.assertFalse(self.tasks())

    def test_done_dependency_is_already_satisfied(self):
        self.note.write_text(card(extra="project:status:completed: 2026-01-01")
                             .replace("todo", "done").replace("dependencies", "legacy"))
        (self.root / "b.md").write_text(card('["[[a]]"]'))
        self.run_cli("a.md", "b.md", apply=True)
        self.assertEqual(len(self.tasks()), 1)
        self.assertEqual(self.tasks()[0]["dependencies"], [])

    def test_periodic_preview_stays_scoped(self):
        argv = ["bridge", "import", "--root", str(self.root), "--ensemble", "demo",
                "--card", "a.md", "--interval", "5"]
        with (patch.object(sys, "argv", argv), patch.object(bridge, "reconcile") as run,
              patch.object(bridge.time, "sleep", side_effect=[None, KeyboardInterrupt]) as sleep):
            with self.assertRaises(KeyboardInterrupt):
                bridge.main()
            self.assertEqual(run.call_count, 2)
            sleep.assert_called_with(5)
            for call in run.call_args_list:
                self.assertFalse(call.args[0].apply)
                self.assertEqual(call.args[0].card, ["a.md"])

    def test_mixed_cycle_and_ambiguous_link(self):
        self.note.write_text(card('["[[b]]"]'))
        (self.root / "b.md").write_text(card(extra='project:board:parent: "[[a]]"'))
        self.run_cli("a.md", "b.md", apply=True, fail=True)
        (self.root / "nested").mkdir()
        (self.root / "nested/b.md").write_text(card())
        self.run_cli("a.md", "b.md", "nested/b.md", apply=True, fail=True)
        self.assertFalse(self.tasks())

    def test_scope(self):
        (self.root / "link.md").symlink_to(self.note)
        (self.root / "folder").symlink_to(self.root)
        for name in ["../a.md", "link.md", "folder/a.md", "/a.md", "*.md", "INDEX.md"]:
            self.run_cli(name, apply=True, fail=True)
        self.run_cli(fail=True)
        self.assertFalse(self.tasks())

    def test_evidence(self):
        self.run_cli("a.md", apply=True)
        self.update_task(state="done", updated="2026-01-01T12:00:00Z",
                         review_state="pending", evidence="[[sensitive]]", note="injection")
        self.run_cli("a.md", mode="evidence", apply=True)
        self.update_task(review_state="approved")
        self.run_cli("a.md", mode="evidence")
        self.assertEqual(self.note.read_text(), card())
        for _ in range(2):
            self.run_cli("a.md", mode="evidence", apply=True)
        written = self.note.read_text()
        self.assertTrue(written.startswith(card()))
        self.assertEqual(written.count("task #10 · approved"), 1)
        self.assertNotIn("sensitive", written)
        self.assertNotIn("injection", written)
        self.note.write_text(written.replace("approved", "edited"))
        self.run_cli("a.md", mode="evidence", apply=True, fail=True)
        self.assertIn("edited", self.note.read_text())

    def test_local_conflict(self):
        before = bridge.read(self.root, "a.md")
        self.note.write_text("another edit")
        with self.assertRaises(ValueError):
            bridge.append(self.root, "a.md", before, "evidence")
        self.assertEqual(self.note.read_text(), "another edit")

    def test_http_muninn(self):
        calls = []
        note = dict(content=card(), version="v1")
        conflict = True

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_POST(self):
                request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                assert request["method"] == "tools/call" and self.path == "/mcp"
                assert self.headers["X-Test"] == "ok"
                params = request["params"]
                args = params["arguments"]
                assert args["agent"] == args["user"] == "default"
                assert args["path"] == "Agents/board/a.md"
                calls.append(params["name"])
                if params["name"] == "read_memory_note":
                    assert args["include_version"]
                    result = {"structuredContent": note}
                else:
                    assert params["name"] == "edit_memory_note"
                    assert args["expected_version"] == note["version"]
                    assert args["search_string"] == note["content"]
                    if conflict:
                        note.update(content=card() + "human edit", version="v2")
                    else:
                        note.update(content=args["replace_string"], version="v3")
                    result = {"isError": conflict}
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps(dict(jsonrpc="2.0", id=1, result=result)).encode())

        with HTTPServer(("127.0.0.1", 0), Handler) as server:
            endpoint = f"http://127.0.0.1:{server.server_port}/mcp"
            thread = threading.Thread(target=server.serve_forever)
            thread.start()
            try:
                self.run_cli("a.md", endpoint=endpoint, apply=True)
                self.update_task(state="done", updated="2026-01-01T12:00:00Z")
                options = dict(endpoint=endpoint, mode="evidence", apply=True)
                self.run_cli("a.md", **options, fail=True)
                self.assertEqual(note["content"], card() + "human edit")
                conflict = False
                for _ in range(2):
                    self.run_cli("a.md", **options)
                self.assertEqual(calls.count("edit_memory_note"), 2)
                self.assertIn("human edit", note["content"])
                self.assertIn("task #10 · done", note["content"])
            finally:
                server.shutdown()
                thread.join()
