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
the oldest open task. Select a question to reply inline with Enter.
**Focus ▸ F** opens the queue from the section header.

## Questions with choices

A player can ask `baton cue --option "Use a flag" --option "Wait" --recommend 1 -- "@you Ship?"`.
Use two to four single-line choices of up to 80 characters each. Include
`@you` in the leading mentions. Reserve these questions for decisions only
the person can make, such as spending money or approving an irreversible step.

Click a choice or press its number (1–4) in Focus, on a selected question,
or while hovering over the Needs you strip. Otherwise, 1–6 switch tabs in
full view. A solid button with a contrasting badge marks the recommended choice. Press `r` to write a reply.

The panel runs `baton answer N K` for choice K of post N. You can append
`-- note` at the command line. This answers only question N. If the sender
has left the ensemble, baton records the answer without delivering it.

Questions carry `options` and an optional one-based `recommend` in posts and
Needs you. Answer posts carry `answers` (the question number) and `choice`.
Cues marks the chosen option when both posts are loaded.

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

If Overview says tracking is off, run `baton status` or `baton doctor`.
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
Tasks puts stalled work first in In progress with an orange border.
Overview counts stalled tasks and lists new stalls since the last visit.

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

The header names the conductor and hub. The bar shows each status group’s
share of the ensemble. Symbols and counts below it identify the groups.
Player rows show the current task, then the first lease, queue length or
Revive action. Progress appears only while the player is working.

Below Players, **Tasks 1/5 · open 2 ›** means one of five tasks is done
and two are open. Click the row or press `t` with the sidebar focused to
expand or collapse the list. The panel remembers the choice for each
ensemble on each hub. Type a title and press Enter to add an open task.
Choose **Give** to assign it. Claimed tasks show their owner and stalled
tasks show how long they have been quiet.

The **Tasks** filter under Cues shows task-related posts. Other filters
include All, To me and Unanswered. Expand a group of consecutive
`notice: true` posts to see each update. When you scroll up, **N new ↓**
takes you back to the latest cue. Type `@name ` to set the recipient chip.
The panel drops blank rows from terminal previews and scrolls the selected
card into view with its action.

## Focus

Press `f` outside a text field or choose Focus in the sidebar or Overview.
Work through Needs you in order. Each item shows its wait, task, latest cue
and queued count. The dots mark your position. Press `j` to skip or `Esc`
to return to the previous view. While editing a reply or task, the first
`Esc` cancels the edit and keeps your place in Focus.

- For a blocked player or an error, check the live preview. Press Enter to
  open the terminal or `r` to message the player. If the player exited,
  Enter runs Revive.
- For a question, Focus loads the full post with `baton read N` when it has
  an attachment. Press `r`, type your reply and press Enter.
- For a resting player, Enter gives them the oldest open task. You can
  choose the second task or press `t` to write a new one.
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
| Give an idle agent work | Its "Needs you" row → Enter: "Give #N" hands it the oldest open task (`baton task give N NAME`); with none open, the task field opens → type → Enter |
| Tell everyone something | `/` → `@all …` → Enter |
| See what an agent is doing | Click it → the inspector shows its terminal preview, task, leases and diff |
| Start an ensemble | Empty panel → "Start an ensemble": repository, title, goal, conductor (you, or a new agent that adds the players) |
| Add a player | "+" in the roster → agent, role, workspace (Shared checkout, Own worktree or Read-only); the name is suggested from the role, and the player starts in the ensemble's repository |
| Pass the baton | Player menu → "Pass the baton" |
| Answer a post while away | The system notification for a post to you → click → the composer has `@sender ` |
| Close an ensemble | ⋯ → "Close ensemble…" → confirm; runs `baton close --cleanup` and shows what it stopped and which worktrees to remove |

## Layout

The mod places itself as a sidebar. It works at two widths.

**Narrow (under 640 px)**, one column:

```text
┌ Checkout revamp · pm conducts ────── ⋯ ┐
│ NEEDS YOU (2)                           │
│ ! qa wants permission: run npm test  ⏎  │
│ @ pm: ship the cart behind a flag?   r  │
├ PLAYERS ──────────────────────────── + ┤
│ ◐ pm ♪      claude  planning tasks      │
│ ◐ engineer  codex   cart reducer   40%  │
│ ! qa        agy     needs you           │
│ ○ design    pi      resting 12m         │
│ ◌ docs      pi      starting 20s        │
├ CUES ── All · To me · Tasks ────────────┤
│ 10:41 pm → engineer  the cart is yours  │
│ 10:44 engineer → pm  reducer done, #12… │
├─────────────────────────────────────────┤
│ @engineer ▏                    send ⏎   │
└─────────────────────────────────────────┘
```

