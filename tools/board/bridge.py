"""Plan unassigned tasks or record completion references for named board cards."""
import argparse
from contextlib import contextmanager
from datetime import date, datetime
import fcntl
from graphlib import TopologicalSorter
from hashlib import sha256
from http.client import HTTPConnection, HTTPSConnection, HTTPException
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import time
from urllib.parse import urlsplit

import yaml


def require(condition, message):
    if not condition:
        raise ValueError(message)


class Loader(yaml.SafeLoader):
    def construct_mapping(self, node, deep=False):
        result = super().construct_mapping(node, deep)
        require(len(result) == len(node.value), "duplicate YAML key")
        return result


def parse(text):
    match = re.match(r"\ufeff?---[ \t]*\r?\n(.*?)^(?:---|\.\.\.)[ \t]*\r?$", text, re.S | re.M)
    require(match, "expected closed frontmatter")
    data = yaml.load(match[1], Loader=Loader)
    require(isinstance(data, dict), "expected YAML mapping")
    tags = data.get("tags")
    require(tags == "board-item" or isinstance(tags, list) and "board-item" in tags,
            "expected board-item tag")
    return {k.removeprefix("project:board:"): v for k, v in data.items()
            if isinstance(k, str) and k.startswith("project:board:")} | {
                "title": data.get("title"), "completed": data.get("project:status:completed")}


def validate_path(name):
    parts = name.split("/")
    require(name.endswith(".md") and parts[-1] not in (".md", "INDEX.md", "parked.md")
            and all(part and not part.startswith(".") for part in parts)
            and name.isprintable() and not re.search(r"[\\#|\[\]*?%]", name),
            "use explicit board-relative card paths ending in .md")


@contextmanager
def local_card(root, name, write=False):
    directory = os.O_DIRECTORY | os.O_NOFOLLOW
    parent = os.open(root, directory)
    try:
        *folders, file = name.split("/")
        for folder in folders:
            child = os.open(folder, directory, dir_fd=parent)
            os.close(parent)
            parent = child
        flags = os.O_RDWR | os.O_APPEND if write else os.O_RDONLY
        fd = os.open(file, flags | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=parent)
        with os.fdopen(fd, "a+b" if write else "rb") as stream:
            info = os.fstat(fd)
            require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1, "expected single-link regular card")
            fcntl.flock(fd, fcntl.LOCK_EX if write else fcntl.LOCK_SH)
            require(os.path.samestat(info, os.stat(file, dir_fd=parent, follow_symlinks=False)),
                    "card replaced while waiting for lock")
            stream.seek(0)
            yield stream
            require(os.path.samestat(info, os.stat(file, dir_fd=parent, follow_symlinks=False)),
                    "card replaced during operation")
    finally:
        os.close(parent)


def muninn(name, tool, **options):
    url = urlsplit(os.environ["BOARD_MCP_URL"])
    require(url.scheme == "https" or url.scheme == "http" and url.hostname in
            ("localhost", "127.0.0.1", "::1"), "use HTTPS or loopback HTTP")
    require(url.hostname and not (url.username or url.password or url.query or url.fragment),
            "expected plain MCP endpoint")
    headers = json.loads(os.getenv("BOARD_MCP_HEADERS", "{}"))
    headers.update({"Content-Type": "application/json", "Accept": "application/json, text/event-stream"})
    arguments = dict(agent="default", user="default", path="Agents/board/" + name, **options)
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                       "params": {"name": tool, "arguments": arguments}})
    connection = HTTPSConnection if url.scheme == "https" else HTTPConnection
    client = connection(url.hostname, url.port, timeout=30)
    try:
        client.request("POST", url.path, body, headers)
        response = client.getresponse()
        require(response.status == 200, "Muninn HTTP request failed")
        if response.headers.get_content_type() == "text/event-stream":
            reply = next((json.loads(line[5:]) for line in response if line.startswith(b"data:")), {})
        else:
            reply = json.load(response)
        require(reply.get("id") == 1 and "result" in reply and not reply["result"].get("isError"),
                "Muninn request failed or version changed")
        return reply["result"].get("structuredContent", {})
    finally:
        client.close()


