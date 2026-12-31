# The Maestro panel

This is the design for the herdr-app mod, and the contract between the panel and `baton`.

## What the panel is for

An ensemble runs without you most of the time. The agents post to each other, take leases and finish tasks. You are needed in five situations, and they are not equally urgent:

1. **An agent is blocked on you**: a permission prompt, a question or a login. Until you answer, that agent produces nothing, and anyone waiting on it stalls too. Every minute costs the whole ensemble.
2. **A post is addressed to you** (`@you`): the conductor or a player needs a decision.
3. **An agent is idle or done with nothing queued**: paid capacity doing nothing. Not urgent, but it adds up.
4. **Something went wrong**: an agent exited, errored, or a commit was refused over a lease.
5. **A claimed task has stalled**. Check in with the owner or reassign the work.

Everything else, such as who is working on what and what was said, is for awareness. You look at it when you choose to, not when it changes.

So the scarce resource is your attention, and the panel spends it in this order. It is not a dashboard of everything. It is an inbox of what needs you, with the ensemble's state underneath for when you want it.

Three rules follow:

- **What needs you comes first and is sorted by cost**: blocked, then posts to you, then idle, errors, then stalled tasks. Each item carries the one action that resolves it.
- **Every action is one step from where you look.** Selecting a player pre-fills the composer with `@name`. Jumping to a blocked agent's terminal is one click or Enter. You never type an ensemble id or a player's terminal address.
- **Nothing moves under your cursor.** New posts append at the bottom of the board and do not scroll it while you are reading older ones; the "Needs you" list changes in place without reordering the item you are hovering.

## Needs you cards

Each card shows its wait from `since_ms` unless the timestamp is zero.
Blocked waits use dark orange on light backgrounds (6.98:1 on white) in
the sidebar, the Needs you strip and Focus.
Blocked cards show the last five cleaned terminal lines, the assigned task and
**Open terminal ⏎**. When the terminal is outside the visible pane, the panel
requests 14 lines from `baton peek` and trims the preview. Idle cards offer
the oldest open task with every prerequisite done. They skip queued tasks and work the idle agent must review. Select a question to reply inline with Enter.
**Focus ▸ F** opens the queue from the section header.

## Questions with choices

A player can ask `baton cue --option "Use a flag" --option "Wait" --recommend 1 -- "@you Ship?"`.
Use two to four single-line choices of up to 80 characters each. Include
`@you` in the leading mentions. Reserve these questions for decisions only
the person can make, such as spending money or approving an irreversible step.

Click a choice or press its number (1–4) in Focus, on a selected question,
or while hovering over the Needs you strip. Otherwise, 1–3 switch tabs in
full view. A solid button with a contrasting badge marks the recommended choice. Press `r` to write a reply.

The panel runs `baton answer N K` for choice K of post N. You can append
`-- note` at the command line. This answers only question N. If the sender
has left the ensemble, baton records the answer without delivering it.

Questions carry `options` and an optional one-based `recommend` in posts and
Needs you. Answer posts carry `answers` (the question number) and `choice`.
Cues marks the chosen option when both posts are loaded.

## Task source

On **Start an ensemble**, leave **Task source** on **Maestro** to add tasks
by hand. The panel reads no external files or notes. To import tasks when
you start, choose a source on the selected hub.

- **Markdown** takes a file or folder. Enter a path relative to **Repository**
  or an absolute path on the hub.
- **Muninn** lists profile names on the selected hub when you choose it or
  open a saved Muninn source. Pick a name from **Choose a profile** or type
  it even if the list is unavailable. Names are case-sensitive and start
  with an ASCII letter. Use up to 32 ASCII letters, digits and underscores.
  Keep the server URL and credentials on the hub.

For Muninn, **Test connection** checks the profile. Enter a vault path or
choose **Browse** to start at the vault root. Open a folder to see its
contents, use **Up** to go back one level or **Load more** to see the next
page. Choose **Use this folder** inside a folder or click a single note to
fill in the path. Neither action imports tasks.

Choose **Preview** to read the source. Scroll through the titles, source IDs,
parents, prerequisites and acceptance criteria. The count shows how many
tasks are in the source, how many Maestro would add and how many it already
imported. **Start ensemble** imports the new tasks. They start open and
unassigned. The choice of conductor still determines who gets the goal.

