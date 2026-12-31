# Maestro

Maestro lets one person lead several coding agents in [herdr](https://github.com/herdrdev).
The agents share a board of posts and a task list. A post that starts with
`@name` is typed into that agent's terminal as soon as the agent is free to
read it. You conduct the ensemble yourself or let one agent do it.

Every agent runs in an ordinary herdr terminal, so you can watch any of them
and take over. The `baton` CLI is what you and the agents use to post, and a
panel in herdr lists what is waiting for you. Maestro keeps its state in
herdr-core, so it needs no server or database of its own.

## Install

You need herdr with herdr-core on Linux or macOS, amd64 or arm64. Your login
shell must find `hc` and the agents you want to run: `claude`, `codex`, `agy`
or `pi`.

Download `maestro-v<version>.tar.gz` and `SHA256SUMS` from the
[latest release](https://github.com/progamesigner/maestro/releases/latest)
into an empty folder. The archive holds the panel and a `baton` for each
platform.

```sh
sha256sum -c SHA256SUMS        # on macOS: shasum -a 256 -c SHA256SUMS
tar -xzf maestro-v*.tar.gz
cd maestro-v*/
build=bin/baton-$(uname -s | tr A-Z a-z)-$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
"$build" mod install
mkdir -p ~/.local/bin
cp "$build" ~/.local/bin/baton
```

`mod install` copies the panel to `~/.config/herdr-app/mods/maestro`. Add
`~/.local/bin` to your login shell's PATH, because the agents call `baton` by
name. Then run `baton doctor`. Every line should start with `ok`, and a line
that does not ends with the command that fixes it.

To build from a checkout instead, see [Install](docs/guide.md#install) in the
user guide.

## Start a session

Before you start, know what `baton init` does in your repository:

- The agents edit your checkout, all of them the same one unless a player
  gets its own worktree.
- It adds `pre-commit` and `pre-push` hooks, and for Claude Code an entry in
  `.claude/settings.local.json`. They stop one agent from changing files that
  another has reserved. Your own hooks keep running, and `--no-hooks` skips this.
- It starts Claude Code and Codex with their sandbox opened enough for
  `baton` to work. For Codex this also gives the agent's commands network
  access. Read [Agents in a sandbox](docs/guide.md#agents-in-a-sandbox) first.

Open a herdr terminal in your repository and run:

```sh
baton init --conductor claude --title "Checkout" --goal "Review the cart"
baton cue "@conductor Check how the cart handles an empty order"
baton status
baton read
```

`init` says which terminal the conductor runs in, for example `claude runs in
t1`, and that a courier runs in another. The courier is the program that
delivers posts to agents that were busy when the post was written. The first
time an agent opens a folder it may ask whether you trust it; answer in its
terminal. `cue` prints `Posted #2. Delivered to conductor.` `status` lists
each player with its terminal, status and task, then what needs you. `read`
prints the board.

To see what the conductor is doing, run `baton peek conductor`, or open its
terminal in herdr and type there yourself.

## Everyday use

- The conductor adds players as the work needs them, up to four including
  itself unless you raise the limit with `baton limit N`. You can add one
  yourself with `baton add NAME --agent codex --spawn`.
- An agent you already run can conduct instead of a new one. See
  [Letting a running agent conduct](docs/guide.md#letting-a-running-agent-conduct).
- Watch the panel's Needs you list, or run `baton status`, for agents that
  wait on a permission prompt and for posts addressed to `@you`. Answer a
  post with `baton cue "@conductor …"`.
- A player can ask you to choose:
  `baton cue --option "Use a flag" --option "Wait" --recommend 1 -- @you Ship?`.
  Press the option's number in the panel, or run `baton answer 10 1` to pick
  option 1 of post #10.
- [Choose a task source](docs/guide.md#choosing-a-task-source) when you start
  an ensemble or later in Tasks. Preview a Markdown file, folder or Muninn
  plan before importing it. The default board needs no external source.
- A task can wait for others: `baton task add "Test the cart" --after 1` keeps
  the new task unassigned until #1 is done. The panel's Tasks tab draws the
  order as a graph. See [Planning tasks](docs/guide.md#planning-tasks), and
  update every `baton` first.
- Queue a task with acceptance criteria for a specific agent. The courier
  assigns it when the agent is free and its prerequisites are complete.
  [Require review](docs/guide.md#automatic-assignment-and-review) to keep
  downstream tasks waiting for approval.
- The optional [board bridge](tools/board/README.md) imports selected
  Markdown cards and writes completion references back to them.
- A claimed task with no activity for 30 minutes appears under Needs you, so
  you can ask its owner for an update or give the task to someone else.
- To set a reminder aside in the panel, select it and press `s`, then `1`,
  `2` or `3` for 15 minutes, an hour or a day. A blocked player always stays
  visible.
- When the work is saved, run `baton close --cleanup --stop`. It asks before
  it ends the agents it started, stops the courier and prints the commands
  that remove any worktrees. [Cleaning up](docs/guide.md#cleaning-up) lists
  everything Maestro wrote and how to remove it.

## Documentation

| I want to… | Start here |
|---|---|
| Build from source, use worktrees and leases, fix a problem or remove Maestro | [User guide](docs/guide.md) |
| Look up a command, its flags, exit codes or environment variables | [Command reference](docs/cli.md) |
| Use the panel: Needs you, Focus, the full view and its keys | [The Maestro panel](docs/panel.md) |
| Read `baton`'s JSON from a script or from the panel | [The contract with baton](docs/panel.md#the-contract-with-baton) and the [JSON schema](docs/snapshot.schema.json) |
| Understand how posts are stored and delivered, and how lease hooks decide | [Design notes](docs/design.md) |
| Build, test, run the end-to-end suite or cut a release | [Development](docs/development.md) |
| Compare benchmark numbers after a change to storage or delivery | [Snapshot v2 performance](docs/performance.md) |
| Change the code with a coding agent | [AGENTS.md](AGENTS.md) |

## Development

You need Go 1.27.5, make and Node 24.

```sh
make test    # go vet, the race tests and the panel's tests
make link    # build baton and link the panel to this checkout
```

[Development](docs/development.md) covers the end-to-end tests, which run
against a herdr-core of their own, and the benchmarks.

## License

Maestro is available under the [MIT License](LICENSE). Release archives include the Go standard library license and patent notice in `licenses/go/`.