def read(root, name):
    if root:
        with local_card(root, name) as stream:
            return stream.read().decode(), None
    data = muninn(name, "read_memory_note", offset=None, limit=None, backlinks=False, include_version=True)
    require(not data.get("stale") and data.get("version"), "expected current versioned note")
    return data["content"], data["version"]


def append(root, name, original, suffix):
    text, version = original
    if root:
        with local_card(root, name, True) as stream:
            require(stream.read().decode() == text, "card changed before write")
            stream.write(suffix.encode())
            stream.flush()
            os.fsync(stream.fileno())
    else:
        muninn(name, "edit_memory_note", search_string=text, replace_string=text + suffix,
               expected_version=version)
    require(read(root, name)[0] == text + suffix, "verify evidence after concurrent edit")


def resolve(link, cards):
    match = isinstance(link, str) and re.fullmatch(r"\[\[([^#|\[\]]+)(?:[#|][^\[\]]*)?\]\]", link.strip())
    require(match, "expected quoted wikilink")
    target = match[1].strip().removesuffix(".md") + ".md"
    if target.startswith(("Agents/board/", "/Agents/board/")):
        target = target.lstrip("/").removeprefix("Agents/board/")
    elif "/" not in target:
        matches = [name for name in cards if Path(name).name == target]
        require(len(matches) == 1, "missing or ambiguous short link")
        target = matches[0]
    require(target in cards, "link outside allowlist")
    return target


def links(cards):
    graph = {}
    for name, card in cards.items():
        deps = card.get("dependencies", [] if card.get("state") == "done" else None)
        require(isinstance(deps, list), "declare dependencies explicitly")
        card["after"] = [resolve(link, cards) for link in deps]
        require(len(set(card["after"])) == len(deps), "duplicate dependency")
        parent = card.get("parent")
        card["group"] = resolve(parent, cards) if parent is not None else None
        graph[name] = card["after"] + ([card["group"]] if card["group"] else [])
    return list(TopologicalSorter(graph).static_order())


def clean(value):
    require(isinstance(value, str) and value.strip(), "expected nonblank task text")
    text = " ".join(value.split())
    require(text.isprintable() and "\ufffd" not in text, "control character in task")
    return text


def spec(card):
    checks = card.get("acceptance")
    require(isinstance(checks, list) and checks, "expected acceptance criteria")
    acceptance = list(map(clean, checks))
    action = clean(card.get("action"))
    title = clean(card["title"]) + " — " + action if card["title"] else action
    require(len(title.encode()) <= 300 and len("\n".join(acceptance).encode()) <= 2048,
            "task exceeds baton text limits")
    return title, acceptance


def key(name):
    return "board:" + sha256(("Agents/board/" + name).encode()).hexdigest()


def baton(args, *command):
    env = {k: v for k, v in os.environ.items() if not k.startswith("BOARD_MCP_")}
    return subprocess.run([args.baton, *command], check=True, capture_output=True, env=env,
                          stdin=subprocess.DEVNULL, timeout=30).stdout


def snapshot(args):
    data = json.loads(baton(args, "snapshot", "--json", "--ensemble", args.ensemble))
    require(data["v"] == 2 and data["ensemble"]["id"] == args.ensemble, "wrong snapshot or ensemble")
    tasks = {}
    for task in data["tasks"]:
        if task.get("key"):
            require(task["key"] not in tasks and type(task["id"]) is int and task["id"] > 0,
                    "duplicate key or invalid task ID")
            tasks[task["key"]] = task
    return tasks


def check_task(task, title, acceptance, after, parent):
    require(task["title"] == title and task.get("acceptance") == acceptance
            and task.get("dependencies", []) == after
            and task.get("parent") == parent, "existing task differs from card plan")


def completed(task):
    if "review_state" in task or task.get("reviewer"):
        return task["state"] == "done" and task.get("review_state") == "approved"
    return task["state"] == "done"