For an existing ensemble, open **Tasks → Task source** or **⋯ → Task source**.
Choose **Preview**, then **Import tasks**. To pick up changes, open the same
page again, preview the saved source and choose **Reload tasks**. Reopening
the panel or refreshing the board never reads the source. Each ensemble on
each hub has its own setting. **Disconnect** returns to manual entry and
keeps every task, including completed ones.

Reload adds new tasks and keeps existing ones, even if you removed them from
the source. If a source ID conflicts with an earlier import, check the task
named in the error. Restore its original details or give a new task a fresh
ID, then preview again. Changing the source, repository, ensemble or hub
also requires a new preview. If the import fails, the form keeps your entries.

## Automatic assignment

In **Tasks → List**, enter a title and an acceptance criterion at the bottom.
Press Enter in either field to add the open task. The panel passes the criterion
as `--accept`. Leave the field blank for a task you plan to assign manually.
If the command fails, both fields keep your drafts.

In **Tasks → Graph**, select an open task with acceptance criteria. You or the
conductor can choose **Auto-assign…** and then an agent. Only choosing a name
runs `baton task route N NAME`. The reviewer cannot take the task.

The Graph inspector and List show **Queued for NAME**. The node reads
**Waiting** until all prerequisites are done, then **Queued** until claimed.
The courier can assign work to an agent whose status is `idle` or `done`.
The inspector shows **Paused until the agent is free** for other statuses,
a missing agent, another claim or undelivered posts. The courier checks the
terminal and the agent’s identity before assigning work. A stopped courier
leaves the task queued.

To change the target, select another agent in the same menu. To cancel while
the task is open, choose **Cancel auto-assignment** (`baton task route N --clear`).
Cancel before using **Give…** in List.

## Task reviews

Before queuing a task with acceptance criteria, you or the conductor can
choose **Require review…** in the Graph inspector. Selecting a name runs
`baton review require N NAME`. Use **Change reviewer…** to choose someone
else while the task is open and unqueued.

The Graph inspector shows the reviewer, review state, evidence and latest
decision. While the node reads **In review** or **Escalated**, you cannot
change the owner or drop the task. After one rejection, the owner revises the work and
submits fresh evidence before approval.

After two rejections, a post to `@you` appears in Needs you. Replying can
clear the post. The inspector keeps showing the escalation until you decide.
Check the evidence against the acceptance criteria, then run
`baton review approve N --note TEXT` to approve or
`baton review retry N --note TEXT` to request another revision and reset the
rejection count. The panel displays these commands for you to run.

## Stalled tasks

For each claimed task, `quiet_ms` records the most recent task update, owner
post or change to the owner’s status, message or progress in Unix milliseconds.
Snapshots read at most the latest 1,000 posts for owner activity.
Other tasks have `quiet_ms: null`.

Stall detection needs a live courier that tracks activity. The courier
registers its terminal in a separate activity document so older couriers
can still deliver messages without erasing the tracking data. The snapshot
sets `ensemble.activity_tracking` only while a registered courier is live.
Otherwise it still reports `quiet_ms` and skips stall alerts.

To check whether tracking is on, run `baton status` or `baton doctor`.
Both print the exact command to start a courier. If older couriers are
running, the command stops them first.

The courier records changes to the status word, message and progress. If it
finds a different message or progress value after a restart and the state
timestamp is unchanged, it counts activity from the moment it observed the
change. A task that stalled during the gap may take another 30 minutes to
appear.

With tracking enabled, after 30 quiet minutes Needs you lists the
task if the owner is working, idle or done and has no error or blocked item.
The entry carries `type: "stalled"`, `player`, `task` and the time it crossed
the threshold in `since_ms`. The quiet duration starts at the last activity.

Press Enter to draft a status request. Review it before sending. In Focus,
check the terminal and last cue, press `g` to reassign or `j` to skip.
Tasks highlights stalled claims and shows how long each has been quiet.
For an automatically assigned task, the courier can try to resume work once.
The inspector shows **Resume attempted** when `resume_attempted` is true and
**Stalled · needs you** if the task still appears among stalled claims.

## Snooze

Choose **Snooze ▾** on a card or in Focus. The shortcut is `s` followed by
`1` for 15 minutes, `2` for an hour or `3` for a day. Focus advances when
you snooze an item. Blocked players and items without a known start time always stay visible. Open **N snoozed ›**
under Needs you to see the time left or choose **Unsnooze**.

