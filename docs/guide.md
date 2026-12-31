# Using Maestro

## Prerequisites

- herdr with herdr-core, and `hc` on your PATH, or `BATON_HC` set to its path. `baton` was tested with hc 0.1.23.
- To start agents with `--spawn`, their CLIs on the PATH that herdr-core gives new terminals: `claude`, `codex`, `agy` or `pi`. herdr-core takes that PATH from your login shell.
- git, for worktree mode and the lease hooks.
- Go 1.27.5 and make, only when you build `baton` from a checkout.

## Install

The [README](../README.md#install) shows how to install a release. To build from a checkout instead:

```sh
make            # static builds for linux and darwin, amd64 and arm64, into mod/bin/
make install    # the panel mod, with this machine's baton in it
mkdir -p ~/.local/bin
cp mod/bin/baton-$(go env GOOS)-$(go env GOARCH) ~/.local/bin/baton
```

Make sure `~/.local/bin` is on your PATH, also in the login shell that herdr-core takes its PATH from: agents call `baton` by name.

`make` stamps each build with `v` and the version in the `VERSION` file, which `baton version` prints. A plain `go build` has no stamp and prints the version Go derived for the module.

`make install` runs `baton mod install`. That copies the `mod/` folder to `~/.config/herdr-app/mods/maestro/` (under `$XDG_CONFIG_HOME` when that is set) and puts the build for this machine at `bin/baton`. `make link` does the same with `--link`, so a new `make` takes effect without reinstalling. `baton mod uninstall` removes the folder, or only the link. Both commands touch only what `mod install` made.

## Using Maestro in scripts

For scripts, use `--ensemble ID`, `MAESTRO_ENSEMBLE` and `MAESTRO_PLAYER`.
To conduct from the terminal you are in, run `baton init --conduct-here --title T`. For an agent in another terminal, use `--conduct-terminal ID`.
See the [JSON schema](snapshot.schema.json) for command output formats.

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

By default, an ensemble holds up to four players, including the conductor. `init --max-players N` sets another limit, and later only you can change it, with `baton limit N`; a player that tries to add one more is told to ask you.

You can also build an ensemble by hand:

- `baton init --title T` starts an empty ensemble that you conduct.
- `baton add NAME --agent claude --spawn` starts a new agent in a new terminal.
- `baton add NAME --agent codex --terminal t7` binds an agent you already run in terminal t7.

`you` is the person at the keyboard. It is a valid recipient (`@you`), a valid conductor (`baton pass you`), and the sender of everything you post from a terminal that is not a player's.

## How it works

The ensemble's state lives in herdr-core shared documents named `maestro-*`, not in a database file, and `baton` is the only writer. Each write carries the version it read, so two writers never overwrite each other. Player status is not stored: herdr-core already knows whether each agent is idle, working, done or blocked, and Maestro reads it from there. `baton status` shows it per player, with the task the player holds and how many posts addressed to it have not been delivered yet; `baton snapshot --json` carries the same numbers as `task` and `undelivered`. [docs/design.md](design.md) lists the documents and the details.

### Delivery

1. A player runs `baton cue "@engineer the bag UI is yours"`. `@all` or `baton tutti` addresses everyone.
2. `baton` types the post into each recipient that is idle or done right now, or whose turn is over while background work it started runs on (`baton status` shows `background`; Claude Code only). For an idle one it asks herdr-core to send only if the agent is still idle. The core cannot check done, so for a done one `baton` reads the status again and then sends.
3. The courier delivers everything else. It is a terminal that `baton init` starts and herdr shows like any other. When a recipient becomes idle, done or `background`, the courier types what it has not received yet. It never types into a player that is blocked on a prompt, and herdr-core refuses such a send as well; `baton status` shows that player as blocked, and you answer it in its terminal. A done agent that starts a new turn in the instant after its status was read can get the post while it works.

Each player receives posts in order. If the sender crashes after typing a
post but before recording delivery, the courier may send it again. Once
delivery is recorded, closing the terminal won't trigger a resend.

`baton revive` includes the last five delivered posts in the new agent's
first message. Run `baton read --me` to see the full history.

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
- An agent already running can start an ensemble and conduct it: `baton init --conduct-here --title "Checkout revamp"`.
- Only the conductor or you can add, remove or revive players. A player starts in the ensemble's folder unless `--cwd` names another. While its agent starts, the player shows as starting; a start that stops without finishing turns gone after a minute, and `baton remove NAME` frees its seat.
- `baton pass senior` hands the baton to another player. The new conductor receives a post that says it conducts the ensemble now and tells it to run `baton status` and `baton read` to catch up. When you pass the baton on from a player, that player is told too, so it stops handing out work.
- `baton task give 4 design` hands task #4, open or claimed, to design. Only the conductor or you can give a task, and the post tells design, the previous owner and the conductor.
- `baton task reopen 4 --note "the totals are off"` moves a done task back to its owner with the reason as its note and tells the owner and the conductor. The reason replaces the note from `task done`; without `--note` the task has none. The owner, the conductor, you or a `readonly` player (a reviewer) can reopen a task.

You can start an ensemble from inside another one.

### Letting a running agent conduct

To hand an ensemble to an agent you already run, give its terminal ID, which `hc ls` lists:

```sh
baton init --title "Checkout revamp" --goal "Ship the new cart" --conduct-terminal t8
baton cue "@conductor Ship the new cart behind a flag. Run baton status and baton help, then plan the work."
```

In the panel's start form, choose **Who conducts → Existing** and pick the agent.
The list covers tabs across spaces on the selected hub. A background terminal
without a pane or a pane that has not reported an agent name stays off the list.
An agent working or waiting for input appears once it reports idle or done
and has no Maestro binding.

`init` sends the agent nothing, not even the goal, so it does nothing until you send that first cue. Say in the cue what you want, because the agent has not been told how an ensemble works.

- The agent must be idle or done, run on the same machine as the ensemble, and not belong to Maestro already. `baton` refuses any other terminal.
- The agent keeps its terminal, tab and folder. `--cwd` sets where new players work and does not move the conductor.
- `baton` did not start this agent, so it has no sandbox settings for `baton` (see [Agents in a sandbox](#agents-in-a-sandbox)). If its `baton` commands fail, change its sandbox yourself.
- `baton close` removes Maestro's labels from the terminal and leaves the agent running, even with `--stop`.

### Where new agents open

An agent that `baton` starts gets its own tab in a herdr space. The tab opens in the background, so the one you are looking at stays in front.

- From a terminal, the agent opens in that terminal's space. If the terminal has none, as with one started by `hc run`, `baton` looks through its parent terminals on the same machine and takes the first space it finds. It checks at most eight terminals, the calling one included. `--space ID` picks another space on the same machine: `baton add qa --agent codex --spawn --space ID`. `hc get TERMINAL` shows a terminal's space ID as the label `herdr.space`.
- From the panel, it opens in the space you are looking at when that space is on the panel's machine, and otherwise in the first space of that machine.
- When `baton` finds no space, the agent still runs, but herdr opens no tab for it. That happens when none of the terminals it checks has a `herdr.space` label. `baton status` shows the agent's terminal.
- `baton` does not check that the space exists. It only labels the terminal, and the herdr app opens the tab.
- The courier gets no tab. Find its terminal with `hc ls`.

### Planning tasks

Say which tasks must finish first, and what each one must achieve, when you add them:

```sh
baton task add "Checkout revamp"                       # task #1
baton task add "Build the cart reducer" --parent 1     # task #2
baton task add "Write the cart copy" --parent 1        # task #3
baton task add "Test the cart" --parent 1 --after 2 --after 3 \
  --accept "Cart totals match" --accept "An empty order shows a message"
baton task list
```

Task #4 waits for #2 and #3. Until both are done, `baton` refuses to assign, claim or finish it and names the first unfinished one. Once they are done, `baton task give 4 qa` hands it over.

- `--after ID` adds a prerequisite. Add tasks in order, because every ID must already exist.
- `--accept TEXT` adds a condition the work must meet. The player given the task sees the conditions, but `baton` does not check them. All conditions of a task together hold at most 2048 bytes, counting one for each line break between them.
- `--parent ID` groups a task under a larger one. A parent and its tasks do not wait for each other; use `--after` for that.
- Before you reopen a prerequisite, every task that depends on it must be open. Drop a claimed one with `baton task drop N`. For a done one, run `baton task reopen N` and then `baton task drop N`, because reopening gives it back to its owner.

#### Automatic assignment and review

Start with an ensemble that has a running courier, an engineer and a reviewer
named qa. Use the task numbers that `baton` prints. In this example the two
new tasks are #1 and #2. Set the review requirement before routing the work.

```sh
baton task add "Build the cart" --accept "The cart totals include tax"
baton task add "Check checkout" --after 1 --accept "Checkout uses the cart total"
baton review require 1 qa
baton task route 2 engineer
baton task route 1 engineer
```

You or the conductor can queue work for a particular agent. The courier
waits for that agent to be idle or done, with no claimed task, and for all
prerequisites to finish. A route needs acceptance criteria. You can cancel
a queued assignment with `baton task route 2 --clear`. For a claimed task,
talk to the owner before taking it back. A route applies to one assignment.
It does not follow a replacement terminal.

When the engineer runs `baton task done 1 --note "Tax tests pass"`, the
task stays claimed while qa checks the result. The review cue includes a
submission ID. Verify the work against the criteria before using the command
in that cue. Only approval unlocks #2. Without a reviewer, the owner's
completion is enough. Maestro never runs the text of an acceptance criterion
as a command.

The first rejection sends the work back with feedback. A second rejection
stops the cycle and asks you to decide. Use `baton review retry 1 --note
"Check the tax rate again"` to allow another round, or `baton review approve
1 --note "Verified the result"` to accept the evidence yourself.

The courier can continue while the panel is closed. It checks saved routes
and pending notifications when it starts again on the same core. If it stops,
follow [Troubleshooting](#troubleshooting). An automatically assigned task
that stalls for 30 minutes can get one reminder when its original agent is
available. Check **Needs you** if the agent still needs help. Maestro leaves
blocked prompts and terminal restarts to you.

#### Choosing a task source

When you start an ensemble, leave **Task source** on **Maestro** to add
tasks yourself. Maestro reads no files or services by default. To bring
in an existing plan, choose a source on the machine running baton.

- **Markdown** reads one `.md` file or a folder and its subfolders. A relative
  path starts at the ensemble repository. Absolute paths and `~/` work too.
  Select a folder of plans. The reader rejects symbolic links and limits a
  scan to 4,096 Markdown files, 1 MiB per file and 16 MiB total.
- **Muninn** reads a vault path using a [named profile](cli.md#task-sources)
  on that machine. Choose a profile and use **Test connection** to check
  access. **Browse** lets you select a folder or a single note. You can
  also type the full folder path or a note ending in `.md`.
  A request can read up to 256 notes within 30 seconds and 16 MiB of responses.

Select **Preview** and check the titles, dependencies and acceptance criteria
before starting. For an existing ensemble, open **Task source** under **Tasks**
or in the menu. You or the conductor can preview and import, reload or
disconnect. A changed plan needs a fresh preview. New tasks start unassigned.
A new agent conducting the ensemble receives the goal and a prompt to read
the imported plan.

Both readers understand unchecked boxes like `- [ ] Test the cart`.
Indent a box under another to group them. Give each box a unique title
within its file. Checked boxes and fenced code examples are skipped.

For dependencies, use one Markdown file per task. For example, put this
frontmatter in `Ship.md` beside a task card called `Build.md`.

```yaml
---
title: Ship the cart
dependencies: ["[[Build]]"]
acceptance: ["All checkout tests pass"]
---
```

Use `action`, or a `title` with `state: todo`, `parent`, `dependencies` or
`acceptance`. The reader uses the card in place of checkboxes in its body.
Use a unique file name or a path within the selected folder for links.
Missing, ambiguous or cyclic links stop the import. Completed cards
satisfy dependencies. The reader also accepts these board properties.

| Property | Example | Flag |
| --- | --- | --- |
| `project:board:parent` | `"[[Checkout revamp]]"` | `--parent 1` |
| `project:board:dependencies` | `["[[Cart reducer]]", "[[Cart copy]]"]` | `--after 2 --after 3` |
| `project:board:acceptance` | `["Cart totals match"]` | `--accept "Cart totals match"` |

Reload adds new tasks and preserves existing progress. Maestro matches
cards by path and checkboxes by file and title within the selected source.
Renaming a file or checkbox, changing the source path or switching profiles
can create new tasks. If a matching task has a different plan, the whole
import stops. Disconnecting keeps all tasks. Browsing lists names. Maestro reads note contents
on preview and import. It never writes back or closes tasks from file changes.

The optional [board bridge](../tools/board/README.md) has separate rules for
periodic imports and completion references. Use one importer per plan to
avoid duplicates.

Update every `baton` that writes to the ensemble before you use these flags: the one on your PATH, the one in the panel's folder, and the running courier, which you must end and start again. An older `baton` does not know the new fields. It ignores prerequisites, and can erase them from every task the next time it writes the ensemble.

## Workspaces

Each player works in one of three modes:

- `shared`: everyone edits the same checkout. Before changing files, a player takes a lease on them: `baton lease 'src/ui/**' --ttl 1h`. Paths are relative to the repository root, and a path outside it is never covered. `**` matches any number of folders, none included, so `src/ui/**` also covers `src/ui`; the other parts of a pattern follow Go's `path.Match`, and a pattern without wildcards covers that file or everything under that folder. `baton` refuses a lease when some path matches both it and a pattern another live player holds: with `src/**` held by impl, both `src/cart/**` and `src` are refused, but `docs/**` is not. A player may hold overlapping leases of its own.
- `worktree`: a player started with `--spawn` gets its own `git worktree` at `<repo>/.worktrees/maestro-<ensemble>-<player>`, on branch `maestro/<ensemble>/<player>`. `baton` refuses unless git ignores `.worktrees/` in that repository. For an agent you bind with `--terminal`, `--mode worktree` only records the mode; `baton` does not create a worktree or move the agent.
- `readonly`: for review and QA; the player is told not to edit, and `baton lease` refuses it.

The conductor or you can free a path someone else holds: `baton lease break 'src/ui/**'` releases that lease, and `baton lease break engineer` releases every lease engineer holds. Each holder gets a post on the board saying which leases were broken. If a player and a leased pattern share a name, add `--player` or `--glob`. As everywhere in baton, a terminal that does not belong to the ensemble acts as you, so it can break leases too.

### Enforcing leases with hooks

Leases are advisory while an agent edits. They are enforced when it commits and pushes, and for Claude Code before each edit.

`baton hook install` adds a `pre-commit` and a `pre-push` hook to the repository. They reject a commit or push that touches a path another live player holds. An existing hook is kept and still runs.

`baton init --conductor` and `baton add --spawn` for a `shared` player install these git hooks in the player's repository when they are missing, and the Claude Code hook too when a shared player runs Claude Code, and say so. `--no-hooks` skips this. Outside a git repository they say that leases stay advisory. Under `core.hooksPath` they install no git hooks and say so in one line, unless that folder's hooks already run `lease check`. With `--json`, `init` says it on standard error.

The hooks know who is committing from the terminal they run in (`HC_TERMINAL_ID`), or from `MAESTRO_PLAYER`. A commit from a terminal outside the ensemble, or from outside herdr, goes through unchecked.

If herdr-core does not answer within 5 seconds, the hooks warn and let the change through. `--no-verify` skips them.

These checks catch an agent's mistakes; they cannot stop an agent that means to get around them, because every player runs as you. Setting `MAESTRO_PLAYER` to the holder, or unsetting `HC_TERMINAL_ID` and `MAESTRO_PLAYER`, skips the check, `--no-verify` skips the hooks, and the hooks let changes through when herdr-core is down. The Claude Code hook sees only its edit tools, so an edit made in the shell (`sed -i`, `cat >`) gets past it.

`baton hook install --claude` adds the Claude Code hook to `.claude/settings.local.json`, which stops an edit to a leased file before it happens. It does not install the git hooks, so run it as well as `baton hook install`. Other agents get only the git hooks. `baton hook uninstall` and `baton hook uninstall --claude` remove what each install added. [docs/design.md](design.md) covers the details.

## One machine per ensemble

An ensemble lives on the herdr-core of the machine where it was created, and every player runs on that machine. `baton add --terminal` refuses a terminal on another machine (`laptop/t3`), because an agent there could not reach the ensemble to post or lease. To work with agents on another machine, start a separate ensemble there.

## Troubleshooting

Start with `baton doctor`. It checks `hc`, the core, the mod, the ensemble, the courier, each player and the hooks, and prints one line per check with the command that fixes it. `--json` prints the same checks for scripts and the panel: `{"checks":[{"name","state","detail","fix"}]}`. It exits 1 when a check fails. Until you run `make install`, it warns that the panel is not installed.

- **A post was not delivered.** Run `baton status`. A player gets posts only when it is idle, done or `background`. A blocked player gets nothing until you answer it in its terminal. If no courier runs, `status` prints the command that starts one.
- **An agent's `baton` fails with `Read-only file system` or `cannot start core`.** Its sandbox stopped it. A player that `--spawn` started runs `baton` as a command of its own; a chained one stays in the sandbox. A player you bound with `--terminal` was started without these flags (see Agents in a sandbox).
- **A new player does nothing after `--spawn`.** The first time Claude Code or Codex opens a folder, it may ask whether you trust it, and the agent does not read its brief until you answer in its terminal. A `worktree` player opens a new folder, so it can ask again. Open the player's terminal and answer; `baton` does not answer for you.
- **The courier is gone, or the ensemble was started with `--no-courier`.** Run the `hc run … baton courier --ensemble ID` command that `baton status` or `baton doctor` prints. After you update `baton`, a courier that is already running keeps the old version until you end it and start it again; queued posts wait in the log meanwhile.
- **A commit or push is refused over a lease.** The check posts the holder a notice naming the files, at most once every 10 minutes for the same files. The stopped player shows under Needs you in the panel until the lease is gone. `baton status` shows who holds it. The holder can drop it with `baton unlease`, the conductor or you can free it with `baton lease break GLOB|NAME`, or it ends when its `--ttl` runs out. `--no-verify` skips the check.
- **`add --spawn --mode worktree` is refused.** Add `.worktrees/` to `.gitignore` and commit it.
- **"no ensemble is open" or "several ensembles are open".** Pass `--ensemble ID` or set `MAESTRO_ENSEMBLE`. `baton snapshot --json` lists the open ensembles and their ids under `ensembles`.
- **An agent's terminal ended.** `baton revive NAME` starts it again if `baton` started it. Otherwise run `baton remove NAME`, start the agent yourself, and `baton add NAME --terminal T`.
- **herdr-core cannot be reached.** Every command that reads the ensemble fails with exit 1, except the hooks, which warn after 5 seconds and let the change through.

## The panel

Open it from the command palette (any "Maestro:" command) or with `herdr-app do pane.split --direction right --mod maestro`.

Start with **Needs you** to find blocked players, questions and lease
conflicts. Select a player to address a cue to them, or type `@name`
followed by a message. Press `?` for keyboard shortcuts.

Choose **Full screen** to open three tabs, with **Needs you** above them all:

- **Tasks** (`1`): how the work is going. **Graph** shows what waits for what,
  and **List** is where you add, give, drop or reopen a task.
- **Stage** (`2`): who is doing what. Select a player and choose **More** to
  see their terminal preview, file leases and **Show diff** action.
- **Cues** (`3`): what was said.

By default, the panel follows the machine hosting your current space.
Pick a specific machine in **Settings → Hub** to keep watching it when
you switch spaces. Only the hub needs `baton` on its PATH or in
`~/.local/bin`. See [Panel design](panel.md) for the snapshot format.

## Cleaning up

### What Maestro writes

- Its `maestro-*` documents in herdr-core.
- The terminals it starts: agents and the courier.
- With `add --terminal`, the labels `maestro.ensemble` and `maestro.player` on your terminal. `init --conduct-here` and `--conduct-terminal` add them too. `remove` and `close` clear them.
- With `--spawn --mode worktree`, a worktree under `.worktrees/` and a branch `maestro/<ensemble>/<player>`.
- With `baton hook install`, `.git/hooks/pre-commit` and `pre-push`, renaming yours to `*.maestro-prev`. With `--claude`, an entry in `.claude/settings.local.json`, and that file in `.git/info/exclude` when `baton` created it.
- With `baton mod install`, the mod folder. herdr-app then docks the panel into the layout it shows.

### Removing it

`baton close` marks the ensemble closed and lists the player terminals still running, with the `hc kill` command for each. `--cleanup` also stops the courier and prints a `git worktree remove` command for each worktree a player used; it removes nothing itself. `--stop` also ends every player terminal baton started (`add --spawn`, `init --conductor`) and that still belongs to this ensemble and player. It asks you first; the conductor and other players are agents and are never asked, so they must add `--yes`. Terminals baton did not start are listed and left running, and so is a terminal that has since joined another ensemble, such as a player that started an ensemble of its own. If you closed the ensemble already, `baton close --cleanup` acts on the ensemble closed most recently that has a player at this terminal, or else the one closed last on this core, and says which ensemble that was. `--stop` takes only the first kind and otherwise asks for `--ensemble ID`, which picks any ensemble.

`baton close` never removes worktrees or deletes documents. To clean up fully:

1. Once the agents' work is saved, run `baton close --cleanup --stop`. It ends the agents `baton` started, after asking you, stops the courier and prints the `git worktree remove` commands. End the agents it lists as left running yourself, with the `hc kill` commands it prints.
2. If you closed the ensemble already, `baton close --cleanup` still works as described above; to end an agent with `baton kill NAME`, pass `--ensemble ID`, because `baton` no longer picks a closed ensemble by itself.
3. Run the `git worktree remove` commands it printed, then `git branch -d` each `maestro/<ensemble>/<player>` branch you no longer need.
4. Run `baton hook uninstall` in each repository where you installed hooks, and `baton hook uninstall --claude` if you installed that too.
5. Run `baton mod uninstall`. It removes the mod folder and takes the panel out of every herdr-app layout, so herdr-app does not fall back to its default layout over a panel that is gone.

The `maestro-*` documents stay in herdr-core; a closed ensemble is only marked closed.
