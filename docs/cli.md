# Command line

`baton help` lists every command. `baton CMD -h` lists its flags.

```text
baton init --conductor A --title T --goal G [--space ID] [--model M] [--name N] [--cwd DIR] [--max-players N] [--no-hooks] [--no-courier] [--json]
baton init --title T [--goal G] [--cwd DIR] [--max-players N] [--conduct-here --name N --agent A] [--no-courier] [--json]
baton init --title T --conduct-terminal ID [--goal G] [--name N] [--cwd DIR] [--max-players N] [--no-courier] [--json]
baton add NAME --agent A [--role R] [--mode shared|worktree|readonly] [--terminal T]
baton add NAME --agent A --spawn [--space ID] [--cwd DIR] [--model M] [--no-hooks]
baton status
baton pass NAME
baton limit [N]

baton cue "@a @b text"
baton cue --option A --option B [--option C] [--option D] [--recommend N] -- "@you question"
baton answer N K [--ensemble ID] [-- note]
baton snooze KEY --for 15m|1h|1d [--ensemble ID]
baton snooze --clear KEY [--ensemble ID]
baton tutti "text"
baton read [N] [--me] [--since N] [--json]
baton log [--from NAME] [--to NAME] [--since N] [--grep TEXT] [-n 50] [--json]
baton wait [--since N] [--me] [--timeout 10m]
baton wait --changed TOKEN [--timeout 25s]
baton courier

baton task add "title" [--to NAME | --key KEY] [--after ID]... [--accept TEXT]... [--parent ID]
baton task claim N
baton task done N [--note TEXT]
baton task drop N
baton task give N NAME
baton task reopen N [--note TEXT]
baton task route N NAME
baton task route N --clear
baton review require N REVIEWER
baton review approve N [--submission ID] --note TEXT
baton review reject N [--submission ID] --note TEXT
baton review retry N --note TEXT
baton task list [--json]
baton lease GLOB [--ttl 1h]
baton lease break GLOB|NAME [--player|--glob]
baton unlease [GLOB]
baton hook install|uninstall [--claude]
baton lease check --staged|--push|--tool

baton snapshot [--json] [--posts 100]
baton diff NAME [--stat]
baton peek NAME [--lines N] [--json]
baton kill NAME [--force]
baton revive NAME [--space ID]
baton remove NAME
baton close [--cleanup] [--stop [--yes]]

baton mod install [--dir D] [--link] [--from MOD]
baton mod uninstall [--dir D]
baton doctor [--json]
baton version
```

Commands that act on an ensemble take `--ensemble ID`. Without it, `baton` uses `MAESTRO_ENSEMBLE`, then the ensemble whose player runs in this terminal, then the only open ensemble. When several ensembles are open, `snapshot` and `wait --changed` pick the newest one instead of failing. `baton` acts as `MAESTRO_PLAYER`, else the player at this terminal, else you.

Agents started with `--spawn` get a first message that tells them how to work in the ensemble. An agent you bind with `--terminal` is told nothing, so tell it yourself, for example to run `baton help` and `baton read --me`. Maestro does not write to any agent's own configuration (`~/.claude`, `~/.codex`, `~/.gemini` and so on).

`--spawn` knows four agents. Each starts with its first message as the last argument; `--model M` adds `--model M`. SANDBOX is the setting that lets `baton` out of Claude Code's sandbox (see [Agents in a sandbox](guide.md#agents-in-a-sandbox)):

| `--agent` | Command |
| --- | --- |
| `claude` | `claude --settings SANDBOX [--model M] BRIEF` |
| `codex` | `codex --no-daemon -s workspace-write -c sandbox_workspace_write.network_access=true [--model M] BRIEF` |
| `agy` | `agy [--model M] -i BRIEF` |
| `pi` | `pi [--model M] BRIEF` |