Each need has a stable `key` and `since_ms`. The key is `blocked:PLAYER`,
`post:SEQ`, `idle:PLAYER`, `error:PLAYER`, `lease:PLAYER` or `stalled:TASK`.
The ensemble stores the key, start time and UTC deadline in `snoozes`.
The snapshot moves matching items to `snoozed` with an extra `until` field.
They do not count toward the badge or trigger notifications. A new start
time makes the item visible immediately. Expired entries disappear on the
next snapshot and the next ensemble write removes their stored deadlines.

## Sidebar

Select a player to open a card with **Open terminal ⏎** and **Give task…**.
**⋯** holds **Pass the baton**, **Kill…** and **Remove…**. A player who exited
gets **Revive** in place of Open terminal. Selecting a player also addresses
the composer to them.

A cue without a name goes to the agent that conducts. The empty composer
names the recipient (`Message pm`), and once you type, a chip in front of the
text shows it. Start with `@name` to write to someone else, or select the
chip of a recipient you picked to remove it. When you conduct, start with a
name or select a player first.

Up to three recent cues follow the players, fewer in a short sidebar. Each shows
its first sentence, and the start of the rest when that sentence is short. Select
one to open it in **Cues**, or choose **All cues** to browse the board.

## Focus

Press `f` outside a text field or choose Focus in the sidebar or full view.
Work through Needs you in order. Each item shows its wait, task, latest cue
and queued count. The dots mark your position. Press `j` to skip or `Esc`
to return to the previous view. While editing a reply or task, the first
`Esc` cancels the edit and keeps your place in Focus.

- For a blocked player or an error, check the live preview. Press Enter to
  open the terminal or `r` to message the player. If the player exited,
  Enter runs Revive.
- For a question, Focus loads the full post with `baton read N` when it has
  an attachment. Press `r`, type your reply and press Enter.
- For a resting player, Enter gives them the oldest ready task. You can
  choose the second ready task or press `t` to write a new one.
- On an error, `g` opens the list of players who can take over the task.
  The list excludes the owner and anyone starting, exited or without a terminal.
  Press `x` to review removal before confirming.

When an item resolves, Focus advances. If the pointer is over the item,
move it away to continue. When the queue empties, the previous view returns
after three seconds. New items wait there until you open Focus again.

## Flows, fastest path first

| You want to | Path |
| --- | --- |
| Unblock an agent | "Needs you" card → Enter (opens its terminal) |
| Answer the conductor | "Needs you" post → `r` (reply field gets `@pm `) → type → Enter |
| Give an idle agent work | Its "Needs you" row → Enter: "Give #N" hands it the oldest eligible task (`baton task give N NAME`); with none ready, the task field opens → type → Enter |
| Tell everyone something | `/` → `@all …` → Enter |
| See what is holding up the work | Tasks → Graph → select a task → follow what it waits for → select the owner to see them on Stage |
| See what an agent is doing | Stage → select a seat → More → terminal preview, file leases and Show diff |
| Start an ensemble | Empty panel → "Start an ensemble": repository, title, goal and **Who conducts**: **You**, **New agent** (it adds the players) or **Existing** (an agent already running) |
| Add a player | ⋯ → Add player → agent, role, workspace (Shared checkout, Own worktree or Read-only); the name is suggested from the role, and the player starts in the ensemble's repository, in a background tab |
| Pass the baton | Player menu → "Pass the baton" |
| Answer a post while away | The system notification for a post to you → click → the composer has `@sender ` |
| Close an ensemble | ⋯ → "Close ensemble…" → confirm; runs `baton close --cleanup` and shows what it stopped and which worktrees to remove |

## Layout

The sidebar stacks Needs you, players, recent cues and the composer in
one column. Choose **Full screen** in the header or **⋯ → Open full view**
to open a herdr tab for the current machine and ensemble. The tab fills the
window as it opens: the panel hides the blocks around it and shows them again
when you leave. Press Esc to close a selection or return from full screen.
Switching to another space also leaves full screen, and switching back does
not enter it again. To return, choose **Full screen**, or select another tab
and then Maestro's.

### Full view

Each tab answers one question:

| Key | Tab | Question | Command in `keys.json` |
| --- | --- | --- | --- |
| `1` | **Tasks** | How is the work going? | `maestro.tab-tasks` |
| `2` | **Stage** | Who is doing what? | `maestro.tab-stage` |
| `3` | **Cues** | What was said? | `maestro.tab-cues` |

