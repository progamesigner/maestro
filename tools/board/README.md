# Bridge an Obsidian or Muninn board to Maestro

Use this optional script to plan unassigned tasks from a small set of cards.
After someone finishes a task, you can record its completion on the same card.
You decide when to assign work, accept the result and close the card.

Run from the repository root on Linux or macOS with Python 3.11+, PyYAML 6
and a version of `baton` that supports `task add --key` and snapshot v2 task
keys. The script needs no Go changes or database of its own. Pass
`--baton /path/to/baton` to choose the executable.

## Preview a plan

Use the board directory itself as the root. Name every card, including
parents and prerequisites. The script never scans directories or follows
links to fetch more notes. It refuses symlinks in card paths, hard links,
hidden paths, wildcards, `INDEX.md` and `parked.md`.

```sh
python3 tools/board/bridge.py import --root ./board --ensemble 6e6ceb \
  --card cart/check.md --card cart/build.md --card cart/group.md
```

The default is a read-only preview. It calls `baton snapshot --json` with
the specified ensemble and prints one JSON line per planned step. New
references appear as card paths until Maestro assigns numeric IDs. Inspect
the title, acceptance criteria and links. Repeat with `--apply` to add tasks.
Each invocation reads the current cards again. A preview does not freeze them.

Here is an example `cart/check.md`. Set the checked date to the day you
actually verified the card. Give each of the other two cards its own
action and criteria. Use `project:board:dependencies: []` for no prerequisites.

```yaml
---
title: Cart totals
tags: [board-item]
project:board:state: todo
project:board:owner: 未指派
project:board:action: Check the total after removing an item
project:board:checked: 2026-12-30
project:board:parent: "[[cart/group]]"
project:board:dependencies:
  - "[[Agents/board/cart/build.md|Build]]"
project:board:acceptance:
  - The total excludes the removed item
  - The empty cart displays zero
---
```

Only frontmatter contributes to the plan. Short names must be unique inside
the allowlist. Use full board paths if another card elsewhere shares a name.
Missing targets, ambiguous names, cycles across either kind of link, dropped
cards and duplicate YAML keys stop the plan. A new task needs a `todo` card
owned by `未指派`, checked within the last seven days inclusive, an action,
explicit dependencies and a nonempty list of criteria. A closed prerequisite
with a completion date and no Maestro task already counts as satisfied.
Such cards can omit legacy fields and produce no task or grouping link.

The bridge adds parents and prerequisites first. It maps grouping to
`--parent`, prerequisites to repeated `--after` and criteria to repeated
`--accept`. The title combines the optional card title and action. The plan
can include downstream tasks before their prerequisites finish. Check the
canonical board and your authorization again before assigning work.
Use the operator's `baton task give` command separately. The bridge ignores
routing instructions in notes and never spawns players or sends posts.

Each key is `board:` followed by the SHA-256 hex digest of the UTF-8 virtual
path, including `Agents/board/` and `.md`. Keep one board per ensemble and
use stable paths. Renaming a card changes its key. The bridge checks existing
plans, then looks up IDs by key after each add. If interrupted, rerun the
same command. Maestro enforces uniqueness within the ensemble. Conflicting
plans require manual review. A batch can partially succeed.

## Record completion

```sh
python3 tools/board/bridge.py evidence --root ./board --ensemble 6e6ceb \
  --card cart/check.md --card cart/build.md --card cart/group.md
```

Keep the same scope. Preview first, then add `--apply`. For each matching
`done` task, the script appends a marked block with the ensemble, task ID,
decision and task update time. Reviewed tasks need approval. Look up the
actual evidence in Maestro. Free text from task notes, reviews and evidence
stays out of the shared vault. The script leaves frontmatter, index pages
and project pages alone. It skips identical blocks and stops if it detects
an edited block or a different completion under the same marker.

Local writes take an advisory lock, compare the full original content,
append and verify the result. Editors that ignore locks can still race.
Avoid simultaneous edits and use Muninn for server-enforced version checks.
A crash during an append may leave a partial block. Inspect the card before
retrying. Task and card updates cannot share a transaction.

Add `--interval 300` to repeat either command every five minutes after each
pass. The scope stays fixed. With `--apply`, future edits in that scope can
change what gets imported. Use a trusted board and review what you share.
The loop stops on error or Ctrl-C. It never installs a scheduled job.

## Use Muninn directly

Replace `--root ./board` with `--muninn`. Configure `BOARD_MCP_URL` with the
trusted server's full HTTPS endpoint, or a loopback HTTP endpoint such as
`http://127.0.0.1:8000/mcp`. If needed, supply `BOARD_MCP_HEADERS` as a JSON
object through your environment's secret manager. Keep secrets out of cards,
command arguments and source files.

The built-in client uses Muninn's stateless HTTP `tools/call` interface
with `agent=default`, `user=default` and paths under `Agents/board/`. It reads
`read_memory_note` with `include_version`, rejects stale reads and sends the
original text and `expected_version` to `edit_memory_note`. A conflict stops
the run. Review a fresh preview before retrying. Use logical note paths,
without physical storage IDs.

## Test in isolation

```sh
python3 -B -m unittest discover -s tools/board -v
```

The tests generate temporary Markdown cards, start a loopback fake MCP
server and run a fake CLI with persistent tasks. They exercise restart
after a lost response without contacting a real ensemble or vault.