`--space ID` picks the herdr space where the new agent gets a tab. Without it,
`baton` uses the space of the terminal that runs the command. If that terminal
has none, it looks through the parent terminals on this machine, checking at
most eight terminals in all. The flag works with
`init --conductor`, `add --spawn` and `revive`; see
[Where new agents open](guide.md#where-new-agents-open).

`init --conduct-terminal ID` starts an ensemble with an agent you already run as
its conductor, and sends that agent nothing.
ID is a terminal on this machine, such as `t8`. It cannot be combined with
`--conduct-here`, `--conductor`, `--agent` or `--space`. See
[Letting a running agent conduct](guide.md#letting-a-running-agent-conduct).

`baton init --json` prints one JSON object on stdout: `{ensemble, title, conductor, players, courier}`. Warnings go to stderr, such as a courier that did not start or a terminal that could not be labeled, so read stderr as well. If a step fails after the agents are running, the JSON is still printed and the exit code is non-zero.

`baton status` lists stalled tasks and their quiet time. A task stalls after
30 minutes without a change to the task, a status update or a post from its
owner. Blocked players and errors already appear separately. If tracking
is off, `baton status` and `baton doctor` print the command to start a courier,
stopping outdated couriers first if needed. See [Stalled tasks](panel.md#stalled-tasks).

`baton task add` takes three flags that plan the work:

| Flag | Meaning | JSON field |
| --- | --- | --- |
| `--after ID` | This task waits for task ID to be done. Repeat it for each prerequisite. | `dependencies` |
| `--accept TEXT` | A condition the finished work must meet. Repeat it for each condition. All conditions together hold at most 2048 bytes, counting one for each line break between them. | `acceptance` |
| `--parent ID` | The larger task this one belongs to. It groups tasks and does not make them wait. | `parent` |

Every ID must be a task that already exists, written as `3` or `#3`. While a
prerequisite is unfinished, `baton` refuses `task add --to`, `task give`,
`task claim` and `task done`, and names the first unfinished one. See
[Planning tasks](guide.md#planning-tasks) for an example, and update every
`baton` before you use these flags.

Use `baton task add "Plan" --key board:cart` to retry an import safely. A key
is unique within the ensemble and takes 1–128 ASCII letters, digits or
`._:-`. Repeating the same title, parent, dependencies and acceptance criteria
returns the original task ID without changing ownership or sending another cue.
A different plan under the same key fails. Assign the task separately.
Maestro keeps keyed tasks and their evidence when trimming history. Start
a fresh ensemble if this history fills the task budget.

See [Automatic assignment and review](guide.md#automatic-assignment-and-review)
for a two-task example. In task JSON, `auto_to` identifies the queued player.
It disappears on assignment or cancellation. `resume_attempted` records
that the courier spent its single reminder for this assignment.

`review require` sets a separate reviewer on an open task with acceptance
criteria. Its owner submits evidence with `task done N --note TEXT`.
The reviewer or you can approve or reject the pending submission. Pass the
`submission` ID from the cue to reject stale decisions. If omitted, the CLI
uses the current ID it read when the command started. After two rejections,
only you can approve or retry. Retry resets the rejection count.

The task keeps its ordinary state and adds `reviewer` and `review_state`
(`required`, `pending`, `revision`, `escalated` or `approved`).
`evidence` records the latest submission. `review_by`, `review_note` and
`rejections` describe the decision history for this round. `review_due`
means a notification still needs to be recorded. Approval copies the
evidence to `note` and changes the task state to `done`.

Find a key in `baton snapshot --json`. For example, use
`baton snooze idle:qa --for 1h` to hide this idle period, or
`baton snooze --clear idle:qa` to bring it back. Only the person can
snooze items. A blocked player always stays visible.

## Task sources

Preview a new ensemble with the repository you will pass to `init`.

```sh
baton source preview --cwd /work/cart --source markdown --source-path plans --json
baton init --title Cart --cwd /work/cart --source markdown --source-path plans --source-token "$TOKEN"
```

Use the preview's `token` as `TOKEN`. All three conductor modes accept the
same source flags. Omit them to start without an external source. For
an existing ensemble, use its explicit ID on both commands.

```sh
baton source preview --ensemble "$ID" --source markdown --source-path plans --json
baton source apply --ensemble "$ID" --source markdown --source-path plans --source-token "$TOKEN"
baton source clear --ensemble "$ID"
```

Preview JSON includes `source`, ordered `items`, the count of new tasks
in `added` and a `token` tied to the plan and destination. Each item has
an `id`, a `title` and optional `parent`, `dependencies` and `acceptance`.
Apply reads the plan again and checks the token before saving the source
and tasks together. Clear keeps all tasks. See [Choosing a task source](guide.md#choosing-a-task-source).

To find available Muninn profiles on the hub, run these commands there.
They work before you create an ensemble.

```sh
baton source profiles --json
baton source test --source-profile Codex --json
baton source browse --source-profile Codex --json
baton source browse --source-profile Codex --source-path Projects --json
```

Discovery returns profile names only. Test checks access by listing one
entry. Browse returns `folders` and `notes` as full vault paths. To get the
next page, pass `--cursor` with the returned `next_cursor` and keep the
same profile and folder. Neither command imports tasks or reads note bodies.

The `Codex` profile uses the hub user's `[mcp_servers.muninn]` entry in
`~/.codex/config.toml` and the scope in `MUNINN_SCOPE_AGENT` and
`MUNINN_SCOPE_USER`. An explicit `MAESTRO_MUNINN_Codex` takes precedence.
Discovery never runs a credential helper. A connection can use
`http_headers_helper` pointing to the absolute path of
`~/.local/bin/muninn-headers`.

To configure a profile manually, set it in the environment of the process that
launches baton on the hub. Profile names start with an ASCII letter and
allow up to 32 letters, digits and underscores. Case matters.

```sh
export MAESTRO_MUNINN_Cart='{"url":"https://notes.example.org/mcp","agent":"planner","user":"team"}'
baton source preview --cwd /work/cart --source muninn --source-profile Cart --source-path Projects/Cart --json
```

Pass the same three source flags to `init` or `source apply`. The profile
can include a `headers` object of string values for authentication. Keep
secrets out of paths and command arguments. Use HTTPS or loopback HTTP.
The ensemble records the source kind, path and profile name. Anyone who can
read the board can see these fields and the imported task text.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Done |
| 1 | An error, including a core that cannot be reached, a usage error, a commit or push refused over a lease, and a failed `baton doctor` check |
| 2 | An unknown command, a `baton lease check` usage error, or a Claude Code tool call blocked over a lease (Claude Code blocks only on exit 2) |
| 3 | `wait` or `wait --changed` timed out |

## Environment variables

| Variable | Meaning |
| --- | --- |
| `MAESTRO_ENSEMBLE` | The ensemble to use when `--ensemble` is not given. `--spawn` sets it for its agents. |
| `MAESTRO_PLAYER` | Who `baton` acts as, and who the hooks check. `--spawn` sets it for its agents. |
| `BATON_HC` | The `hc` to run, when it is not `hc` on your PATH. The courier inherits it. |
| `HC_TERMINAL_ID` | Set by herdr in each terminal. `baton` uses it to find the player at this terminal, and `--conduct-here` needs it. |
