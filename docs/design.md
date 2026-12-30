# Maestro design notes

For setup and examples, see the [user guide](guide.md).

## State in herdr-core documents

herdr-core stores the board as shared JSON documents of up to 1 MiB each.
`baton` reads a document with `doc.get` and sends its version back with
`doc.set`. If another writer changed the document, `baton` reads it again
and retries the edit. Each successful write emits an event that
`hc events --doc` can follow.

One ensemble uses these documents:

| Document | Holds |
| --- | --- |
| `maestro-ensembles` | The ensembles on this core, with their title and whether each is closed |
| `maestro-v2-<id>` | Goal, folder, player limit, players, conductor, tasks and leases |
| `maestro-v2-<id>-log-0001`, `-0002`, … | Posts, at most 200 posts or 512 KB per segment |
| `maestro-v2-<id>-att-<key>` | The full body of a long post; the key is random |
| `maestro-v2-<id>-activity` | Courier terminal IDs and each player's last status fingerprint and change time |
| `maestro-v2-<id>-cur` | How far delivery has got for each player, and which deliverer holds each player's claim |

Splitting the log keeps each write small: a new post rewrites only the last segment.

Snapshot version 2 uses the same names as the CLI.

`baton add --spawn` first reserves a seat for the player: a write that checks the player limit and marks the player `starting` with a random token. Only then does it prepare the folder and start the agent, so a refused add starts nothing. While it works it renews the seat's heartbeat every 15 seconds; a worktree checkout can take minutes. The start then seats the player with its terminal, or on failure frees the seat; both need the token, so a late step from an old start cannot touch a seat reserved again under the same name. A seat whose heartbeat is older than 60 seconds counts as interrupted: the snapshot shows it gone, and `baton remove` frees it. `baton remove` refuses a seat that is still starting.

Player status is not stored. herdr-core already knows whether each agent is idle, working, done or blocked (OSC 7501), and Maestro reads it from there. One case is told apart: Claude Code keeps reporting working after its turn while a shell, monitor or agent it started runs on, with only a message such as "1 shell still running". Maestro calls that `background` and delivers to it, since its prompt is free; the snapshot and the panel still show what the core reports, working with the message.

## Automatic work

Routing saves a task ID, an agent's seat and terminal, and a unique token in
the ensemble document. The courier shares the delivery claim with regular
posts. It checks the route and prerequisites again on each versioned write.
Claiming the task and marking its assignment pending happen in one write.
A courier that restarts can send the pending assignment. The notification
goes straight to the terminal, so the task list is the record of ownership.
Changing the terminal cancels the route. A manual handoff also clears it.

Delivery and a document update cannot commit together. A crash after a send
can repeat an assignment or review cue. Check current ownership before
acting. The core checks idle status at send time. For a done agent, the
courier rechecks status just before the send, leaving a small race with a
new turn. A stalled task gets at most one reminder per automatic assignment.
The courier records that attempt before sending, so a crash can skip the
reminder. The stalled claim stays visible in Needs you.

A submitted task stays claimed. Each submission gets a new ID. The review
cue includes that ID so a reply to an older cue cannot approve a later
revision. The writer records the decision and any pending notification in
the task. If the writer stops before posting, the courier retries after a
five-second grace period. Only approval marks reviewed work done and lets
the next assignment through.

## Delivery

A post is written by reading the last segment, assigning the next sequence number and writing the segment back with the version it read, retrying on conflict. The writer then tries to deliver to each recipient that is idle, done or `background`, and the courier delivers the rest when they become so. Before typing into a player, a deliverer claims it in `maestro-v2-<id>-cur` with a versioned write. It sends, moves that player's cursor past what went in, and keeps going until nothing new is left. While the claim lasts, the writer, the courier and any other `baton` leave that player alone, so its posts go in once and in order. A failed send leaves the cursor where it was. A claim whose deliverer died runs out after 2 minutes, longer than the slowest send, and then someone else delivers those posts; any it had typed before dying go in a second time. An idle player is sent to with `if: idle`; for a done player, which `terminal.send`'s `if` cannot express, `baton` reads its status again and sends with no condition. A `background` player is read again too, then sent to with `if: working`, so a prompt that opens meanwhile is still refused.

## Lease hooks: details

- The `pre-commit` hook runs `baton lease check --staged`, which reads the staged paths (`git diff --cached --name-only --no-renames -z`, so moving a leased file away counts as changing it). A shared checkout shares one index, so one agent can stage another's files; the hook checks every staged path, not only the ones the committer edited.
- The `pre-push` hook runs `baton lease check --push`. It reads the refs git is about to push from standard input and lists the files changed by the commits the remote does not have yet. For a new branch that is the commits no remote branch has; deleting a branch pushes nothing. The first push from a clone with no remote-tracking branches at all checks every commit in its history. The check uses the leases held at push time, not those held when the commits were made.
- A refused check, from either hook or from Claude Code, posts each holder a notice that names the paths and the lease, so the holder and the panel see what was stopped. The notice records the lease patterns, and the stopped player stays under Needs you as an `error` until the holder no longer holds any of them. The same notice from the same player is not posted again within 10 minutes, since a refused agent tends to retry at once. Posting is best effort and never changes the answer.
- An existing `pre-commit` or `pre-push` hook is kept: `baton` renames it to `pre-commit.maestro-prev` or `pre-push.maestro-prev` and calls it first, with the same arguments and standard input. If `core.hooksPath` is set (Husky and similar tools), `baton hook install` prints the lines to add to those hooks instead of changing them.
- Worktrees share the repository's hooks folder, so one install covers every worktree. In `worktree` mode the check passes, because each player commits only its own tree.
- The Claude Code hook (`--claude`) is a `PreToolUse` hook for `Edit`, `Write`, `MultiEdit` and `NotebookEdit` in the repository's `.claude/settings.local.json`. It merges into the file and never writes `settings.json`. It refuses when `.claude` or the file is a link that leads out of the repository, so a planted link cannot aim it at your global settings. `baton lease check --tool` reads the hook input, takes `tool_input.file_path` (or `notebook_path`), makes it relative to the root of the repository that holds the file, and blocks the call with exit 2 and the reason on standard error. It only checks files in the repository that installed it. If `baton` creates `settings.local.json`, it adds the file to `.git/info/exclude`, because the file holds the path to `baton`. `baton hook uninstall --claude` removes only its own entry, even if the file is then `{}`.

## Talking to herdr-core

`baton` starts `hc connect`, which speaks JSON-RPC on standard input and output, so it does not depend on the core's socket protocol. Unit tests run against an in-memory fake of the core (`internal/hctest`). End-to-end checks run a real core in its own `HC_SESSION` with scratch XDG paths, and stop the temporary core when each test ends.