The full view opens on Tasks. The commands kept their names when the tabs
changed order, so shortcuts in `keys.json` still open the same tab. If you had
shortcuts for Overview, Players or Leases, point them at Stage.

**Needs you** is not a tab. Its strip stays above all three and shows the most
urgent item; expand it to see every item. It covers the ensemble on screen,
not the other open ensembles.

- Stage shows players as circular seats and draws arrows between senders and recipients. Click a seat or use the arrow keys to see the player's task and actions. Choose **More** for a terminal preview, **Show diff** and file leases. **Break…** asks for confirmation before releasing a lease.
- Cues: filters All, To me, Unanswered (direct questions still awaiting a reply or a targeted answer, ignoring `@all`), Tasks (cues that name `task #N`) and one player. Each cue shows its whole text, in one centered column: its first sentence stands out, and a long text is split into short paragraphs between sentences without changing a word. A line with the time marks the start, a pause of 30 minutes or more and a new day. Notices in a row from one sender fold into one line, such as "pm gave out 3 tasks"; select it to open them. A question shows its choices side by side: you can answer there while it waits, and afterwards the chosen one is marked. Selecting a cue opens the reader on the right, with Read all, Reply, the cue's number and the terminal it was sent from. The list draws the newest 200 cues; "Load older" adds 200 at a time, asking `baton log` when the panel has no more, and puts the cue that was first at the top. When the snapshot's newest cues skip past what the view holds, it reads the gap with `baton log --since N -n 0`.
- Tasks shows the same tasks in two ways, **Graph** and **List**, and opens on Graph.
- When Graph is empty, **Add task** opens List and focuses the new task field. If an agent conducts, **Cue conductor** opens Cues with that agent as the recipient. A draft you already wrote to someone keeps its recipient. Neither button submits anything.
- Graph draws an arrow from each prerequisite to the task that waits for it. Scroll to see tasks that do not fit. Select a task to highlight its upstream and downstream paths. The inspector opens on the right or, in a narrow window, below the graph. It shows the task's status, owner, note and acceptance criteria. Select a prerequisite, a downstream task or the parent to inspect it. A parent alone adds no arrow. Missing tasks appear as **Unavailable**. Select the owner to see that player on the live Stage. Click the selected task again or press Esc to clear the selection.
- List holds open, claimed and completed work. Enter a title and an optional acceptance criterion at the bottom to add a task. A task with unfinished prerequisites says **Waits for #N** and offers no actions. Choose **Give…** to assign a ready task, **Give to…** to change the owner, **Drop** to return it to the open list or **Reopen** to resume completed work.
- Cue history: History on the Stage replays the cues. The first time it opens for an ensemble the panel reads the whole log once (`baton log -n 0 --json`); after that the snapshot and its `--since` gap fill keep it current. Seats come from today's players and anyone else who sent or got a cue (a dashed seat for one no longer here), and show no status, since baton keeps no past statuses. Arrows count the cues in the 30 minutes before the moment shown. The latest cue at that moment has a blue arrow, and its sender and recipients a ring. The list on the right holds the cues of the same 30 minutes, newest first and at most 100; clicking one moves to it. Below the stage, the log is drawn as 60 equal time spans with those 30 minutes shaded: click or drag along it to move. Play steps cue by cue at 1, 4 or 16 cues a second, flying each one with full motion; the buttons beside it, or `←` and `→`, step by hand, and Space plays or pauses. Playback stops when the Stage is hidden. Back to live, the history icon or Esc returns to the live stage without flying what the replay skipped.
- Motion (⋯ → Settings): Full, Reduced or Off. Full flies a dot from sender to recipient for each new cue while the Stage is shown (three at most per pair per refresh), breathes the halo of a playing player and pulses the dashed halo of one that needs you; seats spring to new places. A player who joins fades in and springs up into its seat; one removed fades out where it sat while the others move. While the pointer is on the Stage or its inspector, no seat moves: a player who left keeps a dashed seat, one who joined waits in the caption, and both changes play 0.6 s after the pointer leaves. When an arrow's count or a seat's queued count changes, a ring opens out of the number and fades; a number that just appeared does not pop. Reduced keeps the springs, fades and rings and drops the pulses and dots; Off moves nothing. All of it runs as native transitions, springs and loops, not as renders. A Stage that was hidden flies nothing on return: it shows the state as it is.
- The full view polls only while its tab is the shown tab of the shown space, and it raises no notifications or badge: the sidebar does. With the full view in front, the sidebar leaves `maestro.compose` and `maestro.help` to it.

