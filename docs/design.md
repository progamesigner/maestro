# Maestro design notes

This is for people working on `baton`. The README covers how to use it.

## State in herdr-core documents

The board lives in herdr-core shared documents (`doc.get` and `doc.set`), not in a database file. A document is versioned JSON of at most 1 MiB. A write must carry the version it read, so two writers never overwrite each other silently, and every write emits an event that `hc events --doc` can follow. Maestro needs no daemon of its own and no database file.

One ensemble uses these documents:

| Document | Holds |
| --- | --- |
| `maestro-index` | The ensembles on this core, with their title and whether each is closed |
| `maestro-<id>` | Goal, folder, player limit, players, conductor, tasks and leases |
| `maestro-<id>-log-0001`, `-0002`, … | Posts, at most 200 posts or 512 KB per segment |
| `maestro-<id>-att-<key>` | The full body of a long post; the key is random |
| `maestro-<id>-cur` | How far delivery has got for each player, and which deliverer holds each player's claim |

Splitting the log keeps each write small: a new post rewrites only the last segment.

Stored names predate the words the commands use. The documents, the JSON keys (`crew`, `members`, `lead`, `member`), the terminal labels (`maestro.crew`, `maestro.member`) and the Go packages say crew, member and lead; the commands, help and posts say ensemble, player and conductor. Renaming the stored names would break ensembles that are already open and panels that read them, for no gain to the person.

`baton add --spawn` first reserves a seat for the player: a write that checks the player limit and marks the player `starting` with a random token. Only then does it prepare the folder and start the agent, so a refused add starts nothing. While it works it renews the seat's heartbeat every 15 seconds; a worktree checkout can take minutes. The start then seats the player with its terminal, or on failure frees the seat; both need the token, so a late step from an old start cannot touch a seat reserved again under the same name. A seat whose heartbeat is older than 60 seconds counts as interrupted: the snapshot shows it gone, and `baton remove` frees it. `baton remove` refuses a seat that is still starting.

Player status is not stored. herdr-core already knows whether each agent is idle, working, done or blocked (OSC 7501), and Maestro reads it from there.

## Delivery

A post is written by reading the last segment, assigning the next sequence number and writing the segment back with the version it read, retrying on conflict. The writer then tries to deliver to each recipient that is idle or done, and the courier delivers the rest when they become idle or done. Before typing into a player, a deliverer claims it in `maestro-<id>-cur` with a versioned write. It sends, moves that player's cursor past what went in, and keeps going until nothing new is left. While the claim lasts, the writer, the courier and any other `baton` leave that player alone, so its posts go in once and in order. A failed send leaves the cursor where it was. A claim whose deliverer died runs out after 2 minutes, longer than the slowest send, and then someone else delivers those posts; any it had typed before dying go in a second time. An idle player is sent to with `if: idle`; for a done player, which `terminal.send`'s `if` cannot express, `baton` reads its status again and sends with no condition.

## Lease hooks: details

- The `pre-commit` hook runs `baton lease check --staged`, which reads the staged paths (`git diff --cached --name-only --no-renames -z`, so moving a leased file away counts as changing it). A shared checkout shares one index, so one agent can stage another's files; the hook checks every staged path, not only the ones the committer edited.
- The `pre-push` hook runs `baton lease check --push`. It reads the refs git is about to push from standard input and lists the files changed by the commits the remote does not have yet. For a new branch that is the commits no remote branch has; deleting a branch pushes nothing. The first push from a clone with no remote-tracking branches at all checks every commit in its history. The check uses the leases held at push time, not those held when the commits were made.
- A refused check, from either hook or from Claude Code, posts each holder a notice that names the paths and the lease, so the holder and the panel see what was stopped. The notice records the lease patterns, and the stopped player stays under Needs you as an `error` until the holder no longer holds any of them. The same notice from the same player is not posted again within 10 minutes, since a refused agent tends to retry at once. Posting is best effort and never changes the answer.
- An existing `pre-commit` or `pre-push` hook is kept: `baton` renames it to `pre-commit.maestro-prev` or `pre-push.maestro-prev` and calls it first, with the same arguments and standard input. If `core.hooksPath` is set (Husky and similar tools), `baton hook install` prints the lines to add to those hooks instead of changing them.
- Worktrees share the repository's hooks folder, so one install covers every worktree. In `worktree` mode the check passes, because each player commits only its own tree.
- The Claude Code hook (`--claude`) is a `PreToolUse` hook for `Edit`, `Write`, `MultiEdit` and `NotebookEdit` in the repository's `.claude/settings.local.json`. It merges into the file and never writes `settings.json`. It refuses when `.claude` or the file is a link that leads out of the repository, so a planted link cannot aim it at your global settings. `baton lease check --tool` reads the hook input, takes `tool_input.file_path` (or `notebook_path`), makes it relative to the root of the repository that holds the file, and blocks the call with exit 2 and the reason on standard error. It only checks files in the repository that installed it. If `baton` creates `settings.local.json`, it adds the file to `.git/info/exclude`, because the file holds the path to `baton`. `baton hook uninstall --claude` removes only its own entry, even if the file is then `{}`.

## Talking to herdr-core

`baton` starts `hc connect`, which speaks JSON-RPC on standard input and output, so it does not depend on the core's socket protocol. Unit tests run against an in-memory fake of the core (`internal/hctest`). End-to-end checks run a real core in its own `HC_SESSION` with scratch XDG paths, so they never touch your running session; stop that core with `hc server stop` when done.
