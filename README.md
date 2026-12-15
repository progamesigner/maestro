# Maestro

Maestro lets several coding agents work as one ensemble inside [herdr](https://github.com/herdrdev). Claude Code, Codex, Antigravity, pi and others join the same ensemble, share one board, and wake each other with `@name`. Any player can conduct the ensemble, and the conductor can pass the baton to another player at any time. You can also conduct it yourself.

Maestro has two parts:

- `baton`, a single Go binary. Agents, the panel and you all change the ensemble through it. It is the only writer.
- A herdr-app mod that draws the ensemble: who is working, who is waiting for you, the board, tasks, leases and diffs. The panel only reads; every button runs `baton`.

The name comes from an orchestra: the conductor cues each player, and `baton pass` hands the baton to the next conductor.

> Status: early, nothing is released yet. Built: ensembles, players started in new terminals or bound to running ones, posts and delivery, the courier, leases with git and Claude Code hooks, tasks, `wait`, `snapshot`, `log`, `peek`, `diff`, `kill`, `revive`, `close`, `doctor`, and the panel mod.

## Prerequisites

- herdr with herdr-core, and `hc` on your PATH, or `BATON_HC` set to its path. `baton` was tested with hc 0.1.23.
- To start agents with `--spawn`, their CLIs on the PATH that herdr-core gives new terminals: `claude`, `codex`, `agy` or `pi`. herdr-core takes that PATH from your login shell.
- git, for worktree mode and the lease hooks.
- Go 1.27, to build `baton`.

## Install

```sh
make            # static builds for linux and darwin, amd64 and arm64, into mod/bin/
make install    # the panel mod, with this machine's baton in it
mkdir -p ~/.local/bin
cp mod/bin/baton-$(go env GOOS)-$(go env GOARCH) ~/.local/bin/baton
```

Make sure `~/.local/bin` is on your PATH, also in the login shell that herdr-core takes its PATH from: agents call `baton` by name.

`make` stamps each build with `git describe`, which `baton version` prints.

`make install` runs `baton mod install`. That copies the `mod/` folder to `~/.config/herdr-app/mods/maestro/` (under `$XDG_CONFIG_HOME` when that is set) and puts the build for this machine at `bin/baton`. `make link` does the same with `--link`, so a new `make` takes effect without reinstalling. `baton mod uninstall` removes the folder, or only the link. Both commands touch only what `mod install` made.

## Your first ensemble

In a herdr terminal, in the repository the ensemble will work on:

```sh
baton init --conductor claude --title "Checkout revamp" --goal "Ship the new cart behind a flag"
baton status
baton cue "@conductor start with the cart reducer"
baton read
baton peek conductor
baton close --cleanup --stop
```

1. `init --conductor claude` starts one agent, the conductor, in a new terminal, plus a courier terminal. It posts the goal to the conductor, which adds the players it wants with `baton add NAME --agent A --spawn`. Everyone edits this checkout unless a player is given its own worktree, so `init` installs the lease hooks (below) when the repository lacks them, and a commit that touches another player's leased files is refused.
2. `status` shows each player with its terminal, status, task and undelivered posts, then the conductor and the leases.
3. `cue` posts to the conductor. Every post starts with one or more `@name`.
4. `read` lists the posts. The conductor will post to `@you` when it needs a decision.
5. `peek conductor` shows the conductor's recent screen; `baton diff NAME --stat` shows what a player changed.
6. `close --cleanup --stop` closes the ensemble, stops its courier and ends the terminals baton started, after asking you. "Cleaning up" lists what else to remove.

An ensemble holds at most 4 players, the conductor included. `init --max-players N` sets another limit, and later only you can change it, with `baton limit N`; a player that tries to add one more is told to ask you.

You can also build an ensemble by hand:

- `baton init --title T` starts an empty ensemble that you conduct.
- `baton add NAME --agent claude --spawn` starts a new agent in a new terminal.
- `baton add NAME --agent codex --terminal t7` binds an agent you already run in terminal t7.

An agent can also start an ensemble and conduct it itself: `baton init --lead-self --name pm --agent claude`.

`you` is the person at the keyboard. It is a valid recipient (`@you`), a valid conductor (`baton pass you`), and the sender of everything you post from a terminal that is not a player's.

## How it works

The ensemble's state lives in herdr-core shared documents named `maestro-*`, not in a database file, and `baton` is the only writer. Each write carries the version it read, so two writers never overwrite each other. Player status is not stored: herdr-core already knows whether each agent is idle, working, done or blocked, and Maestro reads it from there. `baton status` shows it per player, with the task the player holds and how many posts addressed to it have not been delivered yet; `baton snapshot --json` carries the same numbers as `task` and `undelivered`. [docs/design.md](docs/design.md) lists the documents and the details.

### Delivery

1. A player runs `baton cue "@engineer the bag UI is yours"`. `@all` or `baton tutti` addresses everyone.
2. `baton` types the post into each recipient that is idle or done right now: `hc send --if idle` for an idle one, and for a done one a plain send right after reading its status again, since the core cannot check done.
3. The courier delivers everything else. It is a terminal that `baton init` starts and herdr shows like any other. When a recipient becomes idle or done, the courier types what it has not received yet. It never types into a player that is blocked on a prompt; `baton status` shows that player as blocked, and you answer it in its terminal. It reads the status just before typing, so an agent that turns blocked in that instant, well under a second, can still get the post.

A post is delivered in order, and once unless a deliverer dies mid-send, even when the writer and the courier race. Delivery is at most once: a post typed into a terminal that ends before the agent reads it, as when its machine's herdr-core stops, is not typed again, because the cursor has already moved past it. `baton revive` lists the last five posts typed into the old terminal in the new agent's first message, so it can check whether each is done, and `baton read --me` shows them all. A `baton` older than the delivery claims cannot read the cursor document, so its delivery, `status` and `snapshot` fail. After upgrading, run `make install` again (unless you used `make link`) and restart couriers.

### Agents in a sandbox

Claude Code and Codex run an agent's shell commands in a sandbox, and their default sandboxes keep `baton` from reaching herdr-core. `--spawn` and `init --conductor` start them with just enough opened for `baton`, the way [herdr-swarm-kit](https://github.com/MomoChenisMe/herdr-swarm-kit) does:

- **Claude Code** gets `--settings '{"sandbox":{"excludedCommands":["baton *"]}}'`, so a `baton` command runs outside the sandbox and nothing else does. Claude Code keeps a command chained with `;`, `&&` or `|`, or inside a loop, in the sandbox, so the brief tells each agent to run `baton` on its own. On Linux, Claude Code ignores the list while `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB` is `1`.
- **Codex** gets `--no-daemon -s workspace-write -c sandbox_workspace_write.network_access=true`. Its sandbox blocks the core's socket unless network access is on, so this also lets the agent's commands reach the network. `--no-daemon` keeps its commands in its own terminal, under hc.
- **Antigravity** asks before it first runs `baton`; allow it for the conversation.

Nothing is written to the repository for this; the flags live only in the command line of the agent's terminal.

### Long posts

A post longer than 600 bytes is stored in full. The recipient's terminal receives only a short line:

```text
[maestro #123 from pm, 4.2 KB] Review the cart refactor plan. Read it: baton read 123
```

This keeps terminals readable and lets the agent read the body when it is ready. `baton read 123` prints the whole post.

### Following the board

To follow the board from a plain terminal, `baton log` prints the newest 50 posts, one line each and oldest first: `#12 10:41 pm -> engineer: the cart is yours`. A long post ends with `[long, 4.2 KB: baton read 123]`. `--from`, `--to` (which counts `@all`; `--to all` shows only `@all` posts; a removed player's name still filters, with a note, but leaves out `@all` posts), `--since`, `--grep` and `-n` narrow it, and a post from another day shows its date, and `--json` prints the posts as `baton read --json` does. It reads only the log segments it shows.

## Conducting the ensemble

- You conduct an ensemble yourself (`baton init --title T`), or a new agent conducts it (`baton init --conductor A`). The conductor decides which players to add and in what modes, such as a read-only reviewer.
- An agent already running can start an ensemble and conduct it: `baton init --lead-self --title "Checkout revamp"`.
- Only the conductor or you can add, remove or revive players. A player starts in the ensemble's folder unless `--cwd` names another. While its agent starts, the player shows as starting; a start that stops without finishing turns gone after a minute, and `baton remove NAME` frees its seat.
- `baton pass senior` hands the baton to another player. The new conductor receives a post that says it conducts the ensemble now and tells it to run `baton status` and `baton read` to catch up. When you pass the baton on from a player, that player is told too, so it stops handing out work.
- `baton task give 4 design` hands task #4, open or claimed, to design. Only the conductor or you can give a task, and the post tells design, the previous owner and the conductor.
- `baton task reopen 4 --note "the totals are off"` moves a done task back to its owner with the reason as its note and tells the owner and the conductor. The reason replaces the note from `task done`; without `--note` the task has none. The owner, the conductor, you or a `readonly` player (a reviewer) can reopen a task.

Unlike Claude Code's own agent teams, the conductor can change at any time, and an ensemble can be started from inside another one.

## Workspaces

Each player works in one of three modes:

- `shared`: everyone edits the same checkout. Before changing files, a player takes a lease on them: `baton lease 'src/ui/**' --ttl 1h`. Paths are relative to the repository root, and a path outside it is never covered. `**` matches any number of folders, none included, so `src/ui/**` also covers `src/ui`; the other parts of a pattern follow Go's `path.Match`, and a pattern without wildcards covers that file or everything under that folder. `baton` refuses a lease when some path matches both it and a pattern another live player holds: with `src/**` held by impl, both `src/cart/**` and `src` are refused, but `docs/**` is not. A player may hold overlapping leases of its own.
- `worktree`: a player started with `--spawn` gets its own `git worktree` at `<repo>/.worktrees/maestro-<ensemble>-<player>`, on branch `maestro/<ensemble>/<player>`. `baton` refuses unless git ignores `.worktrees/` in that repository. For an agent you bind with `--terminal`, `--mode worktree` only records the mode; `baton` does not create a worktree or move the agent.
- `readonly`: for review and QA; the player is told not to edit, and `baton lease` refuses it.

The conductor or you can free a path someone else holds: `baton lease break 'src/ui/**'` releases that lease, and `baton lease break engineer` releases every lease engineer holds. Each holder gets a post on the board saying which leases were broken. If a player and a leased pattern share a name, add `--player` or `--glob`. As everywhere in baton, a terminal that is not a player of the ensemble acts as you, so it can break leases too.

### Enforcing leases with hooks

Leases are advisory while an agent edits. They are enforced when it commits and pushes, and for Claude Code before each edit.

`baton hook install` adds a `pre-commit` and a `pre-push` hook to the repository. They reject a commit or push that touches a path another live player holds. An existing hook is kept and still runs.

`baton init --conductor` and `baton add --spawn` for a `shared` player install these git hooks in the player's repository when they are missing, and the Claude Code hook too when a shared player runs Claude Code, and say so. `--no-hooks` skips this. Outside a git repository they say that leases stay advisory. Under `core.hooksPath` they install no git hooks and say so in one line, unless that folder's hooks already run `lease check`. With `--json`, `init` says it on standard error.

The hooks know who is committing from the terminal they run in (`HC_TERMINAL_ID`), or from `MAESTRO_PLAYER`. A commit from a terminal outside the ensemble, or from outside herdr, goes through unchecked.

If herdr-core does not answer within 5 seconds, the hooks warn and let the change through. `--no-verify` skips them.

These checks catch an agent's mistakes; they cannot stop an agent that means to get around them, because every player runs as you. Setting `MAESTRO_PLAYER` to the holder, or unsetting `HC_TERMINAL_ID` and `MAESTRO_PLAYER`, skips the check, `--no-verify` skips the hooks, and the hooks let changes through when herdr-core is down. The Claude Code hook sees only its edit tools, so an edit made in the shell (`sed -i`, `cat >`) gets past it.

`baton hook install --claude` adds the Claude Code hook to `.claude/settings.local.json`, which stops an edit to a leased file before it happens. It does not install the git hooks, so run it as well as `baton hook install`. Other agents get only the git hooks. `baton hook uninstall` and `baton hook uninstall --claude` remove what each install added. [docs/design.md](docs/design.md) covers the details.

## One machine per ensemble

An ensemble lives on the herdr-core of the machine where it was created, and every player runs on that machine. `baton add --terminal` refuses a terminal on another machine (`laptop/t3`), because an agent there could not reach the ensemble to post or lease. To work with agents on another machine, start a separate ensemble there.

## Command line

`baton help` lists every command; `baton CMD -h` lists all of its flags.

```text
baton init --conductor A --title T --goal G [--model M] [--name N] [--cwd DIR] [--max-players N] [--no-hooks] [--no-courier] [--json]
baton init --title T [--goal G] [--cwd DIR] [--max-players N] [--lead-self --name N --agent A] [--no-courier] [--json]
baton add NAME --agent A [--role R] [--mode shared|worktree|readonly] [--terminal T]
baton add NAME --agent A --spawn [--cwd DIR] [--model M] [--no-hooks]
baton cue "@a @b text"        baton tutti "text"
baton read [N] [--me] [--since N] [--json]
baton log [--from NAME] [--to NAME] [--since N] [--grep TEXT] [-n 50] [--json]
baton status                  baton pass NAME
baton limit [N]
baton lease GLOB [--ttl D]    baton unlease [GLOB]
baton lease break GLOB|NAME [--player|--glob]
baton hook install|uninstall [--claude]
baton lease check --staged|--push|--tool
baton wait [--since N] [--me] baton wait --changed TOKEN
baton courier
baton task add|claim|done|drop|give|reopen|list    baton snapshot [--json]
baton diff NAME [--stat]      baton kill NAME [--force]
baton revive NAME             baton remove NAME
baton peek NAME [--lines N] [--json]
baton close [--cleanup] [--stop [--yes]]
baton doctor [--json]
```

Commands that act on an ensemble take `--ensemble ID`. Without it, `baton` uses `MAESTRO_ENSEMBLE`, then the ensemble whose player runs in this terminal, then the only open ensemble. When several ensembles are open, `snapshot` and `wait --changed` pick the newest one instead of failing. `baton` acts as `MAESTRO_PLAYER`, else the player at this terminal, else you.

Agents started with `--spawn` get a first message that tells them how to work in the ensemble. An agent you bind with `--terminal` is told nothing, so tell it yourself, for example to run `baton help` and `baton read --me`. Maestro does not write to any agent's own configuration (`~/.claude`, `~/.codex`, `~/.gemini` and so on).

`--spawn` knows four agents. Each starts with its first message as the last argument; `--model M` adds `--model M`. SANDBOX is the setting that lets `baton` out of Claude Code's sandbox (see Agents in a sandbox):

| `--agent` | Command |
| --- | --- |
| `claude` | `claude --settings SANDBOX [--model M] BRIEF` |
| `codex` | `codex --no-daemon -s workspace-write -c sandbox_workspace_write.network_access=true [--model M] BRIEF` |
| `agy` | `agy [--model M] -i BRIEF` |
| `pi` | `pi [--model M] BRIEF` |

`baton init --json` prints one JSON object on stdout: `{crew, title, lead, members, courier}` (the keys keep their old names). Warnings go to stderr, such as a courier that did not start or a terminal that could not be labeled, so read stderr as well. If a step fails after the agents are running, the JSON is still printed and the exit code is non-zero.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Done |
| 1 | An error, including a core that cannot be reached, a usage error, a commit or push refused over a lease, and a failed `baton doctor` check |
| 2 | An unknown command, a `baton lease check` usage error, or a Claude Code tool call blocked over a lease (Claude Code blocks only on exit 2) |
| 3 | `wait` or `wait --changed` timed out |

### Environment variables

| Variable | Meaning |
| --- | --- |
| `MAESTRO_ENSEMBLE` | The ensemble to use when `--ensemble` is not given. `--spawn` sets it for its agents. |
| `MAESTRO_PLAYER` | Who `baton` acts as, and who the hooks check. `--spawn` sets it for its agents. |
| `BATON_HC` | The `hc` to run, when it is not `hc` on your PATH. The courier inherits it. |
| `HC_TERMINAL_ID` | Set by herdr in each terminal. `baton` uses it to find the player at this terminal, and `--lead-self` needs it. |

## Troubleshooting

Start with `baton doctor`. It checks `hc`, the core, the mod, the ensemble, the courier, each player and the hooks, and prints one line per check with the command that fixes it. `--json` prints the same checks for scripts and the panel: `{"checks":[{"name","state","detail","fix"}]}`. It exits 1 when a check fails. Until you run `make install`, it warns that the panel is not installed.

- **A post was not delivered.** Run `baton status`. A player gets posts only when it is idle or done. A blocked player gets nothing until you answer it in its terminal. If no courier runs, `status` prints the command that starts one.
- **An agent's `baton` fails with `Read-only file system` or `cannot start core`.** Its sandbox stopped it. A player that `--spawn` started runs `baton` as a command of its own; a chained one stays in the sandbox. A player you bound with `--terminal` was started without these flags (see Agents in a sandbox).
- **A new player does nothing after `--spawn`.** The first time Claude Code or Codex opens a folder, it may ask whether you trust it, and the agent does not read its brief until you answer in its terminal. A `worktree` player opens a new folder, so it can ask again. Open the player's terminal and answer; `baton` does not answer for you.
- **The courier is gone, or the ensemble was started with `--no-courier`.** Run the `hc run … baton courier --ensemble ID` command that `baton status` or `baton doctor` prints.
- **A commit or push is refused over a lease.** The check posts the holder a notice naming the files, at most once every 10 minutes for the same files. The stopped player shows under Needs you in the panel until the lease is gone. `baton status` shows who holds it. The holder can drop it with `baton unlease`, the conductor or you can free it with `baton lease break GLOB|NAME`, or it ends when its `--ttl` runs out. `--no-verify` skips the check.
- **`add --spawn --mode worktree` is refused.** Add `.worktrees/` to `.gitignore` and commit it.
- **"no ensemble is open" or "several ensembles are open".** Pass `--ensemble ID` or set `MAESTRO_ENSEMBLE`. `baton snapshot --json` lists the open ensembles and their ids under `ensembles`.
- **An agent's terminal ended.** `baton revive NAME` starts it again if `baton` started it. Otherwise run `baton remove NAME`, start the agent yourself, and `baton add NAME --terminal T`.
- **herdr-core cannot be reached.** Every command that reads the ensemble fails with exit 1, except the hooks, which warn after 5 seconds and let the change through.

## The panel

Open it from the command palette (any "Maestro:" command) or with `herdr-app do pane.split --direction right --mod maestro`.

It puts what needs you first: blocked agents, posts to you, idle players and ended terminals, each one step from its action. Below that are the ensemble with each player's status and the board, where `@name …` posts to players. Under 640 px it is one column. Wider, it shows three columns: needs you and the ensemble, the board, and the selected player's terminal preview, task, leases and diff. With no ensemble open, it offers to start one that you conduct or that an agent conducts. `?` lists the keys.

The panel shows the ensembles of the machine the shown space lives on, so a space on another machine brings that machine's ensembles. To keep one machine instead, pick it under ⋯ → Settings → Hub; the list holds this computer and the machines herdr has added. Only that machine needs `baton`, on its PATH or in `~/.local/bin`; the panel runs every command there, so a Windows or macOS window can watch ensembles on a Linux machine without a `baton` of its own. [docs/panel.md](docs/panel.md) has the design and the snapshot contract it reads.

## Cleaning up

### What Maestro writes

- Its `maestro-*` documents in herdr-core.
- The terminals it starts: agents and the courier.
- With `add --terminal`, the labels `maestro.crew` and `maestro.member` on your terminal. `remove` clears them.
- With `--spawn --mode worktree`, a worktree under `.worktrees/` and a branch `maestro/<ensemble>/<player>`.
- With `baton hook install`, `.git/hooks/pre-commit` and `pre-push`, renaming yours to `*.maestro-prev`. With `--claude`, an entry in `.claude/settings.local.json`, and that file in `.git/info/exclude` when `baton` created it.
- With `baton mod install`, the mod folder. herdr-app then docks the panel into the layout it shows.

### Removing it

`baton close` marks the ensemble closed and lists the player terminals still running, with the `hc kill` command for each. `--cleanup` also stops the courier and prints a `git worktree remove` command for each worktree a player used; it removes nothing itself. `--stop` also ends every player terminal baton started (`add --spawn`, `init --conductor`) and that still belongs to this ensemble and player. It asks you first; the conductor and other players are agents and are never asked, so they must add `--yes`. Terminals baton did not start are listed and left running, and so is a terminal that has since joined another ensemble, such as a player that started an ensemble of its own. If you closed the ensemble already, `baton close --cleanup` acts on the ensemble closed most recently that has a player at this terminal, or else the one closed last on this core, and says which ensemble that was. `--stop` takes only the first kind and otherwise asks for `--ensemble ID`, which picks any ensemble.

`baton close` never removes worktrees or deletes documents. To clean up fully:

1. Once the agents' work is saved, run `baton close --cleanup --stop`. It ends the agents `baton` started, after asking you, stops the courier and prints the `git worktree remove` commands. End the agents it lists as left running yourself, with the `hc kill` commands it prints.
2. If you closed the ensemble already, `baton close --cleanup` still works as described above; to end an agent with `baton kill NAME`, pass `--ensemble ID`, because `baton` no longer picks a closed ensemble by itself.
3. Run the `git worktree remove` commands it printed, then `git branch -D` each `maestro/<ensemble>/<player>` branch you no longer need.
4. Run `baton hook uninstall` in each repository where you installed hooks, and `baton hook uninstall --claude` if you installed that too.
5. Run `baton mod uninstall`. It removes the mod folder and takes the panel out of every herdr-app layout, so herdr-app does not fall back to its default layout over a panel that is gone.

The `maestro-*` documents stay in herdr-core; a closed ensemble is only marked closed.

## Development

`baton` uses only the Go standard library and builds as a static binary for Linux and macOS:

```sh
CGO_ENABLED=0 go build ./cmd/baton
make test       # go vet, go test -race, and the panel's node tests
```

The panel's own tests run with `node --test 'mod/test/*.test.js'`. `mod/dev/fake-baton` stands in for `baton` while you work on the panel: link it as `mods/maestro/bin/baton`, then `fake-baton use busy|needs|longpost|overflow|hostile|empty` picks a fixture, `fake-baton say NAME "@you …"` posts as a player, and `fake-baton log` lists the actions the panel ran.

[docs/design.md](docs/design.md) explains how `baton` stores the ensemble and talks to herdr-core, and how the tests run.

### End-to-end tests

```sh
go test -tags e2e ./e2e
```

The suite builds `baton` and a stand-in agent (`e2e/fakeagent`) once. Each test starts a herdr-core in its own `HC_SESSION`, with HOME and XDG folders in a temporary directory, and stops that core when the test ends. It then fails if any process of that core is still running. Every hc, baton and git call has a time limit, and each run first removes what an earlier, killed run left behind. The tests skip when `hc` is not on PATH. The core needs to create terminals, so the tests cannot run inside a sandbox that forbids that (such as an agent's bubblewrap sandbox).

The stand-in reports the OSC 7501 status written in its control file, such as `idle` or `blocked kind=permission msg=run npm test`. It works for a short turn on each input and echoes each line it gets as `> line`. `baton add --spawn` starts it under the names claude, codex, agy and pi: the test's login profile puts those names first on the core's PATH, so a real agent never starts.

To add a case, start from `crew(t)` in `e2e/baton_test.go`, or use the helpers in `e2e/harness_test.go`: `Start`, `Agent`, `Spawn` and `Set` for agents and their status; `Do`, `Try` and `Go` (in the background) for baton; `WaitScreen`, `WaitStatus` and `WaitState` to wait without sleeping; `Get` and `API` to ask the core directly; and `Repo` and `Git` for a repository. `TestCoreMatchesFake` checks the real core against what the in-memory fake assumes.