### Status at a glance

Each player shows a symbol, a color and a word, so color is never the only signal:

| Word | Symbol | Status in the snapshot | Meaning |
| --- | --- | --- | --- |
| playing | ◐ (spinning) | working | busy; the line shows its message and progress |
| needs you | ! (orange, pulsing) | blocked | waiting for you; also listed under "Needs you" |
| resting | ○ | idle, done | free; herdr's done only means a turn ended, and undelivered cues go in now. After 5 minutes resting with nothing queued it appears under "Needs you" |
| error | ✕ (red) | error | the agent reported an error |
| exited | ⌀ (grey) | gone | its terminal ended, or its start was interrupted; "Revive" restarts it |
| starting | ◌ (fading) | starting | baton is starting its agent; after 2 minutes the line says "taking longer than expected", which is not an error |
| no status | ? | "" | no terminal, or the agent reports nothing |

The conductor has a baton mark (♪) next to its name. A player with undelivered cues shows a small count.

Under Cues, the reader names the terminal a cue was sent from. The sender's name is self-declared, so the terminal is how you check it.

### Keyboard

`/` focuses the composer. `j`/`k` move through "Needs you" and the roster. Enter opens the selected item's terminal. `r` replies to the selected post's author. `Esc` returns focus to the board. `?` lists these.

Add player, Task source, Start an ensemble, Settings, Keyboard shortcuts and Close ensemble
each open as a page in place of the lists. While one is open, only `Esc`, `?` and
the tab keys work, so no key acts on a list you cannot see. In Settings, the
machine and motion apply at once; **Done** saves the path to `baton`.

### Empty and error states

- No ensemble: a short explanation and a start form, which **⋯ → Start an ensemble** also opens. **Change** under Repository opens Settings, where you pick the machine. When an agent conducts, the panel runs one `baton init --conductor A --title T --goal G --json`, which starts that agent alone and posts the goal to it; the goal is required then, and the conductor adds the players it wants. When you conduct, it runs `baton init --title T [--goal G]`, and you add players yourself.
- Repository starts with the current folder of the active terminal, or the space's own folder when no terminal there reports one. It is empty when the space in front is on another machine than the panel's. Below it are up to four folders from the spaces and terminals of the panel's machine that match what you typed. You can enter any other folder.
- **Who conducts → Existing** uses an agent already running. It lists the agents on the panel's machine that are idle or done and do not belong to Maestro, and runs `baton init --conduct-terminal ID --title T [--goal G] --json`. Maestro saves the optional goal without sending it. Once the agent connects, the panel shows a reminder. Press `/` to write your first cue to `@conductor`, then Enter to send it. The agent stays in its own folder; new players use Repository.
- For a new agent, the panel passes `--space` with the space in front when that is on its machine, and otherwise with the first space there. The agent opens in a background tab.
- Several ensembles: a switcher in the header.
- `baton` missing or the core unreachable: one line saying which, with the command that fixes it. The panel never shows a stack trace. A missing `baton` fails to start. Any other failure exits 1 with `baton: …` on stderr, the core included; there is no separate exit code, so the panel shows that line. It then runs `baton doctor --json`, with the same `--ensemble` as the snapshot, once for that failure, and lists under the line every check that fails or warns, with its fix; a long list scrolls. It asks again only for a new failure, and drops an answer about an earlier one.

## The contract with baton

The panel never writes documents. It reads one snapshot, waits for it to change, and runs `baton` for every action. Every action names the ensemble on screen with `--ensemble ID`, and text the user typed goes last, after `--`, so it never reads as a flag.

### The hub

The panel shows the ensembles of one machine, its hub. Until ⋯ → Settings names one, the hub is the machine of the space the window shows, and it changes when another space is shown. Settings can instead fix it to this computer or to a machine herdr has added (`hc machine add`), and remembers that choice. Every ensemble lives on its hub's core with all its players, so the panel runs every `baton` command on the hub, through herdr's `exec` with `on`. Only the hub needs `baton`: the panel looks for it on the hub's PATH, then in `~/.local/bin/baton` there, unless Settings names a path for that hub. On this computer it tries `mods/maestro/bin/` first. The ensemble names its terminals as the hub does (`t3`), so the panel calls them `hub/t3` when it asks herdr for a pane, a preview or a peek.

