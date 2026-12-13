# Maestro

Maestro lets several coding agents work as one crew inside [herdr](https://github.com/herdrdev). Claude Code, Codex, Antigravity, pi and others join the same crew, share one board, and wake each other with `@name`. Any member can lead the crew, and the lead can hand the role to another member at any time. You can also lead it yourself from the panel.

Maestro has two parts:

- `baton`, a single Go binary. Agents, the panel and you all change the crew through it. It is the only writer.
- A herdr-app mod that draws the crew: who is working, who is waiting for you, the board, tasks, leases and diffs. The panel only reads; every button runs `baton`.

The names come from an orchestra. The maestro does not play; it reads the score and cues each player. The baton is also a relay baton: `baton pass` hands the lead to someone else.

> Status: early. `baton` can start a crew, add members or start them in new terminals, post and deliver, read, pass the lead, take leases and install the git and Claude Code hooks. `baton init` also starts a courier terminal that delivers posts as members go idle, and `baton wait` blocks until new posts arrive. Remote outboxes and the panel come next. Nothing is released yet.

## How it works

The board lives in herdr-core shared documents (`doc.get` and `doc.set`), not in a database file. A document is versioned JSON of at most 1 MiB. A write must carry the version it read, so two writers never overwrite each other silently, and every write emits an event that `hc events --doc` can follow. Maestro needs no daemon of its own, no database file, and no write access outside the agent's working folder.

One crew uses these documents:

| Document | Holds |
| --- | --- |
| `maestro-index` | The crews on this core and where each one lives |
| `maestro-<id>` | Goal, members, lead, tasks and leases |
| `maestro-<id>-log-0001`, `-0002`, … | Posts, at most 200 posts or 512 KB per segment |
| `maestro-<id>-att-<seq>` | The full body of a long post |
| `maestro-<id>-cur` | How far delivery has got for each member |
| `maestro-<id>-out-<member>` | A remote member's outbox (see "Several machines") |
| `maestro-<id>-mirror` | On the hub: which version of each document was copied to each machine |
| `maestro-<id>-applied` | On the hub: the last outbox op applied from each remote member, and the ones that failed |

Splitting the log keeps each write small: a new post rewrites only the last segment.

Member status is not stored. herdr-core already knows whether each agent is idle, working, done or blocked (OSC 7501), and Maestro reads it from there. `baton status` shows it per member, with the task the member holds and how many posts addressed to it have not been delivered yet; `baton snapshot --json` carries the same numbers as `task` and `undelivered`.

### Delivery

1. A member runs `baton cue "@engineer the bag UI is yours"`. `baton` reads the last segment, assigns the next sequence number and writes it back with the version it read, retrying on conflict. `@all` or `baton tutti` addresses everyone.
2. The writer then tries to deliver at once with `hc send --if idle` to each recipient that is idle or done.
3. A courier terminal, which herdr shows like any other, follows the documents. When a recipient becomes idle or done it sends what is still undelivered and moves that member's cursor. It never types into a member that is blocked on a permission prompt; the panel shows a "waiting for you" banner instead.

Because both the writer and the courier move the cursor with a versioned write, a post is delivered once even when they race.

### Long posts

A post longer than 600 bytes is stored in full in `maestro-<id>-att-<seq>`. The recipient's terminal receives only a short line:

```text
[maestro #123 from pm, 4.2 KB] Review the cart refactor plan. Read it: baton read 123
```

This keeps terminals readable, avoids pasting kilobytes into a prompt, and lets the agent read the body when it is ready. `baton read 123` prints the whole post.

To follow the board from a plain terminal, `baton log` prints the newest 50 posts, one line each and oldest first: `#12 10:41 pm -> engineer: the cart is yours`. A long post ends with `[long, 4.2 KB: baton read 123]`. `--from`, `--to` (which counts `@all`; `--to all` shows only `@all` posts; a removed member's name still filters, with a note, but leaves out `@all` posts), `--since`, `--grep` and `-n` narrow it, and a post from another day shows its date, and `--json` prints the posts as `baton read --json` does. It reads only the log segments it shows.

## Leading the crew

- An agent starts a crew and leads it: `baton init --lead-self --title "Checkout revamp"`.
- You start it from the panel, and then either lead it yourself or name a member as lead.
- `baton pass senior` hands the lead to another member. The new lead receives the crew state and the open tasks.

Claude Code's own agent teams fix the lead when the team starts and do not allow nesting. Maestro allows both changing the lead and starting a crew from inside another one.

## Workspaces

Each member works in one of three modes:

- `shared`: everyone edits the same checkout. Before changing files, a member takes a lease on them: `baton lease 'src/ui/**' --ttl 1h`.
- `worktree`: each member gets its own `git worktree` at `<repo>/.worktrees/maestro-<crew>-<member>`, on branch `maestro/<crew>/<member>`. `baton` refuses unless git ignores `.worktrees/` in that repository.
- `readonly`: for review and QA; the member is told not to edit.

### Enforcing leases with hooks

Leases are advisory while an agent edits. They are enforced when it commits and pushes, and for Claude Code before each edit.

`baton hook install` adds a `pre-commit` and a `pre-push` hook to the repository. The `pre-commit` hook runs `baton lease check --staged`, which reads the staged paths (`git diff --cached --name-only -z`) and rejects the commit when a path is leased by another live member. The `pre-push` hook runs `baton lease check --push`, which reads the refs git is about to push from its standard input, lists the files changed by the commits the remote does not have yet (for a new branch, the commits no remote branch has; deleting a branch pushes nothing), and rejects the push when one of them is leased by another live member. The hooks know who is committing or pushing from the terminal they run in (`HC_TERMINAL_ID`), or from `MAESTRO_MEMBER` when that is set. A commit or push from a terminal that is not in the crew, or from outside herdr, goes through unchecked, so the hooks do not get in your own way. If herdr-core cannot be reached, or does not answer within 5 seconds, the hooks warn and let the change through.

Details that matter:

- An existing `pre-commit` or `pre-push` hook is kept. `baton` renames it to `pre-commit.maestro-prev` or `pre-push.maestro-prev` and calls it first, with the same arguments and standard input. If `core.hooksPath` is set (Husky and similar tools), `baton hook install` prints the lines to add to those hooks instead of changing them.
- Worktrees share the repository's hooks folder, so one install covers every worktree. In `worktree` mode the check passes, because each member commits only its own tree.
- A shared checkout also shares one index, so one agent can stage another's files. The hook checks every staged path, not only the ones the committer edited.
- `git commit --no-verify` and `git push --no-verify` skip the hooks. The push check uses the leases held at push time, not the ones held when the commits were made.
- The lead or you can free a path someone else holds: `baton lease break 'src/ui/**'` releases that lease, and `baton lease break engineer` releases every lease engineer holds. Each holder gets a post on the board saying which leases were broken. If a member and a leased pattern share a name, add `--member` or `--glob`. A remote member cannot queue `lease break`; run it on the hub. As everywhere in baton, a terminal that is not a member of the crew acts as you, so it can break leases too.
- The first push from a clone that has no remote-tracking branches at all checks every commit in its history, because none of them is known to be on a remote yet.
- `baton hook uninstall` removes both hooks and restores the ones it kept. With `core.hooksPath` set, remove the lines you added there yourself.

For Claude Code, `baton hook install --claude` adds a `PreToolUse` hook for `Edit`, `Write`, `MultiEdit` and `NotebookEdit` to the repository's `.claude/settings.local.json`, so a conflict is caught before the edit rather than at commit time. It merges into the file and leaves every other setting alone; it never writes `settings.json`, which teams usually commit. The hook runs `baton lease check --tool`, which reads the hook input on standard input, takes `tool_input.file_path` (or `notebook_path`), makes it relative to the root of the repository that holds the file, and blocks the tool call with exit code 2 and the reason on standard error when another member holds the path. The hook only checks files in the repository that installed it, so an edit in another repository goes through. If `baton` creates `settings.local.json`, it also adds the file to `.git/info/exclude`, because the file holds the path to `baton`; Claude Code ignores the files it creates the same way. `baton hook uninstall --claude` removes only the entry it added and leaves the rest of the file, even if that is now `{}`. Other agents get only the git hooks.

## Several machines

A crew lives on one core, its hub: the machine where it was created. Members can run on any machine that the hub has added with `hc machine add`.

- The hub starts remote members with `hc run --on <machine>` and delivers to them at `<machine>/t7`.
- A remote member writes to the hub directly when its own machine has the hub added (`MAESTRO_HUB=<name>`, then `doc.set` with `on`).
- When it cannot reach the hub, which is common for a laptop that the hub reaches over SSH but not the other way round, `baton` writes to an outbox document on the member's own core. The hub's courier collects it by running `baton outbox wait` on that machine through `hc exec --on`. That call blocks on the remote core's document events and returns when the outbox changes, so the hub waits on the existing SSH line instead of polling.
- In that case the hub also copies the crew document, the log, long posts and the cursors to the member's core under the same names, sending only what changed, so `baton read` and `baton status` there read a local copy. The hub starts such a member with `MAESTRO_OUTBOX=1` and `MAESTRO_MEMBER`; then `cue`, `tutti`, `lease`, `unlease`, `pass` and `task add|claim|done|drop` print "Queued #n for the hub", commands that would change the copy in other ways (`init`, `close`, `kill`, `revive`, `remove`, `courier`, and `diff`, whose folders are the hub's) refuse to run there, and the hub applies each op once, in order, even if it crashes halfway. An op the hub refuses, such as a lease someone else took first, is recorded and typed into the member's terminal.
- Remote members cannot share a checkout with the hub, so they use `worktree` or `readonly` mode. Leases still apply, and the hooks run on each machine.
- The panel can run on any machine that has the hub added; it reads with `on`.

`hc events` cannot follow another machine's documents, which is why the outbox uses a remote blocking call. The hub does hear remote members' status through `machine/t7`: with a second local core added as a machine, a post reached the remote member about a second after it went idle.

## Command line

```text
baton init --title T [--goal G] [--lead-self --name N --agent A] [--no-courier] [--json]
baton init --shape pair|trio --title T --goal G [--agent-lead A] [--agent-impl A] [--agent-review A] [--cwd DIR] [--json]
baton add NAME --agent A [--role R] [--mode shared|worktree|readonly] [--terminal T]
baton add NAME --agent A --spawn [--cwd DIR] [--on MACHINE [--remote-baton PATH]] [--model M]
baton cue "@a @b text"        baton tutti "text"
baton read [N] [--me] [--since N] [--json]
baton log [--from NAME] [--to NAME] [--since N] [--grep TEXT] [-n 50] [--json]
baton status                  baton pass NAME
baton lease GLOB [--ttl D]    baton unlease [GLOB]
baton lease break GLOB|NAME [--member|--glob]
baton hook install|uninstall [--claude]
baton lease check --staged|--push|--tool
baton wait [--since N] [--me] baton wait --changed TOKEN
baton courier [--remote-baton PATH]    baton outbox wait
baton task add|claim|done|drop|list    baton snapshot [--json]
baton diff NAME [--stat]      baton kill NAME [--force]
baton revive NAME             baton remove NAME
baton peek NAME [--lines N] [--json]
baton install-remote MACHINE [--from MOD]
baton close [--cleanup] [--stop [--yes]]
baton doctor [--json]
```

`baton doctor` checks `hc`, the core, the installed mod and its `baton`, and then, for the crew, the courier, every member's terminal, the `baton` on each remote machine and the lease hooks when a member works in shared mode. It prints one line per check, `ok`, `warn` or `fail`, with the command that fixes it. It exits 1 when a check fails, and `--json` gives the panel `{"checks":[{"name","state","detail","fix"}]}`.

Every command takes `--crew ID`. Without it, `baton` uses `MAESTRO_CREW`, then the crew whose member runs in this terminal, then the only open crew. It acts as `MAESTRO_MEMBER`, else the member at this terminal, else you. Agents learn the commands from their first brief and from `baton help`. Maestro does not write to any agent's own configuration (`~/.claude`, `~/.codex`, `~/.gemini` and so on).

`baton close` marks the crew closed and lists the member terminals still running, with the `hc kill` command for each. `--cleanup` also stops the courier and prints a `git worktree remove` command for each worktree a member used; it removes nothing itself. `--stop` also ends every member terminal baton started (`add --spawn`, `init --shape`) and that still belongs to this crew and member. It asks you first; the lead and other members are agents and are never asked, so they must add `--yes`. Terminals baton did not start are listed and left running, and so is a terminal that has since joined another crew, such as a member that started a crew of its own. If you closed the crew already, `baton close --cleanup` acts on the crew closed most recently that has a member at this terminal, or else the one closed last on this core, and says which crew that was. `--stop` takes only the first kind and otherwise asks for `--crew ID`, which picks any crew.

`baton init --json` prints one JSON object on stdout: `{crew, title, lead, members, courier}`. Warnings go to stderr, such as a courier that did not start or a terminal that could not be labeled, so read stderr as well. If a step fails after the agents are running, the JSON is still printed and the exit code is non-zero.

## The panel

Open it from the command palette (any "Maestro:" command) or with `herdr-app do pane.split --direction right --mod maestro`.

It puts what needs you first: blocked agents, posts to you, idle members and ended terminals, each one step from its action. Below that are the crew with each member's status and the board, where `@name …` posts to members. Under 640 px it is one column. Wider, it shows three columns: needs you and the crew, the board, and the selected member's terminal preview, task, leases and diff. With no crew open, it offers to start a pair or a trio. `?` lists the keys. [docs/panel.md](docs/panel.md) has the design and the snapshot contract it reads.

## Install

The mod is one folder, `~/.config/herdr-app/mods/maestro/` (under `$XDG_CONFIG_HOME` when that is set), holding `main.js`, `mod.json`, `bin/baton` for this machine and `bin/baton-<os>-<arch>` for every platform. At run time Maestro touches only that folder, its `maestro-*` documents, the terminals it starts and the worktrees it adds under `.worktrees/`. Removing the folder and running `baton close --cleanup` on open crews removes everything it made.

From a checkout:

```sh
make            # static builds for linux and darwin, amd64 and arm64, into mod/bin/
make install    # mod/bin/baton-<os>-<arch> mod install
make link       # the same with --link, for working on the mod
```

`make` stamps each build with `git describe`, which `baton version` prints.

`baton mod install` copies the `mod/` folder into place and puts the build for this machine at `bin/baton`. It finds `mod/` next to the `bin/` folder it runs from, or at the top of the repository; `--from DIR` names another one, and `--dir DIR` installs somewhere else. A reinstall replaces the whole folder. With `--link` the mod folder becomes a symlink to the checkout's `mod/`, and `mod/bin/baton` a link to the matching build, so a new `make` takes effect without reinstalling. `baton mod uninstall` removes the folder, or only the link.

Both commands replace or remove only what `mod install` made: a copy that carries its `.maestro-installed` marker, or a link. They refuse another mod and the checkout's own `mod/`. A link whose checkout is gone is removed too, since it holds nothing.

To put `baton` on another machine that this core has added with `hc machine add`:

```sh
baton install-remote laptop
```

It runs `uname -sm` there through `hc` and picks the matching build. It then writes the build to `~/.local/bin/baton` with `file.write`, makes it executable and runs `baton version` there to check it. When `~/.local/bin/baton` already exists and is some other program, it stops without writing anything.

## Development

`baton` uses only the Go standard library and builds as a static binary for Linux and macOS:

```sh
CGO_ENABLED=0 go build ./cmd/baton
make test       # go vet, go test -race, and the panel's node tests
```

The panel's own tests run with `node --test 'mod/test/*.test.js'`. `mod/dev/fake-baton` stands in for `baton` while you work on the panel: link it as `mods/maestro/bin/baton`, then `fake-baton use busy|needs|longpost|overflow|hostile|empty` picks a fixture, `fake-baton say NAME "@you …"` posts as a member, and `fake-baton log` lists the actions the panel ran.

`baton` talks to herdr-core by starting `hc connect`, which speaks JSON-RPC on standard input and output, so it does not depend on the core's socket protocol. Unit tests run against an in-memory fake of the core. End-to-end checks run a real core in its own `HC_SESSION` with scratch XDG paths, so they never touch your running session; stop that core with `hc server stop` when done.

### End-to-end tests

```sh
go test -tags e2e ./e2e
```

The suite builds `baton` and a stand-in agent (`e2e/fakeagent`) once. Each test starts a herdr-core in its own `HC_SESSION`, with HOME and XDG folders in a temporary directory, and stops that core when the test ends. It then fails if any process of that core is still running. Every hc, baton and git call has a time limit, and each run first removes what an earlier, killed run left behind. The tests skip when `hc` is not on PATH. The core needs to create terminals, so the tests cannot run inside a sandbox that forbids that (such as an agent's bubblewrap sandbox).

The stand-in reports the OSC 7501 status written in its control file, such as `idle` or `blocked kind=permission msg=run npm test`. It works for a short turn on each input and echoes each line it gets as `> line`. `baton add --spawn` starts it under the names claude, codex, agy and pi: the test's login profile puts those names first on the core's PATH, so a real agent never starts.

To add a case, start from `crew(t)` in `e2e/baton_test.go`, or use the helpers in `e2e/harness_test.go`: `Start`, `Agent`, `Spawn` and `Set` for agents and their status; `Do`, `Try` and `Go` (in the background) for baton; `WaitScreen`, `WaitStatus` and `WaitState` to wait without sleeping; `Get` and `API` to ask the core directly; and `Repo` and `Git` for a repository. `TestCoreMatchesFake` checks the real core against what the in-memory fake assumes.