**Wide (640 px and up)**, three columns: needs you and the players on the left, the cues in the middle, and the inspector for the selected player on the right (terminal preview, current task, leases, `git diff --stat`, and actions: open terminal, pass the baton, kill, revive, remove).

### Full view

⤢ in the header, or ⋯ → Open full view, opens the same mod in a herdr tab with props `{view: "full", hub, ensemble}`. There is one full view: opening it again brings that tab forward and points it at the sidebar's machine and ensemble, through the shared value `maestro.target`.

```text
┌ Checkout revamp · pm conducts ──────────────── on vps  ⋯ ┐
│ Overview · Cues 6 · Players 7 · Tasks 1/3 · Leases 1 · Stage │
│ NEEDS YOU (4) ! qa wants permission: run npm test  Open ⏎  3 more ▾ │
├──────────────────────────────────────────────────────────┤
│ the selected tab                                          │
└──────────────────────────────────────────────────────────┘
```

- Keys `1` to `6` pick a tab; `maestro.tab-overview` … `maestro.tab-stage` do the same from keys.json. Tasks counts done of all.
- The Needs you strip shows the oldest item of the most urgent kind and its one action, which Enter runs when nothing is selected. It holds its item while the pointer is on it. "N more" opens the whole list.
- Overview shows the top prompt and links to Focus. **While you were away** compares the last saved view for this machine and ensemble with the current snapshot. It counts completed tasks, new cues (including how many of the loaded cues reached you), arrivals and exits. You can revive an exited player or give their work to someone else. Changes that came and went between views are invisible.
- Goal splits tasks into done, in progress and open, and flags claims whose owner left or exited. Latest cues shows three posts. Leases uses the same countdown and remaining share as the Leases tab.
- The small stage omits you and puts the conductor in front. A ring shows the fraction of each player’s tasks done. Dashed orange marks players waiting for you. Dashed gray marks exited players. Up to six recent cue arrows connect seats. **Stage →** opens the full stage.
- Cues: filters All, To me, Unanswered (direct questions still awaiting a reply or a targeted answer, ignoring `@all`), Tasks (cues that name `task #N`) and one player. The list is virtual, one header line and one text line a cue, plus any choices, so thousands stay cheap; the reader on the right shows the selected cue in full, with Read all and Reply. "Load older" asks `baton log -n 200`, then 400 and so on, and keeps the row you were reading in place. When the snapshot's newest cues skip past what the view holds, it reads the gap with `baton log --since N -n 0`.
- Players: one card per player with its status, role and agent, task, leases, and "N cues queued" while cues wait for delivery. Selecting a card opens the inspector on the right: the terminal preview (a `baton peek` every 3 s for the selected player only, when herdr does not draw that terminal), its task and leases, `diff --stat` on request, and the actions Open terminal, Give task…, Pass the baton, Revive, Kill and Remove…. Remove… first says what happens: the player leaves and its leases are freed; a terminal baton started ends, one bound with `--terminal` keeps running, and a worktree stays with its branch. "+ Add player" opens the same form as the sidebar.
- Tasks: a field to add an open task, and three columns, Open, In progress and Done. Each card shows its owner and the owner's status; a claimed task whose owner exited or left the ensemble is outlined and says nobody works on it. Open and claimed tasks offer Give to… (the players still running), claimed ones Drop (back to Open, with no owner), done ones Reopen (back to their owner). Narrower than 640 px, the tab shows the sidebar's task list.
- Leases: each lock with its holder's status and name and a countdown to its end, redrawn every second. Clicking the holder opens its card in Players. Break… asks first, then runs `baton lease break --glob`, which tells the holder on the board.
- Stage: you at the front, the conductor behind you, the players behind the conductor on an arc (up to 7) or in rows (8 or more). Each seat shows its status mark and word, ♪ and "conductor" for the conductor, and "N queued" while cues wait for delivery. Arrows run from sender to recipient: first a dashed "needs you" arrow from each player blocked on you, then one arrow per pair with the number of cues in the last 30 minutes (posts to `@all` draw none), 12 at most. With 8 or more players only the selected player's arrows show, besides the dashed ones. Arrows curve around the seats between their ends, and the two directions of a pair bend apart. Clicking a seat, or j/k and the arrow keys, selects it and opens the inspector beside the stage; seats keep their places while the pointer is over one.
- Cue history: History on the Stage replays the cues. The first time it opens for an ensemble the panel reads the whole log once (`baton log -n 0 --json`); after that the snapshot and its `--since` gap fill keep it current. Seats come from today's players and anyone else who sent or got a cue (a dashed seat for one no longer here), and show no status, since baton keeps no past statuses. Arrows count the cues in the 30 minutes before the moment shown. Below the stage, the log is drawn as 60 equal time spans; clicking one moves there and lists its cues beside the stage, and clicking a cue moves to it. Play steps cue by cue at 1, 4 or 16 cues a second, flying each one with full motion; ◀ Cue and Cue ▶ step by hand. Playback stops when the Stage is hidden. Back to live, or Esc, returns to the live stage without flying what the replay skipped.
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