While the window is in the background, each new post to you raises a system notification (`systemNotify`, tag `post-<ensemble>-<seq>`), withdrawn once the post no longer needs you; clicking one opens the composer to its sender. The app badge (`setBadge`, macOS) counts what needs you. Older herdr-app builds without these calls simply skip them.

Besides running `baton` and those notifications, the panel asks herdr for terminals only: the inspector's preview reads the player's last rows with `terminalRows` when a pane shows its terminal, "Open terminal" focuses that pane (`pane.focus`), and the Peek button opens `terminal.peek`. When no pane shows the terminal, the preview comes from `baton peek NAME --lines 14 --json` instead, every 3 seconds while the inspector shows that player.

Every string in a snapshot, in `baton read` and in a terminal preview comes from people or agents. The panel draws them as plain text, never markup, and strips escape sequences, control characters and bidi overrides first; only post text and the goal keep their line breaks.

```text
baton snapshot --json [--ensemble ID] [--posts 100]
baton wait --changed TOKEN [--ensemble ID] [--timeout 25s]   prints the new token; exit 3 on timeout
baton cue / tutti / pass / task / add / kill / revive …  every action
```

For [Muninn](#task-source), the panel lists names with `baton source profiles --json`.
It runs `baton source test --source-profile NAME --json` on request.
`baton source browse --source-profile NAME --json` lists immediate children
as full vault paths. The panel adds `--source-path FOLDER` below the root
and passes `next_cursor` as `--cursor CURSOR` for the next page.

For a [task source](#task-source), the panel runs `baton source preview --json`
with `--cwd REPO` for a new ensemble or `--ensemble ID` for an existing one.
It passes `--source KIND --source-path PATH` and, for Muninn, `--source-profile NAME`.
The preview returns `source`, `items`, `added` and a `token`. The panel passes the
same source flags and `--source-token TOKEN` to `init` or `source apply --ensemble ID`.
Disconnect runs `baton source clear --ensemble ID`.

The panel loop: snapshot, then `wait --changed <token>`, then snapshot again. When `wait` times out (exit 3), the panel also takes a fresh snapshot rather than waiting again on the same token, because some changes come from time alone: an idle player passing 5 minutes, or a lease expiring. Actions run `baton` and then take a fresh snapshot at once.

Without `--ensemble`, `snapshot` and `wait --changed` pick this terminal's ensemble, else the newest open ensemble, even when several are open. With no ensemble open, the token is the index token, so `wait --changed` wakes when an ensemble starts.

### Snapshot format (version 2)

See the [complete snapshot](../testdata/snapshot.json) for an example with
four players. The Go tests compare it with `baton` output. The panel tests
check the same example, the fixtures and `fake-baton` against the
[JSON schema](snapshot.schema.json).

- Optional `ensemble.task_source` holds `kind` (`markdown` or `muninn`), `path` and the Muninn `profile` name when applicable. Without it, the ensemble uses Maestro.
- `ensemble.conductor` names the conductor. Each entry in `players` has a boolean `conductor` flag.
- `ensemble` is null and `players`, `posts`, `tasks`, `leases`, `needs_you` and `snoozed` are empty arrays when no ensemble is open. Arrays are never null.
- `status` is `idle`, `working`, `done`, `blocked`, `error`, `starting` (baton is starting the agent), `gone` (terminal not found or finished, or a start that stopped without finishing) or `""` (no terminal, or it reports nothing).
- `starting_ms` is when a `starting` player's start began, in Unix milliseconds, and null otherwise. A worktree checkout can take minutes; a start that goes quiet for 60 seconds turns `gone`, with an error under "Needs you".
- `ensemble.repo` is the folder new players work in when `baton add --spawn` gets no `--cwd`, or `""`. `ensemble.max_players` is how many players the ensemble may hold, the conductor included; `baton limit N` changes it.
- `kind`, `msg` and `progress` come from the agent's OSC 7501 report and may be empty or null.
- `undelivered` counts posts addressed to that player after its delivery cursor, among the newest 1000 posts.
- `needs_you` is already sorted: blocked, then posts to `you` that you have not answered (looking back at most 1000 posts), then players idle or done for over 5 minutes with no claimed task and nothing undelivered, then gone or error players, then players whose commit, push or edit a lease stopped (`error` with `msg` "blocked by ui's lease on src/ui/**"), until that lease ends or is dropped. Stalled tasks come last.
- Each `needs_you` entry gives its start time in Unix milliseconds as `since_ms`. Baton uses the status word change for blocked, idle and reported errors, the post time for questions and lease refusals, `finished_ms` for exits, and the start attempt time for interrupted launches. Zero means unknown. Idle entries also give `since` in RFC 3339.
- A post with `answers: N` resolves only post N. An ordinary reply resolves earlier questions from each recipient in its leading mentions. For example, `@qa ask @pm` answers qa alone. An ordinary reply to `@all` clears all earlier questions from Needs you. Notices never count as replies.
- `posts` holds the newest `--posts` posts (default 100), oldest first; long posts keep their summary and `att` key, and `baton read N` returns the body. `via`, when present, is the terminal the post was sent from; the sender's name is self-declared, so the panel can show `via` next to it.
- Post `text` keeps its leading mentions (`@you …`), as stored; `to` lists the recipients separately.
- `tasks` lists every task in id order. `state` is `open`, `claimed` or `done`; `owner` is `""` while a task is open. `note` is what came of it, given with `baton task done N --note TEXT`, or after `baton task reopen N --note TEXT` what is still wrong, and `""` when there is none. A reopen replaces the done note, so one without `--note` leaves `""`.
- A task may also carry `dependencies` (the ids it waits for), `parent` (the id of the task it belongs to) and `acceptance` (a list of conditions). They come from `baton task add --after`, `--parent` and `--accept`. Treat a missing field as none. Waiting is not a `state`: a task that waits is `open`, and the panel works out what it waits for from `dependencies`.
- `auto_to` names the agent queued for an open task. A missing or empty value means no automatic assignment.
- A task with a `reviewer` has a `review_state` of `required`, `pending`, `revision`, `escalated` or `approved`. The inspector shows `evidence`, `review_note`, `review_by` and `rejections` when present. Escalations use the existing `post` need.
- `token` changes whenever the index, the ensemble document, the log, the delivery cursors or any player's status record (word, kind, msg, progress) changes.
- Times are RFC 3339 in UTC, except `since_ms`.
- Text fields are stored as given by the core, so a document written with `hc doc set` can hold anything. baton drops control and format characters on entry, but it keeps variation selectors (U+FE00–FE0F, U+E0100–E01EF) and invisible letters such as U+3164. The panel should escape what it shows and not trust that a field is a single line.
- Posts may carry `notice: true`, which marks a notice baton wrote for a command, such as a task change or a pass.

Each lease has RFC 3339 timestamps `since` and `expires`. Taking or renewing a lease resets `since`. The remaining bar shows the time left divided by the current lease duration, clamped to 0–100%. If `since` is missing, zero, invalid or at least as late as `expires`, the panel shows only the countdown. Older leases serialize their unknown start as `0001-01-01T00:00:00Z`.

Needs you uses separate rounded cards with 8 px gaps. Permission cards have a
warm tint and show the task beside Open terminal. Asks always include an inline
reply below any choices; each reply keeps its own draft and recipient. Resting,
error and stalled cards keep one action on the right. The card's ⋯ menu holds
snooze and secondary actions; `s`, then `1`/`2`/`3`, still snoozes a selected need.
Waiting time turns orange after 10 minutes and red after 30. Card tints derive
from theme colors, and their text is adjusted to at least 4.5:1 contrast.

The sidebar keeps the latest cues right under the players. In full view,
the header highlights the active tab. The Needs you strip stays above
the tab content so you can act on a request without switching tabs.

Focus uses one header with inline progress segments, a padded context column,
and a 270 px action column. Actions are 42 px high with separate key hints and
one filled primary action. Task, last cue and queued details align in rows.
The completion view confirms that nothing needs attention, then returns to the
previous view after the existing 3-second delay; later needs do not reopen it.

Header menus, card menus, snooze choices, task handoffs and the ensemble
switcher share the theme's popover surface, 8 px corners and 32 px rows. Each
row has an icon slot, label and right-aligned key hint. Dividers separate
groups; destructive actions appear last in red. Header and card menus, snooze
choices, Give buttons in Tasks and the ensemble switcher use native
popovers anchored to their trigger, above the scroll mask. Pressing the trigger
again, pressing outside, or Escape closes the popover. Escape also clears the
script menu state; entering Focus or selecting a tab discards hidden menus.
Inline Give choices in a stalled card belong to that card, so the same task
cannot also open a Give surface in Tasks.
