# Maestro

Maestro lets several coding agents work as one crew inside [herdr](https://github.com/herdrdev). Claude Code, Codex, Antigravity, pi and others join the same crew, share one board, and wake each other with `@name`. Any member can lead the crew, and the lead can hand the role to another member at any time. You can also lead it yourself.

Maestro has two parts:

- `baton`, a single Go binary. Agents, the panel and you all change the crew through it. It is the only writer.
- A herdr-app mod that will draw the crew: who is working, who is waiting for you, the board, tasks, leases and diffs. The panel will only read; every button will run `baton`.

The name comes from an orchestra: the maestro cues each player, and `baton pass` hands the lead on like a relay baton.

> Status: early, nothing is released yet. Built: crews, members started in new terminals or bound to running ones, posts and delivery, the courier, leases with git and Claude Code hooks, tasks, `wait`, `snapshot`, `peek`, `diff`, `kill`, `revive`, `close`, and members on other machines with outboxes. Not yet: the panel mod.

## Prerequisites

- herdr with herdr-core, and `hc` on your PATH, or `BATON_HC` set to its path. `baton` was tested with hc 0.1.23.
- To start agents with `--spawn`, their CLIs on the PATH that herdr-core gives new terminals: `claude`, `codex`, `agy` or `pi`. herdr-core takes that PATH from your login shell.
- git, for worktree mode and the lease hooks.
- Go 1.27, to build `baton`.

## Install

Until the panel mod is merged, the install is the `baton` binary itself:

```sh
make            # static builds for linux and darwin, amd64 and arm64, into mod/bin/
mkdir -p ~/.local/bin
cp mod/bin/baton-$(go env GOOS)-$(go env GOARCH) ~/.local/bin/baton
```

Make sure `~/.local/bin` is on your PATH, also in the login shell that herdr-core takes its PATH from: agents call `baton` by name.

`make` stamps each build with `git describe`, which `baton version` prints.

Once the panel is merged, `make install` runs `baton mod install`. That copies the `mod/` folder to `~/.config/herdr-app/mods/maestro/` (under `$XDG_CONFIG_HOME` when that is set) and puts the build for this machine at `bin/baton`. `make link` does the same with `--link`, so a new `make` takes effect without reinstalling. `baton mod uninstall` removes the folder, or only the link. Both commands touch only what `mod install` made.

To put `baton` on another machine that this core has added with `hc machine add`:

```sh
baton install-remote laptop
```

It runs `uname -sm` there and picks the matching build. It writes the build to `~/.local/bin/baton`, makes it executable and runs `baton version` there to check it. When `~/.local/bin/baton` already exists and is some other program, it stops without writing anything.

## Your first crew

In a herdr terminal, in the repository the crew will work on:

```sh
baton init --shape pair --title "Checkout revamp" --goal "Ship the new cart behind a flag"
baton status
baton cue "@lead start with the cart reducer"
baton read
baton peek impl
baton kill impl
baton kill lead
baton close --cleanup
```

1. `init --shape pair` starts two agents in new terminals: `lead` and `impl`, both Claude Code, plus a courier terminal. It posts the goal to the lead. `--shape trio` adds a read-only reviewer on Codex. Both agents edit this checkout; run `baton hook install` so a commit that touches the other's leased files is refused.
2. `status` shows each member, its terminal and status, the lead and the leases.
3. `cue` posts to the lead. Every post starts with one or more `@name`.
4. `read` lists the posts. The lead will post to `@you` when it needs a decision.
5. `peek impl` shows the implementer's recent screen; `baton diff impl --stat` shows what it changed.
6. `kill` ends each agent's terminal once its work is saved, and `close --cleanup` closes the crew and stops its courier. "Cleaning up" lists what else to remove.

You can also build a crew by hand:

- `baton init --title T` starts an empty crew that you lead.
- `baton add NAME --agent claude --spawn` starts a new agent in a new terminal.
- `baton add NAME --agent codex --terminal t7` binds an agent you already run in terminal t7.

An agent can also start a crew and lead it itself: `baton init --lead-self --name pm --agent claude`.

`you` is the person at the keyboard. It is a valid recipient (`@you`), a valid lead (`baton pass you`), and the sender of everything you post from a terminal that is not a member's.

## How it works

The crew's state lives in herdr-core shared documents named `maestro-*`, not in a database file, and `baton` is the only writer. Each write carries the version it read, so two writers never overwrite each other. Member status is not stored: herdr-core already knows whether each agent is idle, working, done or blocked, and Maestro reads it from there. [docs/design.md](docs/design.md) lists the documents and the details.

### Delivery

1. A member runs `baton cue "@engineer the bag UI is yours"`. `@all` or `baton tutti` addresses everyone.
2. `baton` types the post into each recipient that is idle or done right now.
3. The courier delivers everything else. It is a terminal that `baton init` starts and herdr shows like any other. When a recipient becomes idle or done, the courier types what it has not received yet. It never types into a member that is blocked on a prompt; `baton status` shows that member as blocked, and you answer it in its terminal.

A post is delivered once, even when the writer and the courier race.

### Long posts

A post longer than 600 bytes is stored in full. The recipient's terminal receives only a short line:

```text
[maestro #123 from pm, 4.2 KB] Review the cart refactor plan. Read it: baton read 123
```

This keeps terminals readable and lets the agent read the body when it is ready. `baton read 123` prints the whole post.

## Leading the crew

- An agent starts a crew and leads it: `baton init --lead-self --title "Checkout revamp"`.
- You start a crew and lead it yourself, or start a pair or trio whose lead is a new agent (`--shape`).
- `baton pass senior` hands the lead to another member. The new lead receives a post that says it leads the crew now and tells it to run `baton status` and `baton read` to catch up.

Unlike Claude Code's own agent teams, the lead can change at any time, and a crew can be started from inside another one.

## Workspaces

Each member works in one of three modes:

- `shared`: everyone edits the same checkout. Before changing files, a member takes a lease on them: `baton lease 'src/ui/**' --ttl 1h`.
- `worktree`: a member started with `--spawn` gets its own `git worktree` at `<repo>/.worktrees/maestro-<crew>-<member>`, on branch `maestro/<crew>/<member>`. `baton` refuses unless git ignores `.worktrees/` in that repository. For an agent you bind with `--terminal`, `--mode worktree` only records the mode; `baton` does not create a worktree or move the agent.
- `readonly`: for review and QA; the member is told not to edit.

### Enforcing leases with hooks

Leases are advisory while an agent edits. They are enforced when it commits and pushes, and for Claude Code before each edit.

`baton hook install` adds a `pre-commit` and a `pre-push` hook to the repository. They reject a commit or push that touches a path another live member holds. An existing hook is kept and still runs.

The hooks know who is committing from the terminal they run in (`HC_TERMINAL_ID`), or from `MAESTRO_MEMBER`. A commit from a terminal outside the crew, or from outside herdr, goes through unchecked.

If herdr-core does not answer within 5 seconds, the hooks warn and let the change through. `--no-verify` skips them.

`baton hook install --claude` adds the Claude Code hook to `.claude/settings.local.json`, which stops an edit to a leased file before it happens. It does not install the git hooks, so run it as well as `baton hook install`. Other agents get only the git hooks. `baton hook uninstall` and `baton hook uninstall --claude` remove what each install added. [docs/design.md](docs/design.md) covers the details.

## Several machines

A crew lives on one core, its hub: the machine where it was created. Members can run on any machine that the hub has added with `hc machine add`.

- Put `baton` on that machine first: `baton install-remote laptop`.
- Start a member there from the hub: `baton add tester --agent codex --spawn --on laptop --mode worktree --cwd /home/me/shop`. Remote members cannot share the hub's checkout, so they use `worktree` or `readonly` mode, and `--cwd` must be an absolute folder on that machine.
- Such a member gets `MAESTRO_OUTBOX=1`. Its writes (`cue`, `tutti`, `lease`, `unlease`, `pass`, `task add|claim|done|drop`) print "Queued #n for the hub", and `baton` writes them to an outbox document on that machine.
- The hub's courier collects the outbox and applies each op once, in order.
- An op the hub refuses, such as a lease someone else took first, is typed into the member's terminal.
- The hub copies the crew, the posts and the cursors to the member's core, so `baton read` and `baton status` there read a local copy.
- A machine that has the hub added can instead work on the hub directly: set `MAESTRO_HUB` to the hub's machine name.
- Leases still apply, and the hooks run on each machine.

## Command line

`baton help` lists every command; `baton CMD -h` lists all of its flags. The ones you use most:

```text
baton init --shape pair|trio --title T --goal G     start a crew of new agents
baton add NAME --agent A --spawn | --terminal T      add a member
baton cue "@name text"        baton read [N] [--me]
baton status                  baton peek NAME
baton task add "title" --to NAME | claim N | done N
baton lease GLOB [--ttl 1h]   baton unlease [GLOB]
baton kill | revive | remove NAME
baton close [--cleanup]       baton doctor
```

Commands that act on a crew take `--crew ID`. Without it, `baton` uses `MAESTRO_CREW`, then the crew whose member runs in this terminal, then the only open crew. When several crews are open, `snapshot` and `wait --changed` pick the newest one instead of failing. `baton` acts as `MAESTRO_MEMBER`, else the member at this terminal, else you.

Agents started with `--spawn` get a first message that tells them how to work in the crew. An agent you bind with `--terminal` is told nothing, so tell it yourself, for example to run `baton help` and `baton read --me`. Maestro does not write to any agent's own configuration (`~/.claude`, `~/.codex`, `~/.gemini` and so on).

`--spawn` knows four agents. Each starts with its first message as the last argument; `--model M` adds `--model M`:

| `--agent` | Command |
| --- | --- |
| `claude` | `claude [--model M] BRIEF` |
| `codex` | `codex [--model M] BRIEF` |
| `agy` | `agy [--model M] -i BRIEF` |
| `pi` | `pi [--model M] BRIEF` |

`baton init --json` prints one JSON object on stdout: `{crew, title, lead, members, courier}`. Warnings go to stderr, such as a courier that did not start or a terminal that could not be labeled, so read stderr as well. If a step fails after the agents are running, the JSON is still printed and the exit code is non-zero.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Done |
| 1 | An error, including a core that cannot be reached, a usage error, a commit or push refused over a lease, and a failed `baton doctor` check |
| 2 | An unknown command, a `baton lease check` usage error, or a Claude Code tool call blocked over a lease (Claude Code blocks only on exit 2) |
| 3 | `wait`, `wait --changed` or `outbox wait` timed out |

### Environment variables

| Variable | Meaning |
| --- | --- |
| `MAESTRO_CREW` | The crew to use when `--crew` is not given. `--spawn` sets it for its agents. |
| `MAESTRO_MEMBER` | Who `baton` acts as, and who the hooks check. `--spawn` sets it for its agents. |
| `MAESTRO_HUB` | The machine name of the crew's hub. Document and terminal calls go to that core. Agents started with `--spawn` run on the hub or, with `--on`, on a machine the hub added, so they do not need it. |
| `MAESTRO_OUTBOX` | `1` queues writes in this member's outbox for the hub to collect. It needs `MAESTRO_MEMBER`. `--spawn --on` sets it. |
| `MAESTRO_REMOTE_BATON` | `baton`'s path on other machines, for the courier and `--spawn --on`. The default is `~/.local/bin/baton` there if it exists, else `baton`. |
| `BATON_HC` | The `hc` to run, when it is not `hc` on your PATH. The courier inherits it. |
| `HC_TERMINAL_ID` | Set by herdr in each terminal. `baton` uses it to find the member at this terminal, and `--lead-self` needs it. Under `MAESTRO_HUB` it is ignored; set `MAESTRO_MEMBER`. |

## Troubleshooting

Start with `baton doctor`. It checks `hc`, the core, the mod, the crew, the courier, each member, other machines and the hooks, and prints one line per check with the command that fixes it. `--json` prints the same checks for scripts. Until the panel is merged, expect a warning that the mod is not installed.

- **A post was not delivered.** Run `baton status`. A member gets posts only when it is idle or done. A blocked member gets nothing until you answer it in its terminal. If no courier runs, `status` prints the command that starts one.
- **The courier is gone, or the crew was started with `--no-courier`.** Run the `hc run … baton courier --crew ID` command that `baton status` or `baton doctor` prints.
- **A commit or push is refused over a lease.** `baton status` shows who holds it. The holder can drop it with `baton unlease`, or it ends when its `--ttl` runs out. `--no-verify` skips the check.
- **`add --spawn --mode worktree` is refused.** Add `.worktrees/` to `.gitignore` and commit it.
- **"no crew is open" or "several crews are open".** Pass `--crew ID` or set `MAESTRO_CREW`. `baton snapshot --json` lists the open crews and their ids under `crews`.
- **An agent's terminal ended.** `baton revive NAME` starts it again if `baton` started it. Otherwise run `baton remove NAME`, start the agent yourself, and `baton add NAME --terminal T`.
- **herdr-core cannot be reached.** Every command that reads the crew fails with exit 1, except the hooks, which warn after 5 seconds and let the change through.

## The panel

The panel is not built yet. [docs/panel.md](docs/panel.md) is its design and its contract with `baton`.

## Cleaning up

### What Maestro writes

- Its `maestro-*` documents in herdr-core.
- The terminals it starts: agents and the courier.
- With `add --terminal`, the labels `maestro.crew` and `maestro.member` on your terminal. `remove` clears them.
- With `--spawn --mode worktree`, a worktree under `.worktrees/` and a branch `maestro/<crew>/<member>`.
- With `baton hook install`, `.git/hooks/pre-commit` and `pre-push`, renaming yours to `*.maestro-prev`. With `--claude`, an entry in `.claude/settings.local.json`, and that file in `.git/info/exclude` when `baton` created it.
- With `baton install-remote`, `~/.local/bin/baton` on that machine.
- With `baton mod install`, the mod folder.

### Removing it

`baton close --cleanup` closes the crew and stops its courier. It does not end the agents, remove worktrees or delete documents. To clean up fully:

1. Before closing, end each agent `baton` started with `baton kill NAME`, once its work is saved. If the crew is already closed, pass `--crew ID`, because `baton` no longer picks a closed crew by itself.
2. Run `baton close --cleanup`.
3. Run the `git worktree remove` commands it printed, then `git branch -D` each `maestro/<crew>/<member>` branch you no longer need.
4. Run `baton hook uninstall` in each repository where you installed hooks, and `baton hook uninstall --claude` if you installed that too.
5. Remove `~/.local/bin/baton` on other machines.

The `maestro-*` documents stay in herdr-core; a closed crew is only marked closed.

## Development

`baton` uses only the Go standard library and builds as a static binary for Linux and macOS:

```sh
CGO_ENABLED=0 go build ./cmd/baton
go test ./...
```

[docs/design.md](docs/design.md) explains how `baton` stores the crew and talks to herdr-core, and how the tests run.