def plan(args, cards, tasks):
    ids = {}
    for name in links(cards):
        card = cards[name]
        task = tasks.get(key(name))
        if card.get("state") == "done":
            date.fromisoformat(str(card.get("completed")))
            require(not task or completed(task), "board closed before task approval")
            if not task:
                continue
        require(card.get("state") in ("todo", "doing", "waiting", "blocked", "done"),
                "invalid or dropped card")
        title, acceptance = spec(card)
        after = [ids[d] for d in card["after"] if d in ids]
        parent = ids.get(card["group"])
        if task:
            require(all(type(i) is int for i in after + ([parent] if parent else [])),
                    "missing upstream task")
            check_task(task, title, acceptance, after, parent)
            ids[name] = task["id"]
        else:
            if args.mode == "import":
                age = (date.today() - date.fromisoformat(str(card.get("checked")))).days
                require(card["state"] == "todo" and card.get("owner") == "未指派" and 0 <= age <= 7,
                        "new tasks require recently checked unassigned todo cards")
            ids[name] = name
        yield name, task, title, acceptance, after, parent


def evidence(ensemble, task):
    updated = datetime.fromisoformat(task["updated"].replace("Z", "+00:00"))
    require(updated.tzinfo, "expected timestamp with timezone")
    decision = "approved" if task.get("review_state") == "approved" else "done"
    return f"Maestro · ensemble {ensemble} · task #{task['id']} · {decision} · {updated.isoformat()}"


def reconcile(args):
    originals = {name: read(args.root, name) for name in args.card}
    cards = {name: parse(original[0]) for name, original in originals.items()}
    tasks = snapshot(args)
    steps = list(plan(args, cards, tasks))
    created = {}
    for name, task, title, acceptance, after, parent in steps:
        event = dict(ensemble=args.ensemble, card=name, key=key(name), apply=args.apply, task=task and task["id"])
        if args.mode == "import" and not task:
            after = [created.get(i, i) for i in after]
            parent = created.get(parent, parent)
            event.update(action="add", title=title, acceptance=acceptance, after=after, parent=parent)
            if args.apply:
                for source in [name, *cards[name]["after"], cards[name]["group"]]:
                    if source:
                        require(read(args.root, source) == originals[source],
                                "card or direct link changed before import")
                command = ["task", "add", "--ensemble", args.ensemble, "--key", key(name)]
                for dep in after:
                    command.extend(["--after", str(dep)])
                if parent:
                    command.extend(["--parent", str(parent)])
                command.extend("--accept=" + text for text in acceptance)
                baton(args, *command, "--", title)
                task = snapshot(args)[key(name)]
                check_task(task, title, acceptance, after, parent)
                created[name] = event["task"] = task["id"]
        elif args.mode == "evidence" and task and completed(task):
            line = evidence(args.ensemble, task)
            text = originals[name][0]
            newline = "\r\n" if "\r\n" in text else "\n"
            marker = f"maestro-board {args.ensemble} {key(name)}"
            block = newline.join([f"<!-- {marker} -->", line, f"<!-- /{marker} -->"])
            if marker in text:
                require(text.count(marker) == 2 and block in text,
                        "evidence block edited or completion changed, review manually")
                event.update(action="recorded")
            else:
                event.update(action="append", evidence=line)
                if args.apply:
                    require(snapshot(args).get(key(name)) == task, "task changed before write")
                    append(args.root, name, originals[name], newline * 2 + block + newline)
        else:
            event.update(action="skip")
        print(json.dumps(event), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("mode", choices=["import", "evidence"])
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--root", type=Path)
    source.add_argument("--muninn", action="store_true")
    parser.add_argument("--card", action="append", required=True)
    parser.add_argument("--ensemble", required=True)
    parser.add_argument("--baton", default="baton")
    parser.add_argument("--apply", action="store_true")
    parser.add_argument("--interval", type=int)
    args = parser.parse_args()
    try:
        require(re.fullmatch(r"[A-Za-z0-9_-]+", args.ensemble), "invalid ensemble ID")
        require(args.interval is None or args.interval > 0, "interval must be positive")
        require(len(set(args.card)) == len(args.card), "duplicate card")
        for name in args.card:
            validate_path(name)
        while True:
            reconcile(args)
            if not args.interval:
                break
            time.sleep(args.interval)
    except (ValueError, TypeError, KeyError, OSError, HTTPException, yaml.YAMLError,
            AttributeError, RecursionError, subprocess.SubprocessError) as error:
        detail = ascii(str(error)) if type(error) is ValueError else type(error).__name__
        parser.error(f"{detail}. Check scope, links, snapshot and versions before retrying.")


if __name__ == "__main__":
    main()