Under Cues, a cue's header shows `via t7`, the terminal it was sent from, while the post is selected or under the pointer. The sender's name is self-declared, so `via` is how you check it.

### Keyboard

`/` focuses the composer. `j`/`k` move through "Needs you" and the roster. Enter opens the selected item's terminal. `r` replies to the selected post's author. `Esc` returns focus to the board. `?` lists these.

### Empty and error states

- No ensemble: a short explanation and a start form. When an agent conducts, the panel runs one `baton init --conductor A --title T --goal G --json`, which starts that agent alone and posts the goal to it; the goal is required then, and the conductor adds the players it wants. When you conduct, it runs `baton init --title T [--goal G]`, and you add players yourself.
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

The panel loop: snapshot, then `wait --changed <token>`, then snapshot again. When `wait` times out (exit 3), the panel also takes a fresh snapshot rather than waiting again on the same token, because some changes come from time alone: an idle player passing 5 minutes, or a lease expiring. Actions run `baton` and then take a fresh snapshot at once.

Without `--ensemble`, `snapshot` and `wait --changed` pick this terminal's ensemble, else the newest open ensemble, even when several are open. With no ensemble open, the token is the index token, so `wait --changed` wakes when an ensemble starts.

### Snapshot format (version 2)

See the [complete snapshot](../testdata/snapshot.json) for an example with
four players. The Go tests compare it with `baton` output. The panel tests
check the same example, the fixtures and `fake-baton` against the
[JSON schema](snapshot.schema.json).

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

The sidebar header keeps the title, ensemble switcher, conductor and machine
in one block, with 32 px full-view and menu buttons. Its health bar is 6 px
high with 2 px gaps. Segments count players; the need-you label counts every
active need, including asks and errors, to match the card list.

Sidebar cues omit sequence numbers, keep option labels at body size, and fold
consecutive notices into one dim expandable line. The new-cue pill floats above
the list's lower edge while the reader stays scrolled up. The composer places
its removable recipient chip inside the field and uses a filled Send button.

Overview uses underline tabs and a single orange Needs you strip. Options,
inline replies and snooze stay in the expanded card list and Focus. Four tiles
show tasks done, cues, joined players and exits since the last visit; exits use
a red theme tint. Goal segments are green, amber and grey, with abandoned
claims and stalled counts beside the totals. Latest cues shows three compact
single-line rows; each opens that cue in Cues. The Ensemble legend explains
completion rings and dashed waiting/exited seats.

Focus uses one header with inline progress segments, a padded context column,
and a 270 px action column. Actions are 42 px high with separate key hints and
one filled primary action. Task, last cue and queued details align in rows.
The completion view confirms that nothing needs attention, then returns to the
previous view after the existing 3-second delay; later needs do not reopen it.

Header menus, card menus, snooze choices, task handoffs and the ensemble
switcher share the theme's popover surface, 8 px corners and 32 px rows. Each
row has an icon slot, label and right-aligned key hint. Dividers separate
groups; destructive actions appear last in red. Header and card menus, snooze
choices, Tasks/Overview Give triggers and the ensemble switcher use native
popovers anchored to their trigger, above the scroll mask. Pressing the trigger
again, pressing outside, or Escape closes the popover. Escape also clears the
script menu state; entering Focus or selecting a tab discards hidden menus.
Inline Give choices in a stalled card belong to that card, so the same task
cannot also open a Give surface in Tasks or Overview.
